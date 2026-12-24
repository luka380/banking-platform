package service

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"gorm.io/gorm"

	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
)

// FinishPlacements continues the placement of orders that their request could not end. An order
// is placed afterwards, or gone.
func (s *OrderService) FinishPlacements(ctx context.Context) error {
	orders, err := s.orderRepo.ListPlacing(unfinishedAfter)
	if err != nil {
		return err
	}
	for i := range orders {
		if err := s.RecoverPlacementSaga(ctx, orders[i].SagaID, orders[i].ID); err != nil {
			log.Printf("WARN: placement of order %d is not finished: %v", orders[i].ID, err)
		}
	}
	return nil
}

// RecoverPlacementSaga auto-resolves a crash-stranded order-placement saga with
// no human intervention. Called by the saga-recovery reconciler for any stuck
// placement step; idempotent.
//
// The order row (assembled with every needed field and stamped with sagaID
// before the saga runs) is the recovery anchor:
//   - No order for this saga → it crashed before persist_order_pending
//     committed; nothing is reservable/committed, so this is a clean no-op (the
//     user can re-place).
//   - Otherwise rebuild the identical saga from the persisted order + its
//     listing, then Compensate when it was already rolling back (delete order,
//     release reservation) or Execute to forward-resume to approved/pending.
//     persist is an idempotent mint and the reservation step is keyed, so the
//     replay is safe.
//
// The Kafka/notification side effects from the request path are skipped on recovery: they
// are best-effort.
func (s *OrderService) RecoverPlacementSaga(ctx context.Context, sagaID string, orderID uint64) error {
	if sagaID == "" {
		return svcerr.New(codes.Internal, "recover placement saga: empty sagaID")
	}
	order, err := s.orderRepo.GetBySagaID(sagaID)
	if errors.Is(err, gorm.ErrRecordNotFound) || order == nil {
		return nil // never persisted — nothing to drive or roll back
	}
	if err != nil {
		return fmt.Errorf("recover placement saga %s: load order: %w", sagaID, err)
	}

	// Resolve the listing (GetBySagaID preloads it; fall back to a direct load).
	listing := &order.Listing
	if listing.ID == 0 {
		l, lerr := s.listingRepo.GetByID(order.ListingID)
		if lerr != nil {
			return fmt.Errorf("recover placement saga %s: load listing %d: %w", sagaID, order.ListingID, lerr)
		}
		listing = l
	}

	reserveAmount := decimal.Zero
	if order.ReservationAmount != nil {
		reserveAmount = *order.ReservationAmount
	}
	// systemType is reconstructed from the persisted owner (the request's
	// system_type isn't stored). Bank-owned (incl. fund orders) → "bank";
	// otherwise "client". This only feeds the finalize step's ApprovedBy label.
	systemType := "client"
	if order.OwnerType == model.OwnerBank {
		systemType = "bank"
	}

	sg, state := s.buildPlacementSaga(sagaID, placementParams{
		order:           order,
		listing:         listing,
		orderOwnerType:  order.OwnerType,
		orderOwnerID:    order.OwnerID,
		direction:       order.Direction,
		quantity:        order.Quantity,
		accountID:       order.AccountID,
		reserveAmount:   reserveAmount,
		reserveCurrency: order.ReservationCurrency,
		systemType:      systemType,
	})

	rollingBack := false
	if chk, ok := s.sagaRepo.(sagaCompensationChecker); ok {
		has, herr := chk.HasCompensations(sagaID)
		if herr != nil {
			return fmt.Errorf("recover placement saga %s: compensation check: %w", sagaID, herr)
		}
		rollingBack = has
	}
	if rollingBack {
		return sg.Compensate(ctx, state)
	}
	return sg.Execute(ctx, state)
}
