package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// TestRecoverPlacementSaga_ForwardResumeOnce proves the no-human auto-resolve
// forward path for order placement: re-driving a completed/stranded placement
// saga neither mints a duplicate order nor double-reserves funds (completed
// steps are skipped on resume), even across repeated recovery invocations.
func TestRecoverPlacementSaga_ForwardResumeOnce(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1))
	fx.accountClient.stub.accountCcy[77] = "USD"

	order, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
		UserID: 5, SystemType: "employee", ListingID: 1, Direction: "buy",
		OrderType: "limit", Quantity: 10, LimitValue: ptrDec(100), AccountID: 77,
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if order.SagaID == "" {
		t.Fatal("saga_id not populated")
	}

	for i := 0; i < 2; i++ {
		if rerr := fx.svc.RecoverPlacementSaga(context.Background(), order.SagaID, order.ID); rerr != nil {
			t.Fatalf("RecoverPlacementSaga #%d: %v", i, rerr)
		}
	}

	if len(fx.orderRepo.orders) != 1 {
		t.Fatalf("recovery minted duplicate order(s): %d rows, want 1", len(fx.orderRepo.orders))
	}
	if len(fx.accountClient.reserveCalls) != 1 {
		t.Fatalf("recovery double-reserved: %d ReserveFunds calls, want 1", len(fx.accountClient.reserveCalls))
	}
	got, err := fx.orderRepo.GetByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if got.Status != "approved" {
		t.Fatalf("order status = %s, want approved", got.Status)
	}
}

// TestRecoverPlacementSaga_NoOrder_NoOp proves a clean no-op when the saga never
// persisted an order (crash before persist_order_pending committed).
func TestRecoverPlacementSaga_NoOrder_NoOp(t *testing.T) {
	fx := newOrderServiceFixture()
	if err := fx.svc.RecoverPlacementSaga(context.Background(), "never-ran-placement", 0); err != nil {
		t.Fatalf("RecoverPlacementSaga: %v", err)
	}
	if len(fx.orderRepo.orders) != 0 {
		t.Fatalf("no-op recovery created orders: %d", len(fx.orderRepo.orders))
	}
}

// agentOrder is a buy order of the agent 21, whose limit row is 99.
func agentOrder(fx *orderServiceFixture) (*fakeActuaryClient, CreateOrderRequest) {
	fx.listingRepo.addListing(rsdListing(1))
	fx.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(1200), decimal.NewFromInt(100))
	fx.accountClient.stub.accountCcy[77] = "RSD"
	actuary := newFakeActuaryClient()
	actuary.setInfo(21, 99, decimal.NewFromInt(1000), decimal.Zero, false)
	fx.svc.WithActuaryClient(actuary)
	return actuary, CreateOrderRequest{
		UserID: 21, SystemType: "employee", ListingID: 1, Direction: "buy",
		OrderType: "limit", Quantity: 5, LimitValue: ptrDec(100), AccountID: 77,
	}
}

