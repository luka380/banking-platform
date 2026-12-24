package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/exbanka/credit-service/internal/repository"
)

type bankAccountList struct {
	accountpb.BankAccountServiceClient
}

func (bankAccountList) ListBankAccounts(context.Context, *accountpb.ListBankAccountsRequest, ...grpc.CallOption) (*accountpb.ListBankAccountsResponse, error) {
	return &accountpb.ListBankAccountsResponse{Accounts: []*accountpb.AccountResponse{
		{AccountNumber: "FUND-EUR", CurrencyCode: "EUR", AccountCategory: "investment_fund"},
		{AccountNumber: "BANK-EUR", CurrencyCode: "EUR"},
		{AccountNumber: "BANK-RSD", CurrencyCode: "RSD"},
	}}, nil
}

// newDueLoan stores a loan of 12,000 at 12% a year whose first of two
// installments was due an hour ago.
func newDueLoan(t *testing.T, currency string) (*gorm.DB, *model.Loan, *mockCronAccountClient, *CronService) {
	t.Helper()
	db := newCronTestDB(t)
	loan := &model.Loan{
		LoanNumber: "LN-DUE", ClientID: 1, AccountNumber: "BORROWER", Status: "active",
		CurrencyCode: currency, InterestType: "fixed",
		Amount: decimal.NewFromInt(12000), RemainingDebt: decimal.NewFromInt(12000),
	}
	require.NoError(t, db.Create(loan).Error)
	for _, due := range []time.Time{time.Now().Add(-time.Hour), time.Now().AddDate(0, 1, 0)} {
		require.NoError(t, db.Create(&model.Installment{
			LoanID: loan.ID, Amount: decimal.NewFromInt(6120), InterestRate: decimal.NewFromInt(12),
			CurrencyCode: currency, Status: "unpaid", ExpectedDate: due,
		}).Error)
	}
	accounts := &mockCronAccountClient{}
	cron := NewCronService(NewInstallmentService(repository.NewInstallmentRepository(db)),
		NewLoanService(repository.NewLoanRepository(db)), accounts, bankAccountList{}, nil, nil, nil,
		db, nilRegistry())
	return db, loan, accounts, cron
}

func TestCollect_ChargesDueInstallmentAndUpdatesLoan(t *testing.T) {
	db, loan, accounts, cron := newDueLoan(t, "RSD")
	cron.collectDueInstallments(context.Background())

	require.Len(t, accounts.calls, 2, "the borrower is charged and the bank credited")
	assert.Equal(t, "BORROWER", accounts.calls[0].account)
	assert.Equal(t, "-6120.0000", accounts.calls[0].amount)
	assert.Equal(t, "BANK-RSD", accounts.calls[1].account)

	var insts []model.Installment
	require.NoError(t, db.Order("id").Find(&insts).Error)
	assert.Equal(t, "paid", insts[0].Status)
	assert.NotNil(t, insts[0].ActualDate)
	assert.Equal(t, "unpaid", insts[1].Status)

	var got model.Loan
	require.NoError(t, db.First(&got, loan.ID).Error)
	// One month of interest is 120, so 6,000 of the 6,120 pays off the debt.
	assert.Equal(t, "6000", got.RemainingDebt.String())
	assert.WithinDuration(t, insts[1].ExpectedDate, got.NextInstallmentDate, time.Second)

	cron.collectDueInstallments(context.Background())
	assert.Len(t, accounts.calls, 2, "a paid installment is not charged again")
}

// A loan that was approved but never paid out has installments too. They are not charged.
func TestCollect_SkipsLoansThatWereNotPaidOut(t *testing.T) {
	for _, status := range []string{"approved", "disbursement_failed"} {
		t.Run(status, func(t *testing.T) {
			db, loan, accounts, cron := newDueLoan(t, "RSD")
			require.NoError(t, db.Model(&model.Loan{}).Where("id = ?", loan.ID).UpdateColumn("status", status).Error)
			cron.collectDueInstallments(context.Background())
			assert.Empty(t, accounts.calls)
		})
	}
}

func TestCollect_RetriesFailedInstallmentAfterDeadline(t *testing.T) {
	db, _, accounts, cron := newDueLoan(t, "RSD")
	accounts.err = status.Error(codes.FailedPrecondition, "insufficient funds")
	cron.collectDueInstallments(context.Background())

	var inst model.Installment
	require.NoError(t, db.Order("id").First(&inst).Error)
	assert.Equal(t, "overdue", inst.Status)
	require.NotNil(t, inst.NextAttemptAt)

	accounts.err, accounts.calls = nil, nil
	cron.collectDueInstallments(context.Background())
	assert.Empty(t, accounts.calls, "no new attempt before the deadline")

	require.NoError(t, db.Model(&model.Installment{}).Where("id = ?", inst.ID).
		UpdateColumn("next_attempt_at", time.Now().Add(-time.Minute)).Error)
	cron.collectDueInstallments(context.Background())
	assert.Len(t, accounts.calls, 2)
}

func TestCollect_LastInstallmentPaysOffLoan(t *testing.T) {
	db, loan, _, cron := newDueLoan(t, "RSD")
	require.NoError(t, db.Model(&model.Installment{}).Where("1 = 1").
		UpdateColumn("expected_date", time.Now().Add(-time.Hour)).Error)
	cron.collectDueInstallments(context.Background())

	var got model.Loan
	require.NoError(t, db.First(&got, loan.ID).Error)
	assert.Equal(t, "paid_off", got.Status)
	assert.True(t, got.RemainingDebt.IsZero())
}

func TestCollect_ForeignLoanGoesToBankAccountInThatCurrency(t *testing.T) {
	_, _, accounts, cron := newDueLoan(t, "EUR")
	cron.collectDueInstallments(context.Background())
	require.Len(t, accounts.calls, 2)
	assert.Equal(t, "BANK-EUR", accounts.calls[1].account)
}

func TestCollect_LoanIsDelinquentUntilNothingIsLate(t *testing.T) {
	for _, interestType := range []string{"fixed", "variable"} {
		t.Run(interestType, func(t *testing.T) {
			db, loan, accounts, cron := newDueLoan(t, "RSD")
			require.NoError(t, db.Model(&model.Loan{}).Where("id = ?", loan.ID).UpdateColumn("interest_type", interestType).Error)
			require.NoError(t, db.Create(&model.Installment{
				LoanID: loan.ID, Amount: decimal.NewFromInt(100), InterestRate: decimal.NewFromInt(12),
				CurrencyCode: "RSD", Status: "unpaid", ExpectedDate: time.Now().Add(-time.Minute),
			}).Error)
			loanStatus := func() string {
				var got model.Loan
				require.NoError(t, db.First(&got, loan.ID).Error)
				return got.Status
			}
			retry := func(where string) {
				require.NoError(t, db.Model(&model.Installment{}).Where(where).
					UpdateColumn("next_attempt_at", time.Now().Add(-time.Minute)).Error)
				cron.collectDueInstallments(context.Background())
			}

			accounts.err = status.Error(codes.FailedPrecondition, "insufficient funds")
			cron.collectDueInstallments(context.Background())
			assert.Equal(t, "delinquent", loanStatus())
			retry("status = 'overdue'")
			assert.Equal(t, "delinquent", loanStatus())

			accounts.err = nil
			retry("id = 1")
			assert.Equal(t, "delinquent", loanStatus(), "one installment is still late")
			retry("status = 'overdue'")
			assert.Equal(t, "active", loanStatus())
		})
	}
}
