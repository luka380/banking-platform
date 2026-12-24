package saga

import "context"

// ctxKey is an unexported type used to namespace saga-related context keys.
// Using a distinct unexported type avoids collisions with other packages that
// stash values onto the same context.
type ctxKey int

const (
	keySagaID ctxKey = iota
	keySagaStep
	keyActingEmployeeID
	keyMoneyUnderWay
	keyUndoes
)

// WithSagaID returns a context carrying the given saga ID. Side-effect
// repositories read this value to stamp it onto rows for end-to-end audit.
func WithSagaID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keySagaID, id)
}

// WithSagaStep returns a context carrying the current saga step kind.
func WithSagaStep(ctx context.Context, step StepKind) context.Context {
	return context.WithValue(ctx, keySagaStep, step)
}

// WithActingEmployeeID returns a context carrying the employee ID that
// initiated the saga (for audit trails on side-effect rows).
func WithActingEmployeeID(ctx context.Context, id uint64) context.Context {
	return context.WithValue(ctx, keyActingEmployeeID, id)
}

// WithMoneyUnderWay says that the call moves money that has already left somebody's account:
// it is returned, or it belongs to a trade that has happened. account-service accepts such
// a call also for an account that was deactivated or expired in the meantime. The undoing
// of a saga step is always such a call.
func WithMoneyUnderWay(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyMoneyUnderWay, true)
}

// MoneyUnderWay reports whether ctx carries the mark of WithMoneyUnderWay.
func MoneyUnderWay(ctx context.Context) bool {
	v, _ := ctx.Value(keyMoneyUnderWay).(bool)
	return v
}

// WithUndo says that the call gives the money of an earlier debit back. debitKey is the
// idempotency key of that debit. account-service no longer counts it in the spending of the
// client.
func WithUndo(ctx context.Context, debitKey string) context.Context {
	return context.WithValue(WithMoneyUnderWay(ctx), keyUndoes, debitKey)
}

// UndoneKey returns the key that WithUndo has set, or "".
func UndoneKey(ctx context.Context) string {
	v, _ := ctx.Value(keyUndoes).(string)
	return v
}

// SagaIDFromContext returns the saga ID stored on ctx, if any.
func SagaIDFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(keySagaID).(string)
	return v, ok
}

// SagaStepFromContext returns the saga step kind stored on ctx, if any.
func SagaStepFromContext(ctx context.Context) (StepKind, bool) {
	v, ok := ctx.Value(keySagaStep).(StepKind)
	return v, ok
}

// ActingEmployeeIDFromContext returns the acting employee ID stored on ctx, if any.
func ActingEmployeeIDFromContext(ctx context.Context) (uint64, bool) {
	v, ok := ctx.Value(keyActingEmployeeID).(uint64)
	return v, ok
}
