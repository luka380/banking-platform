package service

import (
	"context"

	"github.com/shopspring/decimal"

	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// mockExercises does the work of repository.OptionExerciseRepository on the maps of the mocks.
type mockExercises struct {
	holdings *mockHoldingRepo
	gains    *mockCapitalGainRepo
	rows     []*model.OptionExercise
}

func (m *mockExercises) Start(ex *model.OptionExercise) error {
	if ex.OptionType == "put" {
		stock, err := m.holdings.GetByOwnerAndSecurity(ex.Stock.OwnerType, ex.Stock.OwnerID, "stock", ex.Stock.SecurityID)
		if err != nil || stock.Quantity-stock.ReservedQuantity < ex.Stock.Quantity {
			return repository.ErrNotEnoughShares
		}
		ex.Stock.AveragePrice = stock.AveragePrice
		stock.Quantity -= ex.Stock.Quantity
		if err := m.holdings.Update(stock); err != nil {
			return err
		}
	}
	if err := m.holdings.Delete(ex.HoldingID); err != nil {
		return err
	}
	m.rows = append(m.rows, ex)
	ex.ID, ex.Status = uint64(len(m.rows)), model.OptionExercisePending
	return nil
}

func (m *mockExercises) Settle(id uint64, pay func(*model.OptionExercise) error) (*model.OptionExercise, error) {
	ex := m.rows[id-1]
	if err := pay(ex); err != nil {
		if !saga.Uncertain(err) {
			ex.Status = model.OptionExerciseFailed
			return ex, err
		}
		return nil, err
	}
	ex.Status = model.OptionExerciseCompleted
	if ex.OptionType == "call" {
		stock := ex.Stock
		return ex, m.holdings.Upsert(context.Background(), &stock)
	}
	return ex, m.gains.Create(&model.CapitalGain{TotalGain: ex.StrikePrice.Sub(ex.Stock.AveragePrice).Mul(decimal.NewFromInt(ex.Stock.Quantity))})
}

func (m *mockExercises) ListPending() ([]uint64, error) { return nil, nil }
