package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	contract "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// OrderFilledPublisher abstracts Kafka event publishing for order fill events.
// maxConsecutiveFillFailures bounds how many times the engine retries a fill
// that keeps failing before it gives up and aborts the order (releasing the
// reservation). Sized to absorb brief transient downstream hiccups while still
// terminating quickly on a persistent fault.
const maxConsecutiveFillFailures = 8

// fillRetryBackoff is the pause between consecutive failed fill attempts.
const fillRetryBackoff = 250 * time.Millisecond

type OrderFilledPublisher interface {
	PublishOrderFilled(ctx context.Context, msg interface{}) error
	PublishGeneralNotification(ctx context.Context, msg contract.GeneralNotificationMessage) error
}

// ExchangeOpenChecker reports whether a listing's exchange is currently open for
// trading, using the SAME predicate the API stamps onto is_open (testing mode OR
// within trading hours). The engine gates fills on this so an order never fills
// while the exchange reports is_open=false — keeping fills and the reported
// open/closed state consistent. Satisfied by *ExchangeService.
type ExchangeOpenChecker interface {
	IsExchangeOpen(exchangeID uint64) (bool, error)
}

type OrderExecutionEngine struct {
	baseCtx     context.Context
	orderRepo   OrderRepo
	txRepo      OrderTransactionRepo
	listingRepo ListingRepo
	settingRepo SettingRepo
	producer    OrderFilledPublisher
	fillHandler FillHandler // processes fills (holdings + account)
	// exchangeChecker gates fills on the listing's exchange being open (the same
	// predicate as is_open). Nil-safe: when unset (e.g. in unit tests) the gate is
	// skipped and fills proceed as before. Wired via SetExchangeChecker.
	exchangeChecker ExchangeOpenChecker
	mu              sync.Mutex
	activeJobs      map[uint64]context.CancelFunc // orderID -> cancel
	// wakeCh is a broadcast channel every order goroutine selects on while it
	// waits between portions. WakeAll closes-and-replaces it so all sleeping
	// goroutines wake immediately and re-evaluate (used when testing mode is
	// enabled so existing orders fill at once instead of finishing their wait).
	wakeCh chan struct{}
	limits ActuaryClientAPI
	ended  func(*model.Order) (bool, error)
}

// SetEnded gives the engine the check that closes an order on a contract that has ended.
func (e *OrderExecutionEngine) SetEnded(ended func(*model.Order) (bool, error)) { e.ended = ended }

func (e *OrderExecutionEngine) closedAsEnded(order *model.Order) bool {
	if e.ended == nil {
		return false
	}
	closed, err := e.ended(order)
	if err != nil {
		log.Printf("WARN: order engine: order %d on an ended contract: %v", order.ID, err)
	}
	return closed || err != nil // ResumeUnfinished tries again
}

// SetLimits lets the engine finish the counting of orders in the limits of employees.
func (e *OrderExecutionEngine) SetLimits(client ActuaryClientAPI) { e.limits = client }

// NewOrderExecutionEngine constructs the engine. baseCtx MUST be a long-lived
// context (typically the one created in cmd/main.go from context.Background()).
// It is used as the parent of every order-execution goroutine, decoupling fill
// execution from the lifetime of the gRPC request that triggered it.
func NewOrderExecutionEngine(
	baseCtx context.Context,
	orderRepo OrderRepo,
	txRepo OrderTransactionRepo,
	listingRepo ListingRepo,
	settingRepo SettingRepo,
	producer OrderFilledPublisher,
	fillHandler FillHandler,
) *OrderExecutionEngine {
	return &OrderExecutionEngine{
		baseCtx:     baseCtx,
		orderRepo:   orderRepo,
		txRepo:      txRepo,
		listingRepo: listingRepo,
		settingRepo: settingRepo,
		producer:    producer,
		fillHandler: fillHandler,
		activeJobs:  make(map[uint64]context.CancelFunc),
		wakeCh:      make(chan struct{}),
	}
}

// SetExchangeChecker wires the live exchange open/closed checker so the engine
// only fills orders while the listing's exchange is open (testing mode OR within
// trading hours). Kept as a setter rather than a constructor arg so existing
// callers/tests that build the engine without it remain valid (nil ⇒ gate off).
func (e *OrderExecutionEngine) SetExchangeChecker(c ExchangeOpenChecker) {
	e.exchangeChecker = c
}

