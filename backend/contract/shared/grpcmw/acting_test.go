package grpcmw

import (
	"context"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	_ "github.com/exbanka/contract/accountpb"
	_ "github.com/exbanka/contract/adminpb"
	_ "github.com/exbanka/contract/authpb"
	_ "github.com/exbanka/contract/cardpb"
	_ "github.com/exbanka/contract/clientpb"
	_ "github.com/exbanka/contract/creditpb"
	_ "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/identity"
	_ "github.com/exbanka/contract/notificationpb"
	"github.com/exbanka/contract/stockpb"
	_ "github.com/exbanka/contract/transactionpb"
	_ "github.com/exbanka/contract/userpb"
	_ "github.com/exbanka/contract/verificationpb"
)

// namesSomebody finds the fields that name a person, an account, a fund or a kind of owner.
var namesSomebody = regexp.MustCompile(`account_?(id|number|numbers)?$|account_number|owner|client_id|user_id|employee|fund_id|company_id|behalf|holding_id|principal|counterparty|system_type|user_type|actor|seller|buyer|bidder|rater`)

// guarded lists every such field that UnaryActingInterceptor does not check, with the check
// that protects it. "Employees" means that the route needs a permission that only employees
// have, and that the number is the subject of the call, not the one who acts.
var guarded = map[string]string{
	// The account and what hangs on it.
	"CreateAccountRequest.owner_id":                "Employees",
	"CreateAccountRequest.company_id":              "Employees; account-service: the company belongs to the owner",
	"CreateAccountRequest.employee_id":             "the api-gateway takes it from the token",
	"CreateCompanyRequest.owner_id":                "Employees",
	"UpdateCompanyRequest.owner_id":                "no route",
	"GetAccountByNumberRequest.account_number":     "account-service: ownsAccount",
	"GetLedgerEntriesRequest.account_number":       "account-service: ownsAccount",
	"ListAllAccountsRequest.account_number_filter": "Employees",
	"UpdateBalanceRequest.account_number":          "only between services",
	"ReserveFundsRequest.account_id":               "only between services",
	"ReserveIncomingRequest.account_number":        "only between services",
	"ReserveOutgoingRequest.account_number":        "only between services",
	"CreateCardRequest.owner_type":                 "Employees; the api-gateway compares the owner with the account",
	"CreateCardRequest.owner_id":                   "Employees; the api-gateway compares the owner with the account",
	"CreateCardRequest.account_number":             "Employees; the api-gateway compares the owner with the account",
	"CreateCardRequest.account_id":                 "the api-gateway takes it from the account",
	"CreateCardRequest.business_account":           "the api-gateway takes it from the account",
	"CreateCardRequestRequest.business_account":    "the api-gateway takes it from the account",
	"CreateAuthorizedPersonRequest.account_id":     "Employees",
	"ListCardsByAccountRequest.account_number":     "Employees",
	"CreateVirtualCardRequest.owner_id":            "the api-gateway takes it from the token",
	"CreateVirtualCardRequest.account_number":      "api-gateway: enforceOwnership",
	"CreateCardRequestRequest.account_number":      "api-gateway: enforceOwnership",
	"ApproveCardRequestRequest.employee_id":        "the api-gateway takes it from the token",
	"RejectCardRequestRequest.employee_id":         "the api-gateway takes it from the token",
	"CreateLoanRequestReq.account_number":          "api-gateway: enforceOwnership; credit-service again",
	"ApproveLoanRequestReq.employee_id":            "the api-gateway takes it from the token",
	"ListAllLoansReq.account_number_filter":        "Employees",
	"ListLoanRequestsReq.account_number_filter":    "Employees, and with the client from the token under /me",
	"ListLoanRequestsReq.client_id_filter":         "Employees; under /me the api-gateway takes it from the token",
	"CreatePaymentRequest.from_account_number":     "api-gateway: enforceAccount",
	"CreatePaymentRequest.to_account_number":       "the recipient",
	"CreateTransferRequest.from_account_number":    "api-gateway: enforceAccount; transaction-service: both accounts have one owner",
	"CreateTransferRequest.to_account_number":      "api-gateway: enforceAccount; transaction-service: both accounts have one owner",
	"CreatePaymentRecipientRequest.account_number": "the recipient",
	"UpdatePaymentRecipientRequest.account_number": "the recipient",
	"ListPaymentsByAccountRequest.account_number":  "Employees",
	"ListPaymentsByClientRequest.account_numbers":  "the api-gateway fills in the accounts of the client",
	"ListTransfersByClientRequest.account_numbers": "the api-gateway fills in the accounts of the client",
	"SiTxInitiateRequest.from_account_number":      "api-gateway: enforceOwnership",
	"SiTxInitiateRequest.to_account_number":        "the recipient in the other bank",
	// Orders, options and funds.
	"CreateOrderRequest.account_id":                "stock-service: accounts.CheckOwner",
	"CreateOrderRequest.base_account_id":           "stock-service: accounts.CheckOwner",
	"CreateOrderRequest.holding_id":                "not used to find the shares; they are looked up by owner",
	"CreateOrderRequest.on_behalf_of_fund_id":      "stock-service: the employee manages the fund",
	"CreateRecurringOrderRequest.account_id":       "api-gateway: ResolveAndCheckAccount; stock-service again with each order",
	"CreateRecurringFundRequest.fund_id":           "every client may invest in every fund",
	"CreateRecurringFundRequest.source_account_id": "api-gateway: enforceAccount; stock-service again with each investment",
	"InvestInFundRequest.fund_id":                  "everybody may invest in every fund",
	"InvestInFundRequest.source_account_id":        "stock-service: accounts.CheckOwner",
	"RedeemFromFundRequest.fund_id":                "stock-service: only the position of the caller",
	"RedeemFromFundRequest.target_account_id":      "stock-service: accounts.CheckOwner",
	"OnBehalfOf.fund_id":                           "not used",
	"GetFundRequest.fund_id":                       "every fund is public",
	"ListFundDividendsRequest.fund_id":             "every fund is public",
	"UpdateFundRequest.fund_id":                    "stock-service: the employee manages the fund",
	"ExerciseOptionRequest.holding_id":             "stock-service: the holding of the caller",
	"ExerciseOptionByOptionIDRequest.holding_id":   "stock-service: the holding of the caller",
	"ListHoldingTransactionsRequest.holding_id":    "stock-service: the holding of the caller",
	// Trading options directly.
	"PartyRef.user_id":                                    "the other side of an offer",
	"PartyRef.system_type":                                "the other side of an offer",
	"CreateOTCOfferRequest.account_id":                    "stock-service: accounts.CheckOwner",
	"OpenNegotiationRequest.bidder_account_id":            "stock-service: accounts.CheckOwner",
	"OTCAcceptNegotiationRequest.acceptor_account_id":     "stock-service: accounts.CheckOwner",
	"ExerciseContractRequest.buyer_account_number":        "stock-service: accounts.CheckOwner",
	"InitiateOptionExerciseRequest.buyer_account_number":  "only inside stock-service, after the check",
	"ListNegotiationHistoryRequest.counterparty_id":       "a filter inside the history of the caller",
	"ListUnifiedOptionOffersRequest.owner_only_seller_id": "a filter; the api-gateway takes it from the token",
	"GetTraderProfileRequest.owner_type":                  "the rating of a trader is for everybody",
	"GetTraderProfileRequest.owner_id":                    "the rating of a trader is for everybody",
	"PeerOtcOffer.buyer_account_number":                   "another bank; it is only passed back to that bank",
	"SiTxPosting.account_id":                              "another bank; interbank-service checks each posting",
	// Employees and users.
	"GetActuaryInfoRequest.employee_id":           "Employees",
	"EmployeeLimitRequest.employee_id":            "Employees",
	"SetEmployeeLimitsRequest.employee_id":        "Employees; user-service: checkHierarchy",
	"ApplyLimitTemplateRequest.employee_id":       "Employees; user-service: checkHierarchy",
	"SetEmployeeRolesRequest.employee_id":         "Employees",
	"SetEmployeePermissionsRequest.employee_id":   "Employees",
	"ListEmployeeFullNamesRequest.employee_ids":   "names shown next to operations",
	"GetAccountStatusRequest.principal_type":      "Employees",
	"GetAccountStatusRequest.principal_id":        "Employees",
	"GetAccountStatusBatchRequest.principal_type": "Employees",
	"GetAccountStatusBatchRequest.principal_ids":  "Employees",
	"SetAccountStatusRequest.principal_type":      "Employees",
	"SetAccountStatusRequest.principal_id":        "Employees",
	"ListTaxRecordsRequest.user_type":             "Employees",
	"ListAllChangelogsRequest.actor_id":           "Employees",
	"ListAdminAuditLogsRequest.actor_id":          "Employees",
	"ListBusinessAuditLogsRequest.actor_id":       "Employees",
}

