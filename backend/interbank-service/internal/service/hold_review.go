package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/cronreg"
	contractsitx "github.com/exbanka/contract/sitx"
	"github.com/exbanka/interbank-service/internal/model"
	"github.com/exbanka/interbank-service/internal/repository"
	"github.com/exbanka/interbank-service/internal/sitx"
)

// HoldClient is the part of account-service that HoldReview needs.
type HoldClient interface {
	ListStaleOutgoing(ctx context.Context, in *accountpb.ListStaleOutgoingRequest, opts ...grpc.CallOption) (*accountpb.ListStaleOutgoingResponse, error)
	SettleOutgoing(ctx context.Context, in *accountpb.SettleOutgoingRequest, opts ...grpc.CallOption) (*accountpb.SettleOutgoingResponse, error)
	ReleaseOutgoing(ctx context.Context, in *accountpb.ReleaseOutgoingRequest, opts ...grpc.CallOption) (*accountpb.ReleaseOutgoingResponse, error)
}

// InboundFunc commits or rolls back a transaction that a peer bank started.
type InboundFunc func(ctx context.Context, peerCode, transactionID string) error

// HoldReview closes what an interrupted inter-bank transaction left open. A hold is never
// given back only because time has passed: between the YES vote and the COMMIT the other
// bank may already have paid. Our own records decide, and for a transaction of a peer bank
// that we voted YES on, the answer of that bank to CHECK_STATUS. Without an answer the
// hold stays.
type HoldReview struct {
	accounts     HoldClient
	outRepo      *repository.OutboundPeerTxRepository
	idemRepo     *repository.PeerIdempotenceRepository
	httpClient   *sitx.PeerHTTPClient
	peerLookup   PeerLookupFunc
	commit       InboundFunc
	rollback     InboundFunc
	ownCode      string
	openFor      time.Duration
	tickInterval time.Duration
	entry        *cronreg.Entry
}

// NewHoldReview creates the job; it looks at what has been open for longer than openFor.
func NewHoldReview(
	accounts HoldClient,
	outRepo *repository.OutboundPeerTxRepository,
	idemRepo *repository.PeerIdempotenceRepository,
	httpClient *sitx.PeerHTTPClient,
	peerLookup PeerLookupFunc,
	commit, rollback InboundFunc,
	ownCode string,
	openFor time.Duration,
	registry *cronreg.Registry,
) *HoldReview {
	return &HoldReview{
		accounts: accounts, outRepo: outRepo, idemRepo: idemRepo, httpClient: httpClient, peerLookup: peerLookup,
		commit: commit, rollback: rollback, ownCode: ownCode, openFor: openFor, tickInterval: time.Minute,
		entry: registry.Register("outgoing-hold-review",
			"Close inter-bank transactions and holds that were left open, by the state at both banks (every minute)", time.Minute),
	}
}

// Start runs the job every minute until ctx is cancelled.
func (r *HoldReview) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(r.tickInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-r.entry.TriggerChan():
			}
			if r.entry.BeginRun() {
				r.entry.EndRun(r.Tick(ctx))
			}
		}
	}()
}

// Tick reviews every old transaction and hold once.
func (r *HoldReview) Tick(ctx context.Context) error {
	open, err := r.idemRepo.ListUndecided(time.Now().UTC().Add(-r.openFor))
	if err != nil {
		return fmt.Errorf("list undecided transactions: %w", err)
	}
	for i := range open {
		if err := r.askPeer(ctx, &open[i]); err != nil {
			log.Printf("outgoing-hold-review: transaction %s of bank %s stays open: %v", open[i].TxForeignID, open[i].PeerBankCode, err)
		}
	}
	resp, err := r.accounts.ListStaleOutgoing(ctx, &accountpb.ListStaleOutgoingRequest{OlderThanSeconds: int64(r.openFor.Seconds())})
	if err != nil {
		return fmt.Errorf("list old holds: %w", err)
	}
	for _, key := range resp.GetReservationKeys() {
		if err := r.review(ctx, key); err != nil {
			log.Printf("outgoing-hold-review: %s stays open: %v", key, err)
		}
	}
	return nil
}