// currentWake returns the live broadcast channel under the lock.
func (e *OrderExecutionEngine) currentWake() chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.wakeCh
}

// testingModeEnabled reports the current global testing-mode setting.
func (e *OrderExecutionEngine) testingModeEnabled() bool {
	if e.settingRepo == nil {
		return false
	}
	v, _ := e.settingRepo.Get("testing_mode")
	return v == "true"
}

// WakeAll wakes every in-flight order goroutine so it re-evaluates immediately,
// and (re)starts execution for any active-approved order that has no goroutine.
// Called when testing mode is switched on so existing unfilled orders fill at
// once — no waiting on the per-order timer. Idempotent and safe to call often.
func (e *OrderExecutionEngine) WakeAll() {
	e.mu.Lock()
	old := e.wakeCh
	e.wakeCh = make(chan struct{})
	e.mu.Unlock()
	close(old) // broadcast: unblocks every goroutine selecting on `old`

	// Resume any approved order that lost (or never had) a goroutine.
	e.ResumeUnfinished()
}

// ResumeUnfinished starts the execution of every order that needs it and has none: after
// a restart, after an order was created by a job, and when account-service was away. It
// runs at the start of the service and then regularly.
func (e *OrderExecutionEngine) ResumeUnfinished() {
	ids, err := e.orderRepo.ListUnfinished()
	if err != nil {
		log.Printf("WARN: order engine: failed to list unfinished orders: %v", err)
		return
	}
	for _, id := range ids {
		e.StartOrderExecution(e.baseCtx, id) // no-op if already active
	}
}

// StartOrderExecution launches a background goroutine for a single order.
// The ctx parameter is ignored for the goroutine's lifetime; the goroutine
// always uses a context derived from the engine's baseCtx so it is not
// cancelled when the calling gRPC request ends.
func (e *OrderExecutionEngine) StartOrderExecution(_ context.Context, orderID uint64) {
	e.mu.Lock()
	if _, exists := e.activeJobs[orderID]; exists {
		e.mu.Unlock()
		return // already running
	}

	orderCtx, cancel := context.WithCancel(e.baseCtx)
	e.activeJobs[orderID] = cancel
	e.mu.Unlock()

	go e.executeOrder(orderCtx, orderID)
}

// StopOrderExecution cancels the execution goroutine for an order.
func (e *OrderExecutionEngine) StopOrderExecution(orderID uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cancel, exists := e.activeJobs[orderID]; exists {
		cancel()
		delete(e.activeJobs, orderID)
	}
}

