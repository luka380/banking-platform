package repository

import (
	"testing"

	"github.com/exbanka/contract/testutil"
	"github.com/exbanka/user-service/internal/model"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func limitForTest(t *testing.T, limit, used int64, needApproval bool) (*ActuaryRepository, *model.ActuaryLimit) {
	db := testutil.SetupTestDB(t, &model.ActuaryLimit{}, &model.ActuaryUsage{})
	repo := NewActuaryRepository(db)
	row := &model.ActuaryLimit{EmployeeID: 5, Limit: decimal.NewFromInt(limit), UsedLimit: decimal.NewFromInt(used), NeedApproval: needApproval}
	require.NoError(t, repo.Create(row))
	return repo, row
}

// Celina 3: an order of an agent needs approval when the agent has the flag, or has used up
// the daily limit, or the order would go over it.
func TestCountOrder_ApprovalRule(t *testing.T) {
	for name, tc := range map[string]struct {
		needApproval        bool
		limit, used, amount int64
		counted             bool
	}{
		"flag set, under limit":     {true, 100, 0, 10, false},
		"no flag, over limit":       {false, 100, 95, 10, false},
		"no flag, under limit":      {false, 100, 0, 10, true},
		"flag set, over limit":      {true, 100, 95, 10, false},
		"no limit, no flag":         {false, 0, 0, 999999, true},
		"no limit, flag set":        {true, 0, 0, 10, false},
		"exactly the limit":         {false, 100, 90, 10, true},
		"one over the limit":        {false, 100, 90, 11, false},
		"limit used up before that": {false, 100, 100, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			repo, row := limitForTest(t, tc.limit, tc.used, tc.needApproval)
			got, counted, err := repo.CountOrder(row.ID, 1, decimal.NewFromInt(tc.amount), true)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, counted)
			want := tc.used
			if tc.counted {
				want += tc.amount
			}
			assert.Equal(t, want, got.UsedLimit.IntPart())
		})
	}
}

func TestCountOrder_AnOrderCountsOnce(t *testing.T) {
	repo, row := limitForTest(t, 100, 0, false)
	count := func(order uint64, amount int64, within bool) int64 {
		t.Helper()
		_, _, err := repo.CountOrder(row.ID, order, decimal.NewFromInt(amount), within)
		require.NoError(t, err)
		got, err := repo.GetByID(row.ID)
		require.NoError(t, err)
		return got.UsedLimit.IntPart()
	}
	assert.EqualValues(t, 60, count(1, 60, true))
	assert.EqualValues(t, 60, count(1, 60, true), "the same question again")
	assert.EqualValues(t, 60, count(2, 60, true), "does not fit")
	assert.EqualValues(t, 120, count(2, 60, false), "approved by a supervisor")
	assert.EqualValues(t, 120, count(2, 60, false))
	assert.EqualValues(t, 80, count(1, 20, false), "cancelled, a third was filled")
	assert.EqualValues(t, 80, count(1, 20, false))

	require.NoError(t, repo.ResetAllUsedLimits())
	assert.EqualValues(t, 0, count(1, 0, false), "an order of yesterday changes nothing today")
	assert.EqualValues(t, 30, count(3, 30, true))
	assert.EqualValues(t, 30, count(2, 0, false))

	_, err := repo.Change(row.ID, func(l *model.ActuaryLimit) { l.UsedLimit = decimal.Zero })
	require.NoError(t, err)
	assert.EqualValues(t, 0, count(3, 60, false), "the supervisor has reset the limit")
}

func TestActuaryCreate_ReturnsTheRowOfAnotherRequest(t *testing.T) {
	repo, row := limitForTest(t, 100, 40, true)
	second := &model.ActuaryLimit{EmployeeID: 5}
	require.NoError(t, repo.Create(second))
	assert.Equal(t, row.ID, second.ID)
	assert.True(t, second.NeedApproval)
}