func eachRequest(visit func(md protoreflect.MessageDescriptor)) {
	seen := map[protoreflect.FullName]bool{}
	var walk func(md protoreflect.MessageDescriptor)
	walk = func(md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] || md.FullName().Parent() == "google.protobuf" {
			return
		}
		seen[md.FullName()] = true
		visit(md)
		for i := 0; i < md.Fields().Len(); i++ {
			if inner := md.Fields().Get(i).Message(); inner != nil {
				walk(inner)
			}
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		for i := 0; i < file.Services().Len(); i++ {
			for j := 0; j < file.Services().Get(i).Methods().Len(); j++ {
				walk(file.Services().Get(i).Methods().Get(j).Input())
			}
		}
		return true
	})
}

func checkedByInterceptor(md protoreflect.MessageDescriptor, field protoreflect.Name) bool {
	if aboutOthers[md.Name()] != "" {
		return false
	}
	if clientFields[field] || employeeFields[field] || field == "on_behalf_of_fund_id" || field == "user_id" {
		return true
	}
	for kind, id := range ownerFields {
		if (field == kind || field == id) && md.Fields().ByName(kind) != nil && md.Fields().ByName(id) != nil {
			return true
		}
	}
	return false
}

// Every field of a request that names somebody or something of somebody is either checked
// by the interceptor or listed in guarded. Who adds such a field has to say here what
// protects it.
func TestEveryFieldThatNamesSomebodyIsProtected(t *testing.T) {
	unused := map[string]bool{}
	for key := range guarded {
		unused[key] = true
	}
	eachRequest(func(md protoreflect.MessageDescriptor) {
		for i := 0; i < md.Fields().Len(); i++ {
			name := md.Fields().Get(i).Name()
			if !namesSomebody.MatchString(string(name)) || md.Fields().Get(i).Message() != nil {
				continue
			}
			key := string(md.Name()) + "." + string(name)
			if checkedByInterceptor(md, name) {
				if key != "CreateOrderRequest.on_behalf_of_fund_id" {
					assert.Empty(t, guarded[key], "%s is checked by the interceptor", key)
				}
			} else {
				assert.NotEmpty(t, guarded[key], "%s names somebody, but nothing says what protects it", key)
			}
			delete(unused, key)
		}
	})
	assert.Empty(t, unused, "these fields do not exist any more")
}