func (e *OrderExecutionEngine) executeOrder(ctx context.Context, orderID uint64) {
	defer func() {
		e.mu.Lock()
		delete(e.activeJobs, orderID)
		e.mu.Unlock()
	}()

	// Bound consecutive fill failures. A fill can fail transiently (e.g. a
	// momentary exchange-service or DB hiccup) and is safe to retry, but a
	// *persistent* failure — an FX rate that has moved beyond the reservation
	// buffer, a downstream that is hard-down, a data inconsistency — must not
	// loop forever: doing so spins the goroutine, re-attempts indefinitely,
	// and (before the orphan-cleanup below) littered the DB with a phantom
	// order_transaction per attempt while the buyer's funds stayed reserved.
	// After maxConsecutiveFillFailures, abort the order and release its
	// reservation. A successful fill resets the counter.
	consecutiveFailures := 0
	outage := fillRetryBackoff // grows while the result of a fill is not known

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		order, err := e.orderRepo.GetByID(orderID)
		if err != nil {
			log.Printf("WARN: order engine: order %d not found: %v", orderID, err)
			return
		}

		if order.LimitPending {
			syncLimit(e.orderRepo, e.limits, orderID)
		}

		// An unfinished transaction comes first, also when the order was cancelled
		// meanwhile: its money or shares may have moved.
		txn, err := e.txRepo.PendingFill(orderID)
		if err != nil {
			log.Printf("WARN: order engine: order %d transactions: %v", orderID, err)
			return // ResumeUnfinished tries again
		}
		if txn == nil && (order.IsDone || order.Status != "approved") {
			e.releaseClosed(order)
			return
		}
		if txn == nil && order.RemainingPortions <= 0 {
			order.Close(order.Status)
			if err := e.orderRepo.Update(order); err != nil {
				log.Printf("WARN: order engine: failed to mark order %d done: %v", order.ID, err)
				return
			}
			e.releaseClosed(order)
			return
		}
		if txn == nil {
			if e.closedAsEnded(order) {
				return
			}
			txn = e.nextFill(ctx, order)
			if txn == nil {
				continue // it is not time yet
			}
			if e.closedAsEnded(order) { // while it waited
				return
			}
			if err := e.txRepo.Create(txn); err != nil {
				log.Printf("WARN: order engine: failed to record txn for order %d: %v", orderID, err)
				return
			}
		}

		var fillErr error
		if order.Direction == "buy" {
			fillErr = e.fillHandler.ProcessBuyFill(order, txn)
		} else {
			fillErr = e.fillHandler.ProcessSellFill(order, txn)
		}
		if errors.Is(fillErr, saga.ErrInterrupted) {
			log.Printf("WARN: order engine: order %d fill %d is not finished, going on in %s: %v", orderID, txn.ID, outage, fillErr)
			if !sleep(ctx, outage) {
				return
			}
			outage = min(2*outage, 15*time.Second)
			continue
		}
		outage = fillRetryBackoff
		if fillErr != nil {
			// Nothing of the transaction is left, so its row goes as well. When that
			// fails, the next round finds the row and gets the same answer.
			if delErr := e.txRepo.Delete(txn.ID); delErr != nil {
				log.Printf("WARN: order engine: order %d cleanup of failed-fill txn %d: %v", orderID, txn.ID, delErr)
			}
			consecutiveFailures++
			if consecutiveFailures >= maxConsecutiveFillFailures {
				log.Printf("ERROR: order engine: order %d aborting after %d consecutive fill failures (last: %v) — releasing reservation",
					orderID, consecutiveFailures, fillErr)
				e.abortOrder(order)
				return
			}
			log.Printf("WARN: order engine: order %d fill failed (%d/%d): %v — will retry next iteration",
				orderID, consecutiveFailures, maxConsecutiveFillFailures, fillErr)
			// Brief backoff so failures don't hot-spin when calculateWaitTime rolls 0.
			if !sleep(ctx, fillRetryBackoff) {
				return
			}
			continue
		}
		consecutiveFailures = 0

		finished, err := e.orderRepo.FinishFill(txn)
		if err != nil {
			log.Printf("WARN: order engine: failed to update order %d: %v", orderID, err)
			if !sleep(ctx, fillRetryBackoff) {
				return
			}
			continue // the transaction is still pending and is finished in the next round
		}
		order = finished
		portionSize, execPrice := txn.Quantity, txn.PricePerUnit

		log.Printf("order engine: order %d filled %d/%d at %s",
			orderID, portionSize, order.Quantity, execPrice.StringFixed(4))

		// Publish fill event to Kafka synchronously, AFTER the fill saga has
		// committed and the order row has been updated. Publishing is best-effort
		// observability — a kafka failure does not roll back the fill.
		if e.producer != nil {
			key := fmt.Sprintf("order-fill-%d", txn.ID)
			payload := map[string]any{
				"saga_id":      order.SagaID,
				"order_id":     orderID,
				"order_txn_id": txn.ID,
				// Legacy "user_id" key retained for downstream compatibility;
				// owner_type/owner_id are the source of truth.
				"user_id":          model.OwnerIDOrZero(order.OwnerID),
				"owner_type":       string(order.OwnerType),
				"owner_id":         order.OwnerID,
				"direction":        order.Direction,
				"security_type":    order.SecurityType,
				"ticker":           order.Ticker,
				"filled_qty":       portionSize,
				"remaining_qty":    order.RemainingPortions,
				"price":            execPrice.StringFixed(4),
				"total_price":      txn.TotalPrice.StringFixed(4),
				"native_amount":    decStringPtr(txn.NativeAmount),
				"native_currency":  txn.NativeCurrency,
				"converted_amount": decStringPtr(txn.ConvertedAmount),
				"account_currency": txn.AccountCurrency,
				"fx_rate":          decStringPtr(txn.FxRate),
				"is_done":          order.IsDone,
				"kafka_key":        key,
				"timestamp":        time.Now().Unix(),
			}
			if err := e.producer.PublishOrderFilled(e.baseCtx, payload); err != nil {
				log.Printf("WARN: kafka publish failed for order %d fill %d: %v", orderID, txn.ID, err)
				// Do NOT fail the fill — Kafka is observability, not a
				// correctness gate. A future saga-level publish_kafka step
				// could be used to retry; acceptable for Phase 2.
			}

			// Emit an in-app notification per fill — partial while the order
			// still has portions remaining, full once it completes. Only
			// client-owned orders get a notification; bank-owned orders have
			// no end user to notify.
			if order.OwnerType == model.OwnerClient && order.OwnerID != nil {
				notifType := "ORDER_PARTIALLY_FILLED"
				data := map[string]string{
					"direction":       order.Direction,
					"filled_quantity": strconv.FormatInt(portionSize, 10),
					"ticker":          order.Ticker,
				}
				if order.IsDone {
					notifType = "ORDER_FILLED"
					data = map[string]string{
						"direction": order.Direction,
						"quantity":  strconv.FormatInt(order.Quantity, 10),
						"ticker":    order.Ticker,
					}
				}
				_ = e.producer.PublishGeneralNotification(e.baseCtx, contract.GeneralNotificationMessage{
					UserID:  *order.OwnerID,
					Type:    notifType,
					Data:    data,
					RefType: "order",
					RefID:   order.ID,
				})
			}
		}

		if order.IsDone {
			e.releaseClosed(order)
			if order.LimitPending {
				syncLimit(e.orderRepo, e.limits, orderID)
			}
			return
		}
	}
}

