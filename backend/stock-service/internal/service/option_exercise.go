package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	contract "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// OptionExerciseRepo stores the exercises of listed options, see
// repository.OptionExerciseRepository.
type OptionExerciseRepo interface {
	Start(ex *model.OptionExercise) error
	Settle(id uint64, pay func(*model.OptionExercise) error) (*model.OptionExercise, error)
	ListPending() ([]uint64, error)
}

// Notifier sends a notification to a client.
type Notifier interface {
	PublishGeneralNotification(ctx context.Context, msg contract.GeneralNotificationMessage) error
}

// WithOptionExercises sets where the exercises are stored and how a client hears about one
// that was finished later.
func (s *PortfolioService) WithOptionExercises(repo OptionExerciseRepo, notifier Notifier) *PortfolioService {
	cp := *s
	cp.exercises = repo
	cp.notifier = notifier
	return &cp
}

// ExerciseOption exercises an option holding if it's in the money and not
// expired. Ownership is enforced on (owner_type, owner_id) so cross-owner ID
// collisions cannot exercise another owner's option.
//
// The options and the shares of a put are taken before the money moves. When the answer of
// account-service is lost, the result is "pending" and FinishExercises goes on.
func (s *PortfolioService) ExerciseOption(holdingID uint64, ownerType model.OwnerType, ownerID *uint64) (*ExerciseResult, error) {
	holding, err := s.GetHoldingByID(holdingID)
	if err != nil {
		return nil, err
	}
	if holding.OwnerType != ownerType || !ownerIDEqual(holding.OwnerID, ownerID) {
		return nil, fmt.Errorf("holding does not belong to user: %w", ErrHoldingOwnership)
	}
	if holding.SecurityType != "option" {
		return nil, fmt.Errorf("holding is not an option: %w", ErrHoldingNotOption)
	}
	option, err := s.optionRepo.GetByID(holding.SecurityID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("option not found: %w", ErrOptionNotFound)
	}
	if err != nil {
		return nil, err
	}
	if time.Now().After(option.SettlementDate) {
		return nil, fmt.Errorf("option has expired (settlement date passed): %w", ErrOptionExpired)
	}
	listing, err := s.listingRepo.GetBySecurityIDAndType(option.StockID, "stock")
	if err != nil {
		return nil, fmt.Errorf("stock listing not found for option's underlying: %w", ErrListingNotFound)
	}

	gain := listing.Price.Sub(option.StrikePrice)
	if option.OptionType == "call" && !gain.IsPositive() {
		return nil, fmt.Errorf("call option is not in the money: %w", ErrCallNotInTheMoney)
	}
	if option.OptionType == "put" {
		if gain = gain.Neg(); !gain.IsPositive() {
			return nil, fmt.Errorf("put option is not in the money: %w", ErrPutNotInTheMoney)
		}
	}
	stock, err := s.stockRepo.GetByID(option.StockID)
	if err != nil {
		return nil, err
	}
	shares := holding.Quantity * option.ContractSizeValue()
	amount, err := s.strikeInAccountCurrency(holding.AccountID, option, shares, listing.Exchange.Currency)
	if err != nil {
		return nil, err
	}

	ex := &model.OptionExercise{
		HoldingID:  holdingID,
		OptionType: option.OptionType,
		Option:     *holding,
		Stock: model.Holding{
			OwnerType:     holding.OwnerType,
			OwnerID:       holding.OwnerID,
			UserFirstName: holding.UserFirstName,
			UserLastName:  holding.UserLastName,
			SecurityType:  "stock",
			SecurityID:    option.StockID,
			ListingID:     listing.ID,
			Ticker:        stock.Ticker,
			Name:          stock.Name,
			Quantity:      shares,
			AveragePrice:  option.StrikePrice,
			AccountID:     holding.AccountID,
		},
		AccountID:   holding.AccountID,
		Amount:      amount,
		StrikePrice: option.StrikePrice,
		Currency:    listing.Exchange.Currency,
		Profit:      gain.Mul(decimal.NewFromInt(shares)),
	}
	if err := s.exercises.Start(ex); err != nil {
		return nil, err
	}
	settled, err := s.exercises.Settle(ex.ID, s.payStrike)
	if err != nil && saga.Uncertain(err) {
		log.Printf("WARN: exercise %d of holding %d is not finished: %v", ex.ID, holdingID, err)
		settled, err = ex, nil
	}
	if err == nil && settled.Status == model.OptionExerciseFailed {
		err = status.Error(codes.FailedPrecondition, settled.Error)
	}
	if err != nil {
		return nil, err
	}
	return &ExerciseResult{
		ID:                holdingID,
		OptionTicker:      holding.Ticker,
		ExercisedQuantity: holding.Quantity,
		SharesAffected:    shares,
		Profit:            ex.Profit,
		Status:            settled.Status,
	}, nil
}

// payStrike takes the strike price of a call from the account, or adds that of a put.
func (s *PortfolioService) payStrike(ex *model.OptionExercise) error {
	key := fmt.Sprintf("option-exercise-%d", ex.ID)
	if ex.OptionType == "call" {
		return s.debitAccount(ex.AccountID, ex.Amount, key)
	}
	return s.creditAccount(ex.AccountID, ex.Amount, key)
}

// FinishExercises asks again about the money of every exercise that has no answer yet, and
// tells the client what came out of it.
func (s *PortfolioService) FinishExercises(ctx context.Context) error {
	ids, err := s.exercises.ListPending()
	if err != nil {
		return err
	}
	for _, id := range ids {
		ex, err := s.exercises.Settle(id, s.payStrike)
		if ex == nil {
			log.Printf("WARN: exercise %d is still not finished: %v", id, err)
			continue
		}
		if s.notifier == nil || ex.Option.OwnerType != model.OwnerClient || ex.Option.OwnerID == nil {
			continue
		}
		kind := "OPTION_EXERCISED"
		if ex.Status == model.OptionExerciseFailed {
			kind = "OPTION_EXERCISE_FAILED"
		}
		if err := s.notifier.PublishGeneralNotification(ctx, contract.GeneralNotificationMessage{
			UserID: *ex.Option.OwnerID, Type: kind, RefType: "holding", RefID: ex.HoldingID,
			Data: map[string]string{
				"ticker": ex.Option.Ticker, "quantity": strconv.FormatInt(ex.Option.Quantity, 10),
				"shares": strconv.FormatInt(ex.Stock.Quantity, 10), "stock": ex.Stock.Ticker,
			},
		}); err != nil {
			log.Printf("WARN: notification about exercise %d: %v", id, err)
		}
	}
	return nil
}