// Whatever request names another owner is refused, for a client and, under /me, for an
// employee.
func TestActing_EveryOwnerFieldRefusesAnother(t *testing.T) {
	client := identity.Caller{PrincipalType: "client", PrincipalID: 7}
	employee := identity.Caller{PrincipalType: "employee", PrincipalID: 7, OwnOnly: true}
	set := func(md protoreflect.MessageDescriptor, values map[protoreflect.Name]any) protoreflect.Message {
		msg := dynamicpb.NewMessage(md)
		for name, value := range values {
			field := md.Fields().ByName(name)
			if n, ok := value.(uint64); ok && field.Kind() == protoreflect.Int64Kind {
				value = int64(n)
			}
			msg.Set(field, protoreflect.ValueOf(value))
		}
		return msg
	}
	checked := 0
	eachRequest(func(md protoreflect.MessageDescriptor) {
		if aboutOthers[md.Name()] != "" {
			return
		}
		for kind, id := range ownerFields {
			if md.Fields().ByName(kind) == nil || md.Fields().ByName(id) == nil {
				continue
			}
			checked++
			assert.NoError(t, checkActing(client, set(md, map[protoreflect.Name]any{kind: "client", id: uint64(7)})), "%s own", md.Name())
			assert.Error(t, checkActing(client, set(md, map[protoreflect.Name]any{kind: "client", id: uint64(8)})), "%s other client", md.Name())
			assert.Error(t, checkActing(client, set(md, map[protoreflect.Name]any{kind: "bank"})), "%s bank", md.Name())
			assert.NoError(t, checkActing(employee, set(md, map[protoreflect.Name]any{kind: "bank"})), "%s bank for employee", md.Name())
			assert.Error(t, checkActing(employee, set(md, map[protoreflect.Name]any{kind: "client", id: uint64(7)})), "%s client with the number of the employee", md.Name())
		}
		for name := range employeeFields {
			if md.Fields().ByName(name) != nil {
				assert.Error(t, checkActing(client, set(md, map[protoreflect.Name]any{name: uint64(7)})), "%s.%s", md.Name(), name)
				assert.Error(t, checkActing(employee, set(md, map[protoreflect.Name]any{name: uint64(8)})), "%s.%s", md.Name(), name)
				assert.NoError(t, checkActing(employee, set(md, map[protoreflect.Name]any{name: uint64(7)})), "%s.%s", md.Name(), name)
			}
		}
		for name := range clientFields {
			if md.Fields().ByName(name) != nil {
				assert.Error(t, checkActing(client, set(md, map[protoreflect.Name]any{name: uint64(8)})), "%s.%s", md.Name(), name)
			}
		}
	})
	assert.Greater(t, checked, 40)
}

