// Package accounts has the rules about accounts that several services need.
package accounts

import (
	"google.golang.org/grpc/codes"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/shared/svcerr"
)

// Active is the status of an account that can be used. account-service also reports
// "inactive" (deactivated) and "expired".
const Active = "active"

// ErrUnusable is the answer to every operation on an account that is deactivated or has
// expired.
var ErrUnusable = svcerr.New(codes.FailedPrecondition, "the account is deactivated or has expired")

// CheckUsable refuses an operation before it starts, so that the user learns the reason at
// once. account-service checks again when the money moves.
func CheckUsable(account *accountpb.AccountResponse) error {
	if s := account.GetStatus(); s != "" && s != Active {
		return ErrUnusable
	}
	return nil
}