func (r *HoldReview) review(ctx context.Context, key string) error {
	if strings.HasPrefix(key, "peer-fee:") {
		return nil // the commission of a payment; transaction-service ends it with the payment
	}
	if idem, ours := strings.CutPrefix(key, "peer-out:"); ours {
		return r.reviewOutbound(ctx, key, idem)
	}
	// "<peer>:<transaction>:<posting>"; the peer is our own code for the transactions
	// that we started.
	peerCode, rest, ok := strings.Cut(key, ":")
	last := strings.LastIndex(rest, ":")
	if !ok || last < 0 {
		return fmt.Errorf("unknown key format")
	}
	if peerCode == r.ownCode {
		return r.reviewOutbound(ctx, key, rest[:last])
	}
	return r.reviewInbound(ctx, key, peerCode, rest[:last])
}

func (r *HoldReview) reviewOutbound(ctx context.Context, key, idem string) error {
	row, err := r.outRepo.GetByIdempotenceKey(idem)
	if err == gorm.ErrRecordNotFound {
		return r.release(ctx, key) // stopped before anything was sent
	}
	if err != nil {
		return err
	}
	switch row.Status {
	case "committed":
		return r.settle(ctx, key)
	case "rolled_back", "failed":
		return r.release(ctx, key)
	default:
		return nil // OutboundReplayCron is still working on it
	}
}

func (r *HoldReview) reviewInbound(ctx context.Context, key, peerCode, idem string) error {
	rec, found, err := r.idemRepo.Lookup(peerCode, idem)
	switch {
	case err != nil:
		return err
	case !found, rec.RolledBackAt != nil, votedNo(rec):
		// A COMMIT cannot follow: we never voted YES, or the rollback has arrived.
		return r.release(ctx, key)
	case rec.CommittedAt != nil:
		return r.settle(ctx, key)
	default:
		return nil // askPeer decides
	}
}

// askPeer ends a transaction that we voted YES on the way the bank that started it did.
func (r *HoldReview) askPeer(ctx context.Context, rec *model.PeerIdempotenceRecord) error {
	target, err := r.peerLookup(ctx, rec.PeerBankCode)
	if err != nil || target == nil {
		return fmt.Errorf("peer lookup: %s", errString(err))
	}
	resp, err := r.httpClient.CheckStatus(ctx, target, rec.TxForeignID)
	if err != nil {
		return err
	}
	switch resp.State {
	case "committed":
		return r.commit(ctx, rec.PeerBankCode, rec.TxForeignID)
	case "rolled_back", "dead_letter", "unknown":
		return r.rollback(ctx, rec.PeerBankCode, rec.TxForeignID)
	default:
		return nil // the other bank has not decided yet
	}
}

// votedNo reports a finished vote that was not YES; only a YES vote gets an id.
func votedNo(rec *model.PeerIdempotenceRecord) bool {
	return rec.Status == "done" && rec.TransactionID == ""
}

func (r *HoldReview) release(ctx context.Context, key string) error {
	_, err := r.accounts.ReleaseOutgoing(ctx, &accountpb.ReleaseOutgoingRequest{ReservationKey: key, IdempotencyKey: "hold-review-release-" + key})
	return ignoreNotFound(err)
}

func (r *HoldReview) settle(ctx context.Context, key string) error {
	_, err := r.accounts.SettleOutgoing(ctx, &accountpb.SettleOutgoingRequest{ReservationKey: key, IdempotencyKey: "hold-review-settle-" + key})
	return ignoreNotFound(err)
}

func ignoreNotFound(err error) error {
	if status.Code(err) == codes.NotFound {
		return nil
	}
	return err
}

// LocalReserveFunc places the local holds of an outbound row. It returns the reason when
// they cannot be placed.
type LocalReserveFunc func(ctx context.Context, row *model.OutboundPeerTx, postings []contractsitx.InternalPosting) (refused string)
