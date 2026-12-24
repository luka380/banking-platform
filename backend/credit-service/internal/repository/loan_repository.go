package repository

import (
	"crypto/rand"
	"fmt"
	"math/big"

	"github.com/exbanka/credit-service/internal/model"
	"github.com/shopspring/decimal"
	"time"

	"gorm.io/gorm"
)

type LoanRepository struct {
	db *gorm.DB
}

func NewLoanRepository(db *gorm.DB) *LoanRepository {
	return &LoanRepository{db: db}
}

func (r *LoanRepository) GenerateLoanNumber() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1e10))
	if err != nil {
		panic("no random numbers: " + err.Error()) // never happens on the systems we run on
	}
	return fmt.Sprintf("LN%010d", n)
}

func (r *LoanRepository) Create(loan *model.Loan) error {
	return r.db.Create(loan).Error
}

// ListDisbursing returns the loans whose payout has not changed for the given time.
func (r *LoanRepository) ListDisbursing(unchanged time.Duration) ([]model.Loan, error) {
	var out []model.Loan
	err := r.db.Where("disbursing AND updated_at < ?", time.Now().Add(-unchanged)).Order("id").Find(&out).Error
	return out, err
}

func (r *LoanRepository) GetByID(id uint64) (*model.Loan, error) {
	var loan model.Loan
	if err := r.db.First(&loan, id).Error; err != nil {
		return nil, err
	}
	return &loan, nil
}

func (r *LoanRepository) List(clientID uint64, page, pageSize int) ([]model.Loan, int64, error) {
	var loans []model.Loan
	var total int64

	query := r.db.Model(&model.Loan{}).Where("client_id = ?", clientID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	if offset < 0 {
		offset = 0
	}
	if err := query.Offset(offset).Limit(pageSize).Find(&loans).Error; err != nil {
		return nil, 0, err
	}

	return loans, total, nil
}

func (r *LoanRepository) ListAll(typeFilter, accountFilter, statusFilter string, page, pageSize int) ([]model.Loan, int64, error) {
	var loans []model.Loan
	var total int64

	query := r.db.Model(&model.Loan{})
	if typeFilter != "" {
		query = query.Where("loan_type = ?", typeFilter)
	}
	if accountFilter != "" {
		query = query.Where("account_number = ?", accountFilter)
	}
	if statusFilter != "" {
		query = query.Where("status = ?", statusFilter)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	if offset < 0 {
		offset = 0
	}
	if err := query.Offset(offset).Limit(pageSize).Find(&loans).Error; err != nil {
		return nil, 0, err
	}

	return loans, total, nil
}

func (r *LoanRepository) Update(loan *model.Loan) error {
	result := r.db.Save(loan)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("optimistic lock conflict: loan %d was modified concurrently", loan.ID)
	}
	return nil
}

// FindActiveVariableLoansInAmountRange returns all running variable-rate loans
// whose original amount falls within the specified range [amountFrom, amountTo).
// If amountTo is zero, there is no upper bound.
func (r *LoanRepository) FindActiveVariableLoansInAmountRange(amountFrom, amountTo decimal.Decimal) ([]model.Loan, error) {
	query := r.db.Where("status IN ? AND interest_type = ?", []string{"active", "delinquent"}, "variable")
	if !amountTo.IsZero() {
		query = query.Where("amount >= ? AND amount < ?", amountFrom, amountTo)
	} else {
		query = query.Where("amount >= ?", amountFrom)
	}
	var loans []model.Loan
	err := query.Find(&loans).Error
	return loans, err
}
