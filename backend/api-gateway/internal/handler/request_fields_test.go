package handler_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// namesSomebody finds the fields of a request that name a person, an account, a fund or a
// kind of owner.
var namesSomebody = regexp.MustCompile(`account|owner|client_id|user_id|employee|fund_id|company_id|behalf|holding_id|principal|counterparty|system_type|user_type|email|recipient`)

const (
	ownAccount  = "an account of the caller: enforceAccount, enforceOwnership or ResolveAndCheckAccount"
	forStaff    = "the route needs a permission of employees; the field is the subject, not the one who acts"
	recipient   = "the one who is paid; anybody may be"
	ownHolding  = "stock-service finds the holding by its owner, who comes from the token"
	fundManager = "stock-service: the employee manages the fund; the gateway refuses clients"
	forClient   = "actForClient: employees with the permission otc.trade.on_behalf"
	ignored     = "ignored; the owner comes from the token"
	notOne      = "names nobody"
	publicName  = "a public address: nothing happens to its owner without the password or the code"
)

// bodyFields lists every such field of a request body with the check that protects it.
var bodyFields = map[string]string{
	"createAccountRequest.owner_id":                  forStaff,
	"createAccountRequest.account_kind":              notOne,
	"createAccountRequest.account_type":              notOne,
	"createAccountRequest.account_category":          notOne,
	"createAccountRequest.company_id":                forStaff + "; account-service: the company belongs to the owner",
	"updateAccountNameRequest.client_id":             forStaff + "; account-service compares it with the owner",
	"createBankAccountBody.account_name":             notOne,
	"createBankAccountBody.account_kind":             notOne,
	"createCompanyRequest.owner_id":                  forStaff,
	"createClientRequest.email":                      forStaff,
	"updateClientRequest.email":                      forStaff,
	"createEmployeeRequest.email":                    forStaff,
	"createCardRequest.account_number":               forStaff + "; the owner of the account must be owner_id",
	"createCardRequest.owner_id":                     forStaff + "; the owner of the account must be owner_id",
	"createCardRequest.owner_type":                   forStaff + "; the owner of the account must be owner_id",
	"createAuthorizedPersonRequest.account_id":       forStaff,
	"createAuthorizedPersonRequest.email":            forStaff,
	"createVirtualCardBody.account_number":           ownAccount,
	"createVirtualCardBody.owner_id":                 ignored,
	"createCardRequestBody.account_number":           ownAccount,
	"createLoanRequestBody.account_number":           ownAccount,
	"createLoanRequestBody.client_id":                ignored,
	"createPaymentRequest.from_account_number":       ownAccount,
	"createPaymentRequest.to_account_number":         recipient,
	"createPaymentRequest.recipient_name":            recipient,
	"createTransferRequest.from_account_number":      ownAccount,
	"createTransferRequest.to_account_number":        ownAccount + "; transaction-service: both accounts have one owner",
	"previewTransferRequest.from_account_number":     ownAccount + "; account-service hides the others",
	"previewTransferRequest.to_account_number":       ownAccount + "; account-service hides the others",
	"previewPaymentRequest.from_account_number":      ownAccount + "; account-service hides the others",
	"previewPaymentRequest.to_account_number":        recipient,
	"CreatePayment.from_account_number":              ownAccount,
	"CreatePayment.to_account_number":                recipient,
	"CreatePayment.recipient_name":                   recipient,
	"createPaymentRecipientRequest.client_id":        "no route",
	"createPaymentRecipientRequest.recipient_name":   recipient,
	"createPaymentRecipientRequest.account_number":   recipient,
	"createMyPaymentRecipientRequest.recipient_name": recipient,
	"createMyPaymentRecipientRequest.account_number": recipient,
	"updatePaymentRecipientRequest.recipient_name":   recipient,
	"updatePaymentRecipientRequest.account_number":   recipient,
	"investRequest.source_account_id":                ownAccount + " in stock-service",
	"investRequest.on_behalf_of_type":                "fundOwner: only employees act for the bank",
	"redeemRequest.target_account_id":                ownAccount + " in stock-service",
	"redeemRequest.on_behalf_of_type":                "fundOwner: only employees act for the bank",
	"createRecurringFundRequest.fund_id":             "everybody may invest in every fund",
	"createRecurringFundRequest.source_account_id":   ownAccount,
	"createRecurringOrderRequest.account_id":         ownAccount,
	"CreateOrder.account_id":                         ownAccount,
	"CreateOrder.base_account_id":                    ownAccount,
	"CreateOrder.holding_id":                         ownHolding,
	"CreateOrder.on_behalf_of_fund_id":               fundManager,
	"CreateOrderOnBehalf.client_id":                  forStaff,
	"CreateOrderOnBehalf.account_id":                 forStaff + "; the account must be the client's",
	"CreateOrderOnBehalf.base_account_id":            forStaff + "; the account must be the client's",
	"CreateOrderOnBehalf.holding_id":                 ownHolding,
	"CreateOrderOnBehalf.on_behalf_of_fund_id":       fundManager,
	"createOptionOrderRequest.account_id":            ownAccount,
	"createOptionOrderRequest.holding_id":            ownHolding,
	"exerciseOptionRequest.holding_id":               ownHolding,
	"openNegotiationRequest.bidder_account_id":       ownAccount,
	"acceptNegotiationRequest.acceptor_account_id":   ownAccount + ", or of the fund",
	"acceptNegotiationRequest.on_behalf_of_fund_id":  fundManager,
	"createOTCOfferRequest.account_id":               ownAccount,
	"createOTCOfferRequest.counterparty_user_id":     "the other side of the offer",
	"createOTCOfferRequest.counterparty_system_type": "the other side of the offer",
	"createOTCOfferRequest.on_behalf_of_client_id":   forClient,
	"exerciseRequest.on_behalf_of_client_id":         forClient,
	"exerciseRequest.on_behalf_of_fund_id":           fundManager,
	"exerciseRequest.buyer_account_number":           ownAccount,
	"loginRequest.email":                             publicName,
	"passwordResetRequest.email":                     publicName,
	"resendActivationRequest.email":                  publicName,
	"requestActivationReq.email":                     publicName,
	"activateDeviceReq.email":                        publicName,
	"transferDeviceReq.email":                        "auth-service: only the own address",
	"createPriceAlertRequest.email_too":              notOne,
	"updatePriceAlertRequest.email_too":              notOne,
	"cronAuditEntryJSON.employee_id":                 "an answer, not a request",
	"cronInfoJSON.paused_by_employee":                "an answer, not a request",
}

// Every field of a request body that names somebody or something of somebody has to stand in
// bodyFields with the check that protects it, or this test fails.
func TestEveryBodyFieldThatNamesSomebodyIsProtected(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	left := map[string]bool{}
	for key := range bodyFields {
		left[key] = true
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		require.NoError(t, err)
		for _, decl := range parsed.Decls {
			ast.Inspect(decl, func(n ast.Node) bool {
				st, ok := n.(*ast.StructType)
				if !ok {
					return true
				}
				for _, field := range st.Fields.List {
					if field.Tag == nil {
						continue
					}
					tag, _ := strconv.Unquote(field.Tag.Value)
					name, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
					if !namesSomebody.MatchString(name) {
						continue
					}
					key := nameOf(decl) + "." + name
					assert.NotEmpty(t, bodyFields[key], "%s: %s names somebody, but nothing says what protects it", file, key)
					delete(left, key)
				}
				return true
			})
		}
	}
	assert.Empty(t, left, "these fields do not exist any more")
}

func nameOf(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return d.Name.Name
	case *ast.GenDecl:
		if ts, ok := d.Specs[0].(*ast.TypeSpec); ok {
			return ts.Name.Name
		}
	}
	return ""
}
