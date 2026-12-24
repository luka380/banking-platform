package accounts

import (
	"testing"

	"github.com/stretchr/testify/assert"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/identity"
)

func TestCheckOwner(t *testing.T) {
	bank := uint64(identity.BankOwnerID)
	client := &accountpb.AccountResponse{OwnerId: 7}
	own := &accountpb.AccountResponse{OwnerId: bank, AccountCategory: "business"}
	fund := &accountpb.AccountResponse{OwnerId: bank, AccountCategory: FundCategory}

	assert.NoError(t, CheckOwner(client, 7))
	assert.ErrorIs(t, CheckOwner(client, 8), ErrForeign)
	assert.ErrorIs(t, CheckOwner(own, 7), ErrForeign)
	assert.ErrorIs(t, CheckOwner(fund, 7), ErrForeign)

	for _, asBank := range []uint64{Bank, bank} {
		assert.NoError(t, CheckOwner(own, asBank))
		assert.ErrorIs(t, CheckOwner(client, asBank), ErrForeign)
		assert.ErrorIs(t, CheckOwner(fund, asBank), ErrFundMoney)
		assert.ErrorIs(t, CheckOwner(&accountpb.AccountResponse{}, asBank), ErrForeign, "an account without an owner")
	}
}
