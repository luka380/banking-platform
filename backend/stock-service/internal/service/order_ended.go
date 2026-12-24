package service

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

// settlementPassed reports whether a futures contract or an option has ended. Stocks and
// forex pairs do not end.
func (s *OrderService) settlementPassed(listing *model.Listing) bool {
	end := s.settlementDate(listing.SecurityType, listing.SecurityID)
	return !end.IsZero() && time.Now().After(end)
}

// settlementDate returns the end of a contract, or the zero time when there is none.
func (s *OrderService) settlementDate(securityType string, securityID uint64) time.Time {
	if s.securityRepo == nil {
		return time.Time{}
	}
	var date time.Time
	var err error
	switch securityType {
	case "futures":
		date, err = s.securityRepo.GetFuturesSettlementDate(securityID)
	case "option":
		date, err = s.securityRepo.GetOptionSettlementDate(securityID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return time.Now().Add(-time.Second) // options are deleted after their end
		}
	}
	if err != nil {
		log.Printf("WARN: settlement date of %s %d: %v", securityType, securityID, err)
		return time.Time{}
	}
	return date
}

// CloseIfEnded cancels an order whose contract has ended, releases what it holds and tells the
// owner. It reports whether the order is closed. What somebody still holds can be sold after
// the end, so a sell order placed later stays open.
func (s *OrderService) CloseIfEnded(order *model.Order) (bool, error) {
	end := s.settlementDate(order.SecurityType, order.Listing.SecurityID)
	if end.IsZero() || !time.Now().After(end) || (order.Direction == "sell" && order.CreatedAt.After(end)) {
		return false, nil
	}
	if err := s.closeOrder(order, "cancelled"); err != nil {
		return false, err
	}
	s.announceCancelled(order)
	return true, nil
}

// CloseEnded cancels the open orders on contracts that have ended, also those that wait for a
// supervisor.
func (s *OrderService) CloseEnded(context.Context) error {
	orders, err := s.orderRepo.ListOpen("futures", "option")
	if err != nil {
		return err
	}
	for i := range orders {
		if _, err := s.CloseIfEnded(&orders[i]); err != nil {
			log.Printf("WARN: order %d on an ended contract is cancelled later: %v", orders[i].ID, err)
		}
	}
	return nil
}

// CloseAll cancels every open order. The securities are about to be replaced.
func (s *OrderService) CloseAll(context.Context) error {
	orders, err := s.orderRepo.ListOpen()
	if err != nil {
		return err
	}
	for i := range orders {
		if err := s.closeOrder(&orders[i], "cancelled"); err != nil {
			log.Printf("WARN: order %d has changed and is cancelled later: %v", orders[i].ID, err)
			continue
		}
		s.announceCancelled(&orders[i])
	}
	return nil
}

func (s *OrderService) announceCancelled(order *model.Order) {
	if s.producer != nil {
		go func() { _ = s.producer.PublishOrderCancelled(context.Background(), buildOrderEvent(order)) }()
	}
	s.notifyOrder(order, "ORDER_CANCELLED", map[string]string{
		"direction": order.Direction, "quantity": strconv.FormatInt(order.Quantity, 10), "ticker": order.Ticker,
	})
}
