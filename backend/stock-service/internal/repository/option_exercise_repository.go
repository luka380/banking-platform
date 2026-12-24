package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/shopspring/decimal"

	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
)

var (
	// ErrOptionsReserved — a sell order still holds a part of the options.
	ErrOptionsReserved = svcerr.New(codes.FailedPrecondition, "a sell order holds these options, cancel it first")
	// ErrOptionsChanged — the holding was exercised, sold or bought meanwhile.
	ErrOptionsChanged = svcerr.New(codes.FailedPrecondition, "the holding has changed meanwhile, look at it again")
	// ErrNotEnoughShares — a put needs shares that are not reserved for an order.
	ErrNotEnoughShares = svcerr.New(codes.FailedPrecondition, "insufficient stock holdings to exercise put option")
)

type OptionExerciseRepository struct {
	db *gorm.DB
}

func NewOptionExerciseRepository(db *gorm.DB) *OptionExerciseRepository {
	return &OptionExerciseRepository{db: db}
}

// Start takes the options, and the shares of a put, and stores the pending exercise. Of
// two requests at the same moment only one finds the options.
func (r *OptionExerciseRepository) Start(ex *model.OptionExercise) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var option model.Holding
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&option, ex.HoldingID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && option.Quantity != ex.Option.Quantity {
			return ErrOptionsChanged
		}
		if err != nil {
			return err
		}
		if option.ReservedQuantity > 0 {
			return ErrOptionsReserved
		}
		if ex.OptionType == "put" {
			stock, err := NewHoldingRepository(tx).LockByOwnerAndSecurityTx(tx, option.OwnerType, option.OwnerID, "stock", ex.Stock.SecurityID)
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && stock.Quantity-stock.ReservedQuantity < ex.Stock.Quantity {
				return ErrNotEnoughShares
			}
			if err != nil {
				return err
			}
			ex.Stock.AveragePrice = stock.AveragePrice
			if stock.Quantity -= ex.Stock.Quantity; stock.Quantity == 0 {
				err = tx.Delete(stock).Error
			} else {
				err = tx.Save(stock).Error
			}
			if err != nil {
				return err
			}
		}
		if err := tx.Delete(&option).Error; err != nil {
			return err
		}
		ex.Option = option
		ex.Status = model.OptionExercisePending
		return tx.Create(ex).Error
	})
}

// Settle lets pay move the money of a pending exercise and finishes it: the shares of a call
// are added, the gain of a put is recorded. When pay gets a clear no, everything taken is
// given back and the no is returned. When the answer is unknown the exercise stays pending;
// pay must be safe to repeat. Only one Settle of an exercise runs at a time.
func (r *OptionExerciseRepository) Settle(id uint64, pay func(*model.OptionExercise) error) (*model.OptionExercise, error) {
	var ex model.OptionExercise
	var refused error
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&ex, id).Error; err != nil {
			return err
		}
		if ex.Status != model.OptionExercisePending {
			return nil
		}
		if refused = pay(&ex); refused != nil && saga.Uncertain(refused) {
			return refused
		}
		holdings := NewHoldingRepository(tx)
		put := ex.OptionType == "put"
		if refused != nil {
			ex.Status, ex.Error = model.OptionExerciseFailed, refused.Error()
			option := ex.Option
			option.Version = 1
			if err := holdings.Upsert(context.Background(), &option); err != nil {
				return err
			}
		} else {
			ex.Status = model.OptionExerciseCompleted
			if put {
				if err := NewCapitalGainRepository(tx).Create(exerciseGain(&ex)); err != nil {
					return err
				}
			}
		}
		if put == (refused != nil) { // a put that failed, or a call that did not
			stock := ex.Stock
			if err := holdings.Upsert(context.Background(), &stock); err != nil {
				return err
			}
		}
		return tx.Save(&ex).Error
	})
	if err != nil {
		return nil, err
	}
	return &ex, refused
}

func exerciseGain(ex *model.OptionExercise) *model.CapitalGain {
	key := fmt.Sprintf("option-exercise-%d", ex.ID)
	now := time.Now()
	return &model.CapitalGain{
		OwnerType:        ex.Stock.OwnerType,
		OwnerID:          ex.Stock.OwnerID,
		SecurityType:     "stock",
		Ticker:           ex.Stock.Ticker,
		Quantity:         ex.Stock.Quantity,
		BuyPricePerUnit:  ex.Stock.AveragePrice,
		SellPricePerUnit: ex.StrikePrice,
		TotalGain:        ex.StrikePrice.Sub(ex.Stock.AveragePrice).Mul(decimal.NewFromInt(ex.Stock.Quantity)),
		Currency:         ex.Currency,
		AccountID:        ex.AccountID,
		TaxYear:          now.Year(),
		TaxMonth:         int(now.Month()),
		IdempotencyKey:   &key,
	}
}

// ListPending returns the exercises whose money is not settled yet.
func (r *OptionExerciseRepository) ListPending() ([]uint64, error) {
	var ids []uint64
	err := r.db.Model(&model.OptionExercise{}).Where("status = ?", model.OptionExercisePending).Order("id").Pluck("id", &ids).Error
	return ids, err
}
