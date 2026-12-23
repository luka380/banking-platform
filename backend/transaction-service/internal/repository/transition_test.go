package repository_test

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/transaction-service/internal/model"
	"github.com/exbanka/transaction-service/internal/repository"
)

func TestTransition_OnlyOneOfManyCallersWins(t *testing.T) {
	db := newCommonDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1) // every connection to :memory: is its own database
	payments, transfers := repository.NewPaymentRepository(db), repository.NewTransferRepository(db)

	amount := decimal.NewFromInt(10)
	p := &model.Payment{IdempotencyKey: "p", InitialAmount: amount, FinalAmount: amount, Status: "pending_verification", Timestamp: time.Now()}
	require.NoError(t, payments.Create(p))
	tr := &model.Transfer{IdempotencyKey: "t", InitialAmount: amount, FinalAmount: amount, Status: "pending_verification", Timestamp: time.Now()}
	require.NoError(t, transfers.Create(tr))

	for name, transition := range map[string]func(to string) (bool, error){
		"payment":  func(to string) (bool, error) { return payments.Transition(p.ID, "pending_verification", to, "") },
		"transfer": func(to string) (bool, error) { return transfers.Transition(tr.ID, "pending_verification", to, "") },
	} {
		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				to := "processing"
				if i%2 == 0 {
					to = "cancelled"
				}
				ok, err := transition(to)
				assert.NoError(t, err)
				if ok {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		assert.Equal(t, int32(1), wins.Load(), name)
	}
}

func TestTransition_RecordsReasonAndTimes(t *testing.T) {
	db := newCommonDB(t)
	r := repository.NewPaymentRepository(db)
	amount := decimal.NewFromInt(10)
	p := &model.Payment{IdempotencyKey: "p", InitialAmount: amount, FinalAmount: amount, Status: "pending_verification", Timestamp: time.Now(), Version: 1}
	require.NoError(t, r.Create(p))

	ok, err := r.Transition(p.ID, "pending_verification", "processing", "")
	require.NoError(t, err)
	require.True(t, ok)
	got, err := r.GetByID(p.ID)
	require.NoError(t, err)
	assert.NotNil(t, got.StartedAt)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, int64(2), got.Version, "a concurrent Save must notice the change")

	ok, err = r.Transition(p.ID, "processing", "failed", strings.Repeat("š", 600))
	require.NoError(t, err)
	require.True(t, ok)
	got, err = r.GetByID(p.ID)
	require.NoError(t, err)
	assert.Equal(t, 512, len([]rune(got.FailureReason)))

	ok, err = r.Transition(999, "processing", "failed", "")
	require.NoError(t, err)
	assert.False(t, ok)
}