// sleep reports false when the context ended.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// nextFill waits for the next portion of an approved order. It returns nil when the state
// of the order or the market must be looked at again.
func (e *OrderExecutionEngine) nextFill(ctx context.Context, order *model.Order) *model.OrderTransaction {
	remaining := order.RemainingPortions
	// Check if stop/stop-limit trigger conditions are met
	if !e.isOrderTriggered(order) {
		sleep(ctx, 30*time.Second)
		return nil
	}

	listing, err := e.listingRepo.GetByID(order.ListingID)
	if err != nil {
		log.Printf("WARN: order engine: listing %d not found: %v", order.ListingID, err)
		sleep(ctx, 30*time.Second)
		return nil
	}

	// Exchange-open gate. Only fill while the listing's exchange is open — the
	// SAME predicate the API stamps onto is_open (testing mode OR within trading
	// hours). Without this an order could fill while the FE shows is_open=false
	// (e.g. a limit order crossing after-hours), so fills and the reported
	// open/closed state would disagree. Testing mode forces every exchange open,
	// so testing fills are unaffected. On a closed exchange we wait (interruptible
	// — WakeAll on a testing-mode flip re-evaluates immediately) and re-loop
	// rather than committing a fill. A checker error is non-fatal: fall through
	// and let the fill proceed (fail-open) rather than wedging the order.
	if e.exchangeChecker != nil {
		if open, oerr := e.exchangeChecker.IsExchangeOpen(listing.ExchangeID); oerr == nil && !open {
			wake := e.currentWake()
			select {
			case <-time.After(30 * time.Second):
			case <-wake:
			case <-ctx.Done():
			}
			return nil
		}
	}

	// Testing mode (admin "testing" toggle) means: fill immediately — the
	// whole remaining at once, with NO wait — for already-queued and new
	// orders alike. WakeAll (below) interrupts any in-flight wait so this
	// re-evaluation happens the instant the toggle is flipped on.
	testingOn := e.testingModeEnabled()

	// Determine portion size. Under testing mode fill the whole remainder.
	var portionSize int64
	if order.AllOrNone || testingOn {
		portionSize = remaining // all at once
	} else {
		portionSize = rand.Int63n(remaining) + 1 // random [1, remaining]
	}

	// Wait time. Testing mode → 0 (immediate). Otherwise re-evaluate
	// after-hours against the CURRENT testing-mode setting rather than the
	// value stamped on the order row at placement time.
	var waitSeconds int64
	if !testingOn {
		waitSeconds = e.calculateWaitTime(listing.Volume, remaining, order.AfterHours)
	}

	if waitSeconds > 0 {
		// Interruptible wait: WakeAll closes the broadcast channel so we
		// re-loop immediately (e.g. testing mode just turned on) rather than
		// finishing the timer.
		wake := e.currentWake()
		select {
		case <-time.After(time.Duration(waitSeconds) * time.Second):
		case <-wake:
			return nil
		case <-ctx.Done():
			return nil
		}
	}

	// Execute this portion
	execPrice := e.getExecutionPrice(order, listing)

	// Defence in depth: never commit a limit / stop_limit fill that
	// violates the user's price condition. isOrderTriggered should
	// have already filtered this out, but the market quote may have
	// moved during the per-portion wait above, and we re-read the
	// listing in any case. Skip this iteration and try again.
	if !execPriceAllowed(order, execPrice) {
		sleep(ctx, 30*time.Second)
		return nil
	}

	return &model.OrderTransaction{
		OrderID:      order.ID,
		Quantity:     portionSize,
		PricePerUnit: execPrice,
		TotalPrice:   execPrice.Mul(decimal.NewFromInt(portionSize)).Mul(decimal.NewFromInt(order.ContractSize)),
		Commission:   commissionPart(order, portionSize),
		ExecutedAt:   time.Now(),
		Pending:      true,
		SagaID:       uuid.NewString(),
	}
}

