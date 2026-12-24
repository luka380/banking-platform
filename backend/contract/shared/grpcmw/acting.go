package grpcmw

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/exbanka/contract/identity"
	"github.com/exbanka/contract/shared/svcerr"
)

// ErrActsForOther is the answer to a call that names somebody else as the one who acts.
var ErrActsForOther = svcerr.New(codes.PermissionDenied, "you can act only for yourself")

// ownerFields are the pairs of fields that say for whom a call acts: the kind of owner and
// the number of the owner.
var ownerFields = map[protoreflect.Name]protoreflect.Name{
	"owner_type":            "owner_id",
	"actor_system_type":     "actor_user_id",
	"acting_owner_type":     "acting_owner_id",
	"caller_owner_type":     "caller_owner_id",
	"bidder_owner_type":     "bidder_owner_id",
	"rater_owner_type":      "rater_owner_id",
	"acting_principal_type": "acting_principal_id",
	"system_type":           "user_id",
	"user_type":             "user_id",
}

// clientFields name the client a call acts for.
var clientFields = map[protoreflect.Name]bool{"client_id": true, "on_behalf_of_client_id": true}

// employeeFields name the employee who acts.
var employeeFields = map[protoreflect.Name]bool{
	"acting_employee_id": true, "actor_employee_id": true, "declared_by_employee_id": true, "set_by_employee": true,
}

// aboutOthers are the requests whose fields name the subject of a call and not the one who
// acts. The reason stands next to each.
var aboutOthers = map[protoreflect.Name]string{
	"GetTraderProfileRequest": "the rating of a trader is for everybody",
	"CreateCardRequest":       "for employees; the api-gateway compares the owner with the owner of the account",
	"ListTaxRecordsRequest":   "a filter, for employees",
	"PartyRef":                "the other side of an offer",
}

// UnaryActingInterceptor refuses a call of a client or an employee that names somebody else
// as the one who acts. The api-gateway fills these fields from the token; this check stands
// behind it, for a field that is taken over from the body by mistake. Calls between
// services carry no caller and pass.
func UnaryActingInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if msg, ok := req.(proto.Message); ok {
			if err := checkActing(identity.FromIncoming(ctx), msg.ProtoReflect()); err != nil {
				return nil, err
			}
		}
		return handler(ctx, req)
	}
}

func checkActing(caller identity.Caller, msg protoreflect.Message) error {
	if caller.IsService() || aboutOthers[msg.Descriptor().Name()] != "" {
		return nil
	}
	fields := msg.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		switch {
		case field.Message() != nil && !field.IsList() && !field.IsMap():
			if msg.Has(field) {
				if err := checkActing(caller, msg.Get(field).Message()); err != nil {
					return err
				}
			}
		case employeeFields[field.Name()]:
			if id := number(msg, field); id != 0 && !caller.Is(identity.PrincipalEmployee, id) {
				return ErrActsForOther
			}
		case clientFields[field.Name()]:
			if !mayActForClient(caller, number(msg, field)) {
				return ErrActsForOther
			}
		case msg.Descriptor().Name() == "OnBehalfOf" && field.Name() == "type":
			if msg.Get(field).String() == "bank" && !caller.IsEmployee() {
				return ErrActsForOther
			}
		case field.Name() == "on_behalf_of_fund_id":
			if number(msg, field) != 0 && !caller.IsEmployee() {
				return ErrActsForOther
			}
		case field.Name() == "user_id" && fields.ByName("system_type") == nil && fields.ByName("user_type") == nil:
			if id := number(msg, field); id != 0 && id != caller.PrincipalID {
				return ErrActsForOther
			}
		case ownerFields[field.Name()] != "":
			id := number(msg, fields.ByName(ownerFields[field.Name()]))
			if !mayActAs(caller, msg.Get(field).String(), id) {
				return ErrActsForOther
			}
		}
	}
	return nil
}

func mayActForClient(caller identity.Caller, clientID int64) bool {
	return clientID == 0 || clientID == identity.BankOwnerID && caller.IsEmployee() || caller.OwnsResource(clientID)
}

func mayActAs(caller identity.Caller, kind string, id int64) bool {
	switch kind {
	case "":
		return id == 0 || id == caller.PrincipalID || caller.IsEmployee()
	case identity.PrincipalClient:
		return mayActForClient(caller, id)
	default: // "bank" or "employee"
		return caller.IsEmployee()
	}
}

// number returns the value of a field with a number, 0 when there is none.
func number(msg protoreflect.Message, field protoreflect.FieldDescriptor) int64 {
	if field == nil || field.IsList() {
		return 0
	}
	switch v := msg.Get(field).Interface().(type) {
	case uint64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
