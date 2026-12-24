package service_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/interbank-service/internal/model"
	"github.com/exbanka/interbank-service/internal/repository"
	"github.com/exbanka/interbank-service/internal/service"
	"github.com/exbanka/interbank-service/internal/sitx"
)

type fakeHolds struct {
	open              []string
	settled, released []string
}

func (f *fakeHolds) ListStaleOutgoing(context.Context, *accountpb.ListStaleOutgoingRequest, ...grpc.CallOption) (*accountpb.ListStaleOutgoingResponse, error) {
	return &accountpb.ListStaleOutgoingResponse{ReservationKeys: f.open}, nil
}

func (f *fakeHolds) SettleOutgoing(_ context.Context, in *accountpb.SettleOutgoingRequest, _ ...grpc.CallOption) (*accountpb.SettleOutgoingResponse, error) {
	f.settled = append(f.settled, in.ReservationKey)
	return &accountpb.SettleOutgoingResponse{}, nil
}

func (f *fakeHolds) ReleaseOutgoing(_ context.Context, in *accountpb.ReleaseOutgoingRequest, _ ...grpc.CallOption) (*accountpb.ReleaseOutgoingResponse, error) {
	f.released = append(f.released, in.ReservationKey)
	return nil, status.Error(codes.NotFound, "closed meanwhile")
}

func TestHoldReview(t *testing.T) {
	now := time.Now().UTC()
	outbound := func(state string) func(*repository.OutboundPeerTxRepository, *repository.PeerIdempotenceRepository) error {
		return func(out *repository.OutboundPeerTxRepository, _ *repository.PeerIdempotenceRepository) error {
			return out.Create(&model.OutboundPeerTx{IdempotenceKey: "tx", PeerBankCode: "222", TxKind: "payment", PostingsJSON: "[]", Status: state})
		}
	}
	inbound := func(rec model.PeerIdempotenceRecord) func(*repository.OutboundPeerTxRepository, *repository.PeerIdempotenceRepository) error {
		return func(_ *repository.OutboundPeerTxRepository, in *repository.PeerIdempotenceRepository) error {
			rec.PeerBankCode, rec.LocallyGeneratedKey, rec.TxForeignID = "222", "tx", "foreign"
			rec.ResponsePayloadJSON, rec.CreatedAt = "{}", now.Add(-time.Hour)
			return in.Insert(&rec)
		}
	}
	yes := model.PeerIdempotenceRecord{TransactionID: "ours", Status: "done"}

	for name, tc := range map[string]struct {
		key   string
		seed  func(*repository.OutboundPeerTxRepository, *repository.PeerIdempotenceRepository) error
		state string // the answer of the peer to CHECK_STATUS; "" = no answer
		want  string
	}{
		"ours, never sent":            {key: "peer-out:tx", want: "release"},
		"ours, not decided":           {key: "peer-out:tx", seed: outbound("pending"), want: ""},
		"ours, peer voted yes":        {key: "peer-out:tx", seed: outbound("committing"), want: ""},
		"ours, committed":             {key: "peer-out:tx", seed: outbound("committed"), want: "settle"},
		"ours, rolled back":           {key: "peer-out:tx", seed: outbound("rolled_back"), want: "release"},
		"ours, given up":              {key: "111:tx:3", seed: outbound("failed"), want: "release"},
		"ours, otc, peer voted yes":   {key: "111:tx:3", seed: outbound("committing"), want: ""},
		"theirs, never answered":      {key: "222:tx:0", want: "release"},
		"theirs, we voted no":         {key: "222:tx:0", seed: inbound(model.PeerIdempotenceRecord{Status: "done"}), state: "committed", want: "release"},
		"theirs, rolled back":         {key: "222:tx:0", seed: inbound(model.PeerIdempotenceRecord{TransactionID: "ours", Status: "done", RolledBackAt: &now}), want: "release"},
		"theirs, committed":           {key: "222:tx:0", seed: inbound(model.PeerIdempotenceRecord{TransactionID: "ours", Status: "done", CommittedAt: &now}), want: "settle"},
		"theirs, peer committed":      {key: "222:tx:0", seed: inbound(yes), state: "committed", want: "commit 222 foreign"},
		"theirs, peer rolled back":    {key: "222:tx:0", seed: inbound(yes), state: "rolled_back", want: "rollback 222 foreign"},
		"theirs, peer gave up":        {key: "222:tx:0", seed: inbound(yes), state: "dead_letter", want: "rollback 222 foreign"},
		"theirs, peer never heard":    {key: "222:tx:0", seed: inbound(yes), state: "unknown", want: "rollback 222 foreign"},
		"theirs, peer undecided":      {key: "222:tx:0", seed: inbound(yes), state: "prepared", want: ""},
		"theirs, peer does not reply": {key: "222:tx:0", seed: inbound(yes), want: ""},
		"theirs, vote interrupted":    {key: "222:tx:0", seed: inbound(model.PeerIdempotenceRecord{Status: "pending"}), state: "rolled_back", want: "rollback 222 foreign"},
		"unknown key":                 {key: "something", want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			db, out := newCronTestDB(t)
			if err := db.AutoMigrate(&model.PeerIdempotenceRecord{}); err != nil {
				t.Fatal(err)
			}
			in := repository.NewPeerIdempotenceRepository(db)
			if tc.seed != nil {
				if err := tc.seed(out, in); err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.state == "" || r.URL.Path != "/interbank/foreign/status" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_, _ = fmt.Fprintf(w, `{"state":%q}`, tc.state)
			}))
			defer srv.Close()
			lookup := func(_ context.Context, code string) (*sitx.PeerHTTPTarget, error) {
				return &sitx.PeerHTTPTarget{BankCode: code, BaseURL: srv.URL}, nil
			}
			holds, got := &fakeHolds{open: []string{tc.key}}, ""
			record := func(what string) service.InboundFunc {
				return func(_ context.Context, peer, tx string) error {
					got = what + " " + peer + " " + tx
					return nil
				}
			}
			review := service.NewHoldReview(holds, out, in, sitx.NewPeerHTTPClient(http.DefaultClient), lookup,
				record("commit"), record("rollback"), "111", 10*time.Minute, nilRegistry())
			if err := review.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(holds.settled) > 0 {
				got += "settle"
			}
			if len(holds.released) > 0 {
				got += "release"
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
