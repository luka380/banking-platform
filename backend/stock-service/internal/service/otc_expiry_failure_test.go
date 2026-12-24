package service

import (
	"context"
	"testing"
	"time"

	"github.com/exbanka/stock-service/internal/model"
)

// A contract that cannot be expired is left for the next run; the others are expired.
func TestOTCExpiry_AFailingContractDoesNotStopTheJob(t *testing.T) {
	fx := newAcceptSagaFixture(t)
	bad := fx.mintActiveContract(t)
	good := *bad
	good.ID, good.OfferID, good.SagaID = 0, nil, "other"
	if err := fx.contracts.Create(&good); err != nil {
		t.Fatal(err)
	}
	db := fx.contracts.DB()
	if err := db.Exec("UPDATE option_contracts SET settlement_date = ?", time.Now().AddDate(0, 0, -2)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM holdings").Error; err != nil { // the reservation of the first one points nowhere
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- NewOTCExpiryCron(fx.contracts, fx.holdingResSvc, nil, 10, "02:00", nilRegistry()).RunOnce(context.Background())
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the job never ends")
	}
	for id, want := range map[uint64]string{bad.ID: model.OptionContractStatusActive, good.ID: model.OptionContractStatusExpired} {
		if c, err := fx.contracts.GetByID(id); err != nil || c.Status != want {
			t.Errorf("contract %d is %s (%v), want %s", id, c.Status, err, want)
		}
	}
}

// An exercise has claimed the contract after the job had read its list.
func TestOTCExpiry_LeavesAnExerciseAlone(t *testing.T) {
	fx := newAcceptSagaFixture(t)
	listed := fx.mintActiveContract(t)
	if err := fx.contracts.DB().Exec("UPDATE option_contracts SET status = 'EXERCISING'").Error; err != nil {
		t.Fatal(err)
	}
	if err := NewOTCExpiryCron(fx.contracts, fx.holdingResSvc, nil, 10, "02:00", nilRegistry()).expireContract(context.Background(), listed); err != nil {
		t.Fatal(err)
	}
	c, err := fx.contracts.GetByID(listed.ID)
	seller := uint64(fx.sellerID)
	h, herr := fx.holdings.GetByOwnerAndSecurity(model.OwnerClient, &seller, "stock", fx.stockID)
	if err != nil || herr != nil || c.Status != model.OptionContractStatusExercising || h.ReservedQuantity != 10 {
		t.Errorf("contract %s, %d shares reserved, want EXERCISING and 10", c.Status, h.ReservedQuantity)
	}
}
