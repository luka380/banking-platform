package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	contractsitx "github.com/exbanka/contract/sitx"
	"github.com/exbanka/contract/transactionpb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/service"
)

// peerUnfinishedAfter is how long a request may work on a transaction with another bank
// before the recovery looks at it.
const peerUnfinishedAfter = time.Minute

// peerGaveUpAfter is how long we wait for a contract from a bank that has ended the chain. The
// contract usually follows within seconds of its answer.
const peerGaveUpAfter = time.Hour

// RemoteAcceptUndoer opens a chain again. Implemented by *service.OTCNegotiationService.
type RemoteAcceptUndoer interface {
	UndoRemoteAccept(negotiationID uint64, seller *service.ListingKey) (bool, error)
}

// PeerOTCFinisher ends the accepts and exercises between two banks whose transaction ended
// after the request, or whose answer was lost. interbank-service finishes or rolls back the
// transaction; here the contract or the chain follows it.
type PeerOTCFinisher struct {
	*PeerOTCGRPCHandler
	dispatch PeerNegotiationDispatcher
	undoer   RemoteAcceptUndoer
}

func NewPeerOTCFinisher(h *PeerOTCGRPCHandler, dispatch PeerNegotiationDispatcher, undoer RemoteAcceptUndoer) *PeerOTCFinisher {
	return &PeerOTCFinisher{PeerOTCGRPCHandler: h, dispatch: dispatch, undoer: undoer}
}

// ended reports whether a transaction has a final state, and whether it was carried out.
// known is false when this bank has never heard of it.
func (f *PeerOTCFinisher) ended(ctx context.Context, txID, peerCode string) (ended, done, known bool, err error) {
	resp, err := f.peerTx.GetTxStatus(ctx, &transactionpb.GetTxStatusRequest{TransactionId: txID, CallerPeerBankCode: peerCode})
	if err != nil {
		return false, false, false, err
	}
	switch resp.GetState() {
	case "committed":
		return true, true, true, nil
	case "rolled_back", "dead_letter": // a dead letter was given up before the other bank agreed
		return true, false, true, nil
	case "unknown":
		return false, false, false, nil
	}
	return false, false, true, nil
}

// FinishExercises makes contracts active again whose exercise has failed later, or ends them
// when they have ended at the seller. A successful
// one is marked by its transaction.
func (f *PeerOTCFinisher) FinishExercises(ctx context.Context) error {
	contracts, err := f.peerOptionRepo.ListRemoteExercising(peerUnfinishedAfter)
	if err != nil {
		return err
	}
	var failed error
	for i := range contracts {
		if err := f.finishExercise(ctx, &contracts[i]); err != nil {
			failed = errors.Join(failed, fmt.Errorf("exercise of peer contract %d: %w", contracts[i].ID, err))
		}
	}
	return failed
}

func (f *PeerOTCFinisher) finishExercise(ctx context.Context, c *model.OptionContract) error {
	// The bank of the buyer sends the transaction. The one of the seller stores it with the code
	// of that bank in front.
	peerCode, txID := "", *c.CrossbankExerciseTxID
	if remoteContractDirection(c) == contractsitx.DirectionDebit {
		peerCode, txID, _ = strings.Cut(txID, ":")
	}
	ended, done, known, err := f.ended(ctx, txID, peerCode)
	if err != nil || done || (known && !ended) {
		return err
	}
	// Unknown: the transaction never reached interbank-service, so nothing was paid.
	changed, hasEnded := false, false
	if peerCode == "" { // we are the buyer
		changed, hasEnded, err = f.endRefusedExercise(ctx, c.ID, *c.CrossbankExerciseTxID)
	} else {
		changed, err = f.peerOptionRepo.GiveBackRemoteExercise(c.ID, *c.CrossbankExerciseTxID)
	}
	if err != nil || !changed {
		return err
	}
	reason := "the exercise of " + c.Ticker + " was not possible; the contract is active again"
	if hasEnded {
		reason = "the contract for " + c.Ticker + " " + endedAtTheSeller
	}
	if uid, kind, ok := f.localRecipient(remoteContractBuyerRouting(c), remoteContractBuyerID(c)); ok {
		f.publishPeerNotif(ctx, uid, kind, "OTC_CONTRACT_FAILED",
			map[string]string{"failure_reason": reason}, "otc_contract", c.ID)
	}
	return nil
}