// commissionPart returns what the next quantity of an order pays of its commission. All
// parts together are exactly the commission.
func commissionPart(order *model.Order, quantity int64) decimal.Decimal {
	upTo := func(filled int64) decimal.Decimal {
		return order.Commission.Mul(decimal.NewFromInt(filled)).DivRound(decimal.NewFromInt(order.Quantity), 4)
	}
	filled := order.Quantity - order.RemainingPortions
	return upTo(filled + quantity).Sub(upTo(filled))
}

func (e *OrderExecutionEngine) isOrderTriggered(order *model.Order) bool {
	switch order.OrderType {
	case "market":
		return true
	case "limit":
		listing, err := e.listingRepo.GetByID(order.ListingID)
		if err != nil {
			return false
		}
		return limitConditionMet(order, listing)
	case "stop":
		listing, err := e.listingRepo.GetByID(order.ListingID)
		if err != nil {
			return false
		}
		return stopConditionMet(order, listing)
	case "stop_limit":
		listing, err := e.listingRepo.GetByID(order.ListingID)
		if err != nil {
			return false
		}
		// Stop-limit fires only when the stop trigger has been crossed AND
		// the live quote sits on the right side of the limit. Skipping the
		// limit check after a stop trigger let stop-limits fill at any
		// price once the stop was hit — defeating the limit's protection.
		return stopConditionMet(order, listing) && limitConditionMet(order, listing)
	}
	return true
}

// stopConditionMet reports whether the stop trigger price has been crossed for
// a stop / stop_limit order. Buy stops activate when the intraday high reaches
// the stop level; sell stops activate when the intraday low reaches it. A nil
// StopValue is treated as "no stop" (immediately triggered) so the rest of the
// engine behaves as a plain limit.
func stopConditionMet(order *model.Order, listing *model.Listing) bool {
	if order.StopValue == nil {
		return true
	}
	if order.Direction == "buy" {
		return listing.High.GreaterThanOrEqual(*order.StopValue)
	}
	return listing.Low.LessThanOrEqual(*order.StopValue)
}

// limitConditionMet reports whether the live quote satisfies a limit /
// stop_limit order's LimitValue. Buy-limits require ask <= LimitValue
// (we won't pay more than the user authorised); sell-limits require
// bid >= LimitValue (we won't sell for less). A nil LimitValue means the
// order is missing its price condition — treated as "not triggered" so a
// malformed limit never fills.
func limitConditionMet(order *model.Order, listing *model.Listing) bool {
	if order.LimitValue == nil {
		return false
	}
	ask, bid := sideQuotes(listing)
	if order.Direction == "buy" {
		return ask.LessThanOrEqual(*order.LimitValue)
	}
	return bid.GreaterThanOrEqual(*order.LimitValue)
}

// execPriceAllowed reports whether a proposed execution price respects a
// limit / stop_limit order's LimitValue. Market and stop orders fill at any
// price; limit/stop_limit must not cross the user's authorised price.
func execPriceAllowed(order *model.Order, execPrice decimal.Decimal) bool {
	switch order.OrderType {
	case "limit", "stop_limit":
		if order.LimitValue == nil {
			return false
		}
		if order.Direction == "buy" {
			return execPrice.LessThanOrEqual(*order.LimitValue)
		}
		return execPrice.GreaterThanOrEqual(*order.LimitValue)
	}
	return true
}

