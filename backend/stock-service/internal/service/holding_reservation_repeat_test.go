package service

import (
	"context"
	"testing"

	"github.com/exbanka/stock-service/internal/model"
)

// The service can stop after a step was stored and before the saga noted it. The recovery
// then repeats the step, also when all the shares are held or already gone.
func TestHoldingReservation_RepeatOfAStoredStep(t *testing.T) {
	const all = 100 // the holding of the fixture
	ctx := context.Background()
	for name, steps := range map[string]func(*HoldingReservationService, *model.Holding) []func() error{
		"order": func(svc *HoldingReservationService, h *model.Holding) []func() error {
			return []func() error{
				func() error {
					_, err := svc.Reserve(ctx, h.OwnerType, h.OwnerID, "stock", h.SecurityID, 71, all)
					return err
				},
				func() error { _, err := svc.PartialSettle(ctx, 71, 710, all); return err },
			}
		},
		"contract": func(svc *HoldingReservationService, h *model.Holding) []func() error {
			return []func() error{
				func() error {
					_, err := svc.ReserveForOTCContract(ctx, h.OwnerType, h.OwnerID, "stock", h.SecurityID, 72, all)
					return err
				},
				func() error { _, err := svc.ConsumeForOTCContract(ctx, 72, all, 720); return err },
			}
		},
		"contract with another bank": func(svc *HoldingReservationService, h *model.Holding) []func() error {
			return []func() error{
				func() error {
					_, err := svc.ReserveForPeerOptionContract(ctx, h.OwnerType, h.OwnerID, "stock", h.Ticker, 73, all)
					return err
				},
				func() error { _, err := svc.ConsumeForPeerOptionContract(ctx, 73, all); return err },
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, holdings, h := newHoldingReservationFixture(t)
			for i, step := range steps(svc, h) {
				for try := 1; try <= 2; try++ {
					if err := step(); err != nil {
						t.Fatalf("step %d, attempt %d: %v", i+1, try, err)
					}
				}
			}
			if got, err := holdings.GetByID(h.ID); err == nil && (got.Quantity != 0 || got.ReservedQuantity != 0) {
				t.Errorf("%d shares left, %d held, want none", got.Quantity, got.ReservedQuantity)
			}
		})
	}
}