// FinishAccepts opens chains again whose contract could not be formed later.
func (f *PeerOTCFinisher) FinishAccepts(ctx context.Context) error {
	chains, err := f.negRepo.ListOpenRemoteAccepts(peerUnfinishedAfter)
	if err != nil {
		return err
	}
	var failed error
	for i := range chains {
		if err := f.finishAccept(ctx, &chains[i]); err != nil {
			failed = errors.Join(failed, fmt.Errorf("accept of peer negotiation %d: %w", chains[i].ID, err))
		}
	}
	return failed
}

func (f *PeerOTCFinisher) finishAccept(ctx context.Context, neg *model.OTCNegotiation) error {
	sellerRouting, sellerID := remoteSeller(neg)
	formed, err := f.peerOptionRepo.HasRemoteContractForNegotiation(sellerRouting, remoteNativeIDOf(neg))
	if err != nil {
		return err
	}
	if formed {
		return f.negRepo.CloseRemoteAccept(neg.ID)
	}
	var offer contractsitx.OtcOffer
	if err := json.Unmarshal([]byte(remoteOfferJSONOf(neg)), &offer); err != nil {
		return err
	}
	failed, err := f.acceptFailed(ctx, neg, offer.LastModifiedBy.RoutingNumber == f.ownRouting)
	if err != nil || !failed {
		return err
	}

	var listing *service.ListingKey
	if sellerRouting == f.ownRouting {
		if ownerType, ownerID, err := parseSellerOwner(sellerID); err == nil {
			listing = &service.ListingKey{OwnerType: ownerType, OwnerID: ownerID, Ticker: offer.Ticker}
		}
	}
	undone, err := f.undoer.UndoRemoteAccept(neg.ID, listing)
	if err != nil || !undone {
		return err
	}
	buyerRouting, buyerID := remoteBuyer(neg)
	for id, routing := range map[string]int64{buyerID: buyerRouting, sellerID: sellerRouting} {
		if uid, kind, ok := f.localRecipient(routing, id); ok {
			f.publishPeerNotif(ctx, uid, kind, "OTC_CONTRACT_FAILED",
				map[string]string{"failure_reason": "the banks could not agree on the contract for " + offer.Ticker + "; the negotiation is open again"}, "otc_negotiation", neg.ID)
		}
	}
	return nil
}

// acceptFailed reports whether no contract will be formed. The bank whose side made the last
// offer (ours) sends the transaction, and stores its id before that.
func (f *PeerOTCFinisher) acceptFailed(ctx context.Context, neg *model.OTCNegotiation, ours bool) (bool, error) {
	peerCode := strconv.FormatInt(neg.RoutingNumber, 10)
	if buyerRouting, _ := remoteBuyer(neg); buyerRouting != f.ownRouting {
		peerCode = strconv.FormatInt(buyerRouting, 10)
	} else if sellerRouting, _ := remoteSeller(neg); sellerRouting != f.ownRouting {
		peerCode = strconv.FormatInt(sellerRouting, 10)
	}
	if neg.RemoteAcceptTxID != "" {
		ended, done, known, err := f.ended(ctx, neg.RemoteAcceptTxID, peerCode)
		if err != nil || done {
			return false, err
		}
		if known || ours {
			return ended || !known, nil
		}
	} else if ours {
		return true, nil // the request ended before anything was sent
	}
	// We accepted, and no transaction has come. The other bank knows whether one will.
	sellerRouting, _ := remoteSeller(neg)
	body, code, err := f.dispatch.Proxy(ctx, peerCode, strconv.FormatInt(sellerRouting, 10), remoteNativeIDOf(neg), "GET", "", nil)
	if err != nil {
		return false, err
	}
	var peer struct {
		IsOngoing *bool `json:"isOngoing"`
	}
	if code < 200 || code >= 300 || json.Unmarshal(body, &peer) != nil || peer.IsOngoing == nil {
		return false, fmt.Errorf("bank %s answered %d", peerCode, code)
	}
	// They have accepted it too and the contract follows, or they have cancelled it.
	return *peer.IsOngoing || time.Since(neg.UpdatedAt) > peerGaveUpAfter, nil
}
