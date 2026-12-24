package accounts

import (
	"google.golang.org/grpc/codes"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/identity"
	"github.com/exbanka/contract/shared/svcerr"
)

// FundCategory marks the cash account of an investment fund. The account is owned by the
// bank, but the money on it belongs to the investors.
const FundCategory = "investment_fund"

// Bank stands for the bank itself where the number of a client is asked for.
const Bank uint64 = 0

var (
	// ErrForeign is the answer to an operation with the account of somebody else.
	ErrForeign = svcerr.New(codes.PermissionDenied, "the account does not belong to the one who pays or is paid")
	// ErrFundMoney is the answer to the bank's use of a fund's account for itself.
	ErrFundMoney = svcerr.New(codes.PermissionDenied, "this account holds the money of an investment fund; the bank cannot use it for itself")
)

// CheckOwner refuses the account of anybody else than the client, or than the bank when
// clientID is Bank. It is the one rule for every account that a request names.
func CheckOwner(account *accountpb.AccountResponse, clientID uint64) error {
	if clientID != Bank && clientID != uint64(identity.BankOwnerID) {
		if account.GetOwnerId() != clientID {
			return ErrForeign
		}
		return nil
	}
	if account.GetOwnerId() != uint64(identity.BankOwnerID) {
		return ErrForeign
	}
	if account.GetAccountCategory() == FundCategory {
		return ErrFundMoney
	}
	return nil
}
