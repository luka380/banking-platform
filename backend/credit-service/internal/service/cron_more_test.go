package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/exbanka/credit-service/internal/repository"
)

// An installment that somebody else has marked as paid is not charged.
func TestProcessInstallment_AlreadyPaid_NoCompensation(t *testing.T) {
	db := newCronTestDB(t)
	installRepo := repository.NewInstallmentRepository(db)
	loanRepo := repository.NewLoanRepository(db)

	loan := &model.Loan{
		LoanNumber:    "LN-AP",
		ClientID:      1,
		AccountNumber: "ACC-AP",
		Status:        "active",
		CurrencyCode:  "RSD",
		InterestType:  "fixed",
		Amount:        decimal.NewFromInt(10000),
		RemainingDebt: decimal.NewFromInt(10000),
	}
	require.NoError(t, db.Create(loan).Error)
	inst := &model.Installment{
		LoanID:       loan.ID,
		Amount:       decimal.NewFromInt(1000),
		CurrencyCode: "RSD",
		Status:       "paid", // already paid → MarkPaid will return ErrInstallmentAlreadyPaid
		ExpectedDate: time.Now().Add(-time.Hour),
	}
	require.NoError(t, db.Create(inst).Error)

	accountClient := &mockCronAccountClient{}
	installSvc := NewInstallmentService(installRepo)
	loanSvc := NewLoanService(loanRepo)
	cron := NewCronService(installSvc, loanSvc, accountClient, bankAccountList{}, nil, nil, nil, db, nilRegistry())

	cron.processInstallment(context.Background(), inst)

	assert.Empty(t, accountClient.calls)
}

// When the bank's account cannot be found, the borrower is not charged and the installment
// stays due.
func TestProcessInstallment_BankAccountUnknown(t *testing.T) {
	db := newCronTestDB(t)
	installRepo := repository.NewInstallmentRepository(db)
	loanRepo := repository.NewLoanRepository(db)

	loan := &model.Loan{
		LoanNumber:    "LN-NB",
		ClientID:      1,
		AccountNumber: "ACC-NB",
		Status:        "active",
		CurrencyCode:  "RSD",
		InterestType:  "fixed",
		Amount:        decimal.NewFromInt(10000),
		RemainingDebt: decimal.NewFromInt(10000),
	}
	require.NoError(t, db.Create(loan).Error)
	inst := &model.Installment{
		LoanID:       loan.ID,
		Amount:       decimal.NewFromInt(1000),
		CurrencyCode: "RSD",
		Status:       "unpaid",
		ExpectedDate: time.Now().Add(-time.Hour),
	}
	require.NoError(t, db.Create(inst).Error)

	accountClient := &mockCronAccountClient{}
	installSvc := NewInstallmentService(installRepo)
	loanSvc := NewLoanService(loanRepo)
	cron := NewCronService(installSvc, loanSvc, accountClient, noBankAccounts{}, nil, nil, nil, db, nilRegistry())

	cron.processInstallment(context.Background(), inst)

	assert.Empty(t, accountClient.calls)

	var got model.Installment
	require.NoError(t, db.First(&got, inst.ID).Error)
	assert.Equal(t, "unpaid", got.Status)
}

type noBankAccounts struct {
	accountpb.BankAccountServiceClient
}

func (noBankAccounts) ListBankAccounts(context.Context, *accountpb.ListBankAccountsRequest, ...grpc.CallOption) (*accountpb.ListBankAccountsResponse, error) {
	return nil, errors.New("account-service is not reachable")
}
