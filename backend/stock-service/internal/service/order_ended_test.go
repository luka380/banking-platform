package service

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

func endedOrder(fx *orderServiceFixture, id uint64, securityType, direction, status string, created time.Time) {
	client := uint64(9)
	fx.orderRepo.orders[id] = &model.Order{
		ID: id, ListingID: 3, Listing: model.Listing{ID: 3, SecurityType: securityType, SecurityID: 30}, SecurityType: securityType,
		OwnerType: model.OwnerClient, OwnerID: &client, Ticker: "CL", Direction: direction, OrderType: "limit", Status: status,
		Quantity: 2, RemainingPortions: 2, CreatedAt: created,
	}
}

func TestCloseEnded(t *testing.T) {
	now := time.Now()
	fx := newOrderServiceFixture()
	fx.securityRepo.settlementDate = now.Add(-time.Hour)
	endedOrder(fx, 1, "futures", "buy", "approved", now.Add(-2*time.Hour))
	endedOrder(fx, 2, "futures", "buy", "pending", now) // also when the date was moved later
	endedOrder(fx, 3, "futures", "sell", "approved", now.Add(-2*time.Hour))
	endedOrder(fx, 4, "futures", "sell", "approved", now) // the owner gets rid of the contract
	endedOrder(fx, 5, "stock", "buy", "approved", now.Add(-2*time.Hour))
	if err := fx.svc.CloseEnded(context.Background()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint64]string{1: "cancelled", 2: "cancelled", 3: "cancelled", 4: "approved", 5: "approved"} {
		if got := fx.orderRepo.orders[id].Status; got != want {
			t.Errorf("order %d is %s, want %s", id, got, want)
		}
	}
	if len(fx.accountClient.releaseCalls) != 2 || len(fx.holdingSvc.releaseCalls) != 1 {
		t.Errorf("released money of %v and shares of %v", fx.accountClient.releaseCalls, fx.holdingSvc.releaseCalls)
	}
	time.Sleep(50 * time.Millisecond)
	if n := findNotif(fx.producer, "ORDER_CANCELLED"); n == nil || n.UserID != 9 {
		t.Errorf("notice: %+v", n)
	}
}

// An option is deleted after its end; its listing stays.
func TestCloseEnded_DeletedOption(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.securityRepo.err = gorm.ErrRecordNotFound
	endedOrder(fx, 1, "option", "buy", "approved", time.Now().Add(-time.Hour))
	if err := fx.svc.CloseEnded(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fx.orderRepo.orders[1].Status; got != "cancelled" {
		t.Errorf("the order is %s", got)
	}
}

func TestEngine_NeverFillsAnEndedContract(t *testing.T) {
	order := openOrder()
	fill := &scriptedFill{}
	engine, orders := resumeEngine(order, newMockOrderTxRepo(), fill)
	asked := 0
	engine.SetEnded(func(o *model.Order) (bool, error) {
		asked++
		if asked < 2 { // it ends while the order waits for its turn
			return false, nil
		}
		o.Close("cancelled")
		return true, orders.Update(o)
	})
	engine.executeOrder(context.Background(), order.ID)
	if got := orders.orders[order.ID]; len(fill.txns) != 0 || got.Status != "cancelled" {
		t.Errorf("the order is %s with %d fills", got.Status, len(fill.txns))
	}
}

// A closed order gives its money back, whatever the source of the securities is next.
func TestCloseAll(t *testing.T) {
	fx := newOrderServiceFixture()
	endedOrder(fx, 1, "stock", "buy", "approved", time.Now())
	endedOrder(fx, 2, "stock", "sell", "pending", time.Now())
	if err := fx.svc.CloseAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fx.orderRepo.orders[1].Status != "cancelled" || fx.orderRepo.orders[2].Status != "cancelled" ||
		len(fx.accountClient.releaseCalls) != 1 || len(fx.holdingSvc.releaseCalls) != 1 {
		t.Errorf("orders %+v, released %v %v", fx.orderRepo.orders, fx.accountClient.releaseCalls, fx.holdingSvc.releaseCalls)
	}
}