func TestPlacement_AnUnknownAnswerIsNotAFailure(t *testing.T) {
	fx := newOrderServiceFixture()
	actuary, req := agentOrder(fx)
	fx.accountClient.reserveErr = status.Error(codes.Unavailable, "account-service is away")

	order, err := fx.svc.CreateOrder(context.Background(), req)
	if err != nil || order.Status != "pending" {
		t.Fatalf("got %+v, %v; want an order that is still being placed", order, err)
	}
	if len(fx.accountClient.releaseCalls) != 0 || len(fx.orderRepo.orders) != 1 {
		t.Fatal("the order was undone although the money may be reserved")
	}
	for name, call := range map[string]func() error{
		"approve": func() error { _, err := fx.svc.ApproveOrder(order.ID, 5, "S"); return err },
		"decline": func() error { _, err := fx.svc.DeclineOrder(order.ID, 5, "S"); return err },
		"cancel":  func() error { _, err := fx.svc.CancelOrder(order.ID, order.OwnerType, order.OwnerID); return err },
	} {
		if err := call(); !errors.Is(err, ErrOrderBeingPlaced) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	fx.accountClient.reserveErr = nil
	for range 2 {
		if err := fx.svc.RecoverPlacementSaga(context.Background(), order.SagaID, order.ID); err != nil {
			t.Fatal(err)
		}
	}
	stored := fx.orderRepo.orders[order.ID]
	if stored.Status != "approved" || stored.Placing || len(actuary.incrementCalls) != 1 {
		t.Errorf("after the recovery: status %s, placing %v, counted %d times", stored.Status, stored.Placing, len(actuary.incrementCalls))
	}
}

func TestPlacement_RecoveryDoesNotReviveACancelledOrder(t *testing.T) {
	fx := newOrderServiceFixture()
	_, req := agentOrder(fx)
	order, err := fx.svc.CreateOrder(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	// The process ended before the last step was noted, and the order was cancelled.
	for _, row := range fx.sagaRepo.rows {
		if row.StepName == string(saga.StepFinalizeOrder) {
			row.Status = model.SagaStatusPending
		}
	}
	if _, err := fx.svc.CancelOrder(order.ID, order.OwnerType, order.OwnerID); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.RecoverPlacementSaga(context.Background(), order.SagaID, order.ID); err != nil {
		t.Fatal(err)
	}
	if got := fx.orderRepo.orders[order.ID].Status; got != "cancelled" {
		t.Errorf("status %s, want cancelled", got)
	}
}

func TestLimit_IsCountedWhenUserServiceComesBack(t *testing.T) {
	fx := newOrderServiceFixture()
	actuary, req := agentOrder(fx)
	order, err := fx.svc.CreateOrder(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if used := actuary.infos[21].UsedLimit; !used.Equal(decimal.NewFromInt(620)) {
		t.Fatalf("used limit %s, want 620", used)
	}
	actuary.countErr = status.Error(codes.Unavailable, "user-service is away")
	if _, err := fx.svc.CancelOrder(order.ID, order.OwnerType, order.OwnerID); err != nil {
		t.Fatal(err)
	}
	actuary.countErr = nil
	engine := NewOrderExecutionEngine(context.Background(), fx.orderRepo, newMockOrderTxRepo(), fx.listingRepo, fx.settingRepo, nil, nil)
	engine.SetLimits(actuary)
	fx.orderRepo.orders[order.ID].ReleasePending = false
	engine.executeOrder(context.Background(), order.ID)
	if used := actuary.infos[21].UsedLimit; !used.IsZero() {
		t.Errorf("used limit %s after the order was cancelled, want 0", used)
	}
	if fx.orderRepo.orders[order.ID].LimitPending {
		t.Error("the order is still waiting to be counted")
	}
}

func TestStopOrder_ReservesAtLeastTheStopPrice(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1)) // the price is about 100
	fx.accountClient.stub.accountCcy[77] = "USD"
	if _, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
		UserID: 5, SystemType: "employee", ListingID: 1, Direction: "buy",
		OrderType: "stop", Quantity: 10, StopValue: ptrDec(300), AccountID: 77,
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.accountClient.reserveCalls[0].Amount; got.LessThan(decimal.NewFromInt(3000)) {
		t.Errorf("reserved %s for 10 pieces that are bought at 300 or more", got)
	}
}

// The process ended between two steps of a placement, so no step looks stuck.
func TestFinishPlacements(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1))
	fx.accountClient.stub.accountCcy[77] = "USD"
	placed, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
		UserID: 5, SystemType: "employee", ListingID: 1, Direction: "buy", OrderType: "limit", Quantity: 10, LimitValue: ptrDec(100), AccountID: 77,
	})
	if err != nil {
		t.Fatal(err)
	}
	left := *placed
	left.ID, left.SagaID, left.Status, left.Placing, left.ApprovedBy = 0, "left", "pending", true, ""
	left.LastModification = time.Now()
	if err := fx.orderRepo.Create(&left); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		age    time.Duration
		status string
	}{{0, "pending"}, {5 * time.Minute, "approved"}} {
		stored := fx.orderRepo.orders[left.ID]
		stored.LastModification = time.Now().Add(-step.age)
		if err := fx.svc.FinishPlacements(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got, err := fx.orderRepo.GetByID(left.ID); err != nil || got.Status != step.status {
			t.Errorf("after %s the order is %s (%v), want %s", step.age, got.Status, err, step.status)
		}
	}
	if n := len(fx.accountClient.reserveCalls); n != 2 {
		t.Errorf("%d reservations for two orders", n)
	}
}