// sideQuotes returns (ask, bid) for a listing, falling back to listing.Price
// when the side-specific quote is zero — matches the pattern in
// getExecutionPrice so the trigger check and the price calc agree on which
// number is "the current ask" / "the current bid".
func sideQuotes(listing *model.Listing) (decimal.Decimal, decimal.Decimal) {
	// In this single-price simulation the tradeable quote is listing.Price for BOTH
	// sides. Using listing.High as the ask / listing.Low as the bid was a bug: the
	// generated source sets High=max(price,base) / Low=min(price,base) — an envelope
	// pinned to the SEED price — so the "ask" never fell below base and the "bid"
	// never rose above it. A buy-limit BELOW the seed price (or a sell-limit ABOVE
	// it) could therefore never trigger or fill even as the live price oscillated
	// across it (the common "limit order never fills" bug). High/Low remain the
	// displayed intraday range; order triggering + fill pricing track the live price.
	if listing.Price.IsZero() {
		// Defensive fallback for a not-yet-priced listing.
		ask := listing.High
		if ask.IsZero() {
			ask = listing.Price
		}
		bid := listing.Low
		if bid.IsZero() {
			bid = listing.Price
		}
		return ask, bid
	}
	return listing.Price, listing.Price
}

// getExecutionPrice returns the price the next fill will execute at: the live
// ask for buys, the live bid for sells. The limit/stop_limit price condition
// is enforced upstream in isOrderTriggered, so getExecutionPrice no longer
// clamps to LimitValue — previously a buy-limit at 100 facing an ask of 120
// returned 100, fabricating a fill at a price no real seller would offer.
// Falls back to listing.Price whenever the side-specific quote is zero,
// matching OrderService.computeNativeReservation so the engine and placement
// saga agree on the price.
func (e *OrderExecutionEngine) getExecutionPrice(order *model.Order, listing *model.Listing) decimal.Decimal {
	ask, bid := sideQuotes(listing)
	if order.Direction == "buy" {
		return ask
	}
	return bid
}

func (e *OrderExecutionEngine) calculateWaitTime(volume, remaining int64, afterHours bool) int64 {
	if volume <= 0 {
		volume = 1
	}
	if remaining <= 0 {
		remaining = 1
	}
	maxSeconds := int64(24 * 60 / (float64(volume) / float64(remaining)))
	if maxSeconds <= 0 {
		maxSeconds = 1
	}
	// For testing/dev, cap at 60 seconds to keep things responsive
	if maxSeconds > 60 {
		maxSeconds = 60
	}
	waitSeconds := rand.Int63n(maxSeconds + 1)

	if afterHours {
		waitSeconds += 30 * 60 // add 30 minutes
	}

	return waitSeconds
}

// releaseClosed returns what a closed order still holds. When that fails,
// ResumeUnfinished tries again.
func (e *OrderExecutionEngine) releaseClosed(order *model.Order) {
	if !order.ReleasePending {
		return
	}
	if err := e.fillHandler.ReleaseResidualReservation(e.baseCtx, order.ID); err != nil {
		log.Printf("WARN: order engine: release reservation of order %d: %v", order.ID, err)
		return
	}
	if err := e.orderRepo.MarkReleased(order.ID); err != nil {
		log.Printf("WARN: order engine: release reservation of order %d: %v", order.ID, err)
	}
}

// abortOrder terminates an order that cannot make progress (persistent fill
// failures). Any portions already filled stand; the unfilled remainder is
// abandoned and the held funds are returned to the buyer by releasing the
// residual reservation. The order is marked cancelled (the existing terminal
// status) and done so the engine and any reader treat it as finished.
func (e *OrderExecutionEngine) abortOrder(order *model.Order) {
	order.Close("cancelled")
	if err := e.orderRepo.Update(order); err != nil {
		log.Printf("WARN: order engine: failed to mark order %d aborted: %v", order.ID, err)
		return
	}
	e.releaseClosed(order)
	syncLimit(e.orderRepo, e.limits, order.ID)
}

// decStringPtr returns a string encoding of a nullable decimal pointer. Empty
// string for nil. Used for Kafka payload construction — consumers treat the
// empty string the same as "field not populated" (e.g. same-currency fills
// leave native_amount / converted_amount / fx_rate empty).
func decStringPtr(p *decimal.Decimal) string {
	if p == nil {
		return ""
	}
	return p.StringFixed(4)
}
