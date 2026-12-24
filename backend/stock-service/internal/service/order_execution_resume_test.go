package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// scriptedFill answers with the given errors, then with success, and remembers which
// transactions it was asked to process.
type scriptedFill struct {
	answers    []error
	txns       []uint64
	releaseErr error
	released   int
}

func (f *scriptedFill) ProcessBuyFill(_ *model.Order, txn *model.OrderTransaction) error {
	f.txns = append(f.txns, txn.ID)
	if len(f.answers) == 0 {
		return nil
	}
	err := f.answers[0]
	f.answers = f.answers[1:]
	return err
}
func (f *scriptedFill) ProcessSellFill(o *model.Order, txn *model.OrderTransaction) error {
	return f.ProcessBuyFill(o, txn)
}
func (f *scriptedFill) ReleaseResidualReservation(context.Context, uint64) error {
	if f.releaseErr != nil {
		return f.releaseErr
	}
	f.released++
	return nil
}

func resumeEngine(order *model.Order, txns *mockOrderTxRepo, fill *scriptedFill) (*OrderExecutionEngine, *mockOrderRepo) {
	orders := newMockOrderRepo()
	orders.orders[order.ID] = order
	listing := &model.Listing{
		ID: 7, Volume: 1_000_000_000, Price: decimal.NewFromInt(100),
		High: decimal.NewFromInt(100), Low: decimal.NewFromInt(100),
	}
	orders.finished = func(id uint64) {
		for i := range txns.txns {
			if txns.txns[i].ID == id {
				txns.txns[i].Pending = false
			}
		}
	}
	return NewOrderExecutionEngine(context.Background(), orders, txns, &fakeBaseCtxListingRepo{l: listing},
		&fakeBaseCtxSettingRepo{}, fakeBaseCtxPublisher{}, fill), orders
}

func openOrder() *model.Order {
	client := uint64(7)
	return &model.Order{
		ID: 42, Status: "approved", Direction: "buy", Quantity: 3, RemainingPortions: 3, AllOrNone: true,
		OwnerType: model.OwnerClient, OwnerID: &client, ListingID: 7, OrderType: "market", ContractSize: 1,
	}
}

// An unknown result must not lead to a second transaction or to the end of the order.
func TestEngine_UnknownResultRepeatsTheSameTransaction(t *testing.T) {
	unknown := fmt.Errorf("%w: no answer", saga.ErrInterrupted)
	fill := &scriptedFill{answers: []error{unknown, unknown}}
	txns := newMockOrderTxRepo()
	engine, orders := resumeEngine(openOrder(), txns, fill)
	engine.executeOrder(context.Background(), 42)

	if len(txns.txns) != 1 || len(fill.txns) != 3 {
		t.Errorf("%d transactions, processed %d times; want 1 and 3", len(txns.txns), len(fill.txns))
	}
	if o := orders.orders[42]; !o.IsDone || o.Status != "approved" || o.ReleasePending || fill.released != 1 {
		t.Errorf("order after the fill: %+v, released %d times", o, fill.released)
	}
}

// After a restart the engine finishes the transaction it finds, also when the order was
// cancelled in between, and does not start another one.
func TestEngine_FinishesPendingTransactionOfCancelledOrder(t *testing.T) {
	order := openOrder()
	order.Close("cancelled")
	txns := newMockOrderTxRepo()
	txns.txns = []model.OrderTransaction{{ID: 9, OrderID: 42, Quantity: 2, Pending: true, PricePerUnit: decimal.NewFromInt(100)}}
	fill := &scriptedFill{}
	engine, orders := resumeEngine(order, txns, fill)
	engine.executeOrder(context.Background(), 42)

	if len(fill.txns) != 1 || fill.txns[0] != 9 {
		t.Errorf("processed %v, want [9]", fill.txns)
	}
	if o := orders.orders[42]; o.RemainingPortions != 1 || o.Status != "cancelled" || o.ReleasePending {
		t.Errorf("order: %+v", o)
	}
}

// A release that fails is repeated.
func TestEngine_RepeatsFailedRelease(t *testing.T) {
	order := openOrder()
	order.Close("declined")
	fill := &scriptedFill{releaseErr: errors.New("account-service is away")}
	engine, orders := resumeEngine(order, newMockOrderTxRepo(), fill)
	engine.executeOrder(context.Background(), 42)
	if ids, _ := orders.ListUnfinished(); len(ids) != 1 {
		t.Fatalf("unfinished orders: %v, want the declined one", ids)
	}
	fill.releaseErr = nil
	engine.executeOrder(context.Background(), 42)
	if ids, _ := orders.ListUnfinished(); len(ids) != 0 || fill.released != 1 {
		t.Errorf("unfinished orders: %v, released %d times", ids, fill.released)
	}
}
