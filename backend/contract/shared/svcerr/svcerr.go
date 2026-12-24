package svcerr

import (
	"regexp"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SentinelError carries a gRPC code and a message. It implements both error
// and the GRPCStatus interface that grpc-go honors via status.FromError, so
// returning a wrapped sentinel from a handler results in the correct wire
// status without an explicit mapping table.
type SentinelError struct {
	code codes.Code
	msg  string
}

// New constructs a SentinelError. Use as a package-level var:
//
//	var ErrAccountLocked = svcerr.New(codes.PermissionDenied, "account locked")
func New(code codes.Code, msg string) *SentinelError {
	return &SentinelError{code: code, msg: msg}
}

func (e *SentinelError) Error() string { return e.msg }

func (e *SentinelError) GRPCStatus() *status.Status {
	return status.New(e.code, e.msg)
}

var (
	grpcPrefix = regexp.MustCompile(`rpc error: code = \w+ desc = `)
	// funcPrefix is the function a text starts with, for example "CreateCard: " or
	// "SetActuaryLimit(employee=2, amount=-5): ".
	funcPrefix = regexp.MustCompile(`^(?:[A-Z][a-z]+(?:[A-Z][A-Za-z]*)+(?:\([^)]*\))?(?: [a-z ]+)?|[A-Z][a-z]+\([^)]*\)|Login[^:]*): `)
	values     = regexp.MustCompile(` ?\([^()]*\w=[^()]*\)`)
	forTheLog  = regexp.MustCompile(`\blookup\b|\w=\S|\bsaga\b|^[a-z]+[A-Z]\w*$|^(?:get|list|load|save|parse|refresh|update|mint|convert|build|persist|recover|retry|render|mark)\b`)
)

// Plain returns an error text for a person to read: without what gRPC, the database
// and the services add to it for the log.
func Plain(text string) string {
	text = grpcPrefix.ReplaceAllString(text, "")
	text = values.ReplaceAllString(funcPrefix.ReplaceAllString(text, ""), "")
	parts := strings.Split(text, ": ")
	var plain []string
	for i, part := range parts {
		last := i == len(parts)-1
		if !last && (part == "record not found" || forTheLog.MatchString(part)) {
			continue
		}
		if n := len(plain); n == 0 || plain[n-1] != part {
			plain = append(plain, part)
		}
	}
	return strings.Join(plain, ": ")
}