func TestUnaryActingInterceptor(t *testing.T) {
	call := func(caller identity.Caller, req proto.Message) error {
		md, _ := metadata.FromOutgoingContext(identity.Inject(context.Background(), caller))
		_, err := UnaryActingInterceptor()(metadata.NewIncomingContext(context.Background(), md), req, nil,
			func(context.Context, any) (any, error) { return nil, nil })
		return err
	}
	asBank := &stockpb.InvestInFundRequest{ActorUserId: 7, ActorSystemType: "client", OnBehalfOf: &stockpb.OnBehalfOf{Type: "bank"}}
	require.ErrorIs(t, call(identity.Caller{PrincipalType: "client", PrincipalID: 7}, asBank), ErrActsForOther)
	require.NoError(t, call(identity.Caller{}, asBank), "a call between services")
	forFund := &stockpb.CreateOrderRequest{UserId: 7, SystemType: "client", OnBehalfOfFundId: 1}
	require.ErrorIs(t, call(identity.Caller{PrincipalType: "client", PrincipalID: 7}, forFund), ErrActsForOther)
	// An employee may order for a client, but only under the own number.
	forClient := &stockpb.CreateOrderRequest{UserId: 3, SystemType: "employee", OnBehalfOfClientId: 3, ActingEmployeeId: 7}
	require.NoError(t, call(identity.Caller{PrincipalType: "employee", PrincipalID: 7}, forClient))
	require.ErrorIs(t, call(identity.Caller{PrincipalType: "employee", PrincipalID: 8}, forClient), ErrActsForOther)
}
