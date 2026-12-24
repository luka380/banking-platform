package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	kafkamsg "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/shared/orderkind"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
	stocksaga "github.com/exbanka/stock-service/internal/saga"
)

// ExerciseInput captures the parameters of an Exercise call. The caller is
// always the buyer; the buyer- and seller-side account IDs are read straight
// off the contract (bound at accept time).
type ExerciseInput struct {
	ContractID      uint64
	ActorUserID     int64
	ActorSystemType string
	// OnBehalfOfFundID, when non-zero, signals that this exercise is on behalf
	// of a fund (E2, Plan E). The manager-only check is enforced in the handler
	// before this input is constructed. When set, acquired shares land in
	// fund_holdings instead of the buyer's personal holdings.
	OnBehalfOfFundID uint64
}

// ExerciseContract runs the exercise saga (§6.2 of spec):
//
//  0. claim_contract — the contract becomes EXERCISING, for this exercise only.
//  1. reserve_strike — ReserveFunds on buyer for strike_amount.
//  2. settle_strike_buyer — PartialSettle on buyer (debit strike).
//     When an account is in another currency than the contract, the bank then takes
//     that amount and gives the seller's (bank_takes_strike, bank_gives_strike).
//  3. credit_strike_seller — CreditAccount on seller (proceeds).
//  4. consume_seller_holding — decrement seller's holding. [Pivot]
//  5. upsert_buyer_holding — credit the buyer with the acquired shares.
//  6. record_seller_strike_gain — write the seller's capital-gain row.
//  7. record_buyer_exercise_cost — write the buyer's capital-gain row.
//  8. mark_contract_exercised — flip contract.Status = exercised.
//  9. publish_otc_exercise_event — Kafka + in-app notifications.
//
// There is NO pivot (removed 2026-05-29). Every state-changing step has an
// inverse Backward, so a failure at any forward step unwinds the whole flow in
// reverse — matching the SAGA spec's symmetric C5…C1. This is safe because
// compensation runs synchronously inside Execute, before ExerciseContract
// returns: the buyer cannot act on the briefly-credited shares mid-flight, so
// returning them to the seller (consume's Backward) and removing them from the
// buyer (upsert's Backward) fully restores prior state. The money steps
// (reserve/settle/credit) already had inverse Backwards. Net invariants: per
// currency SUM(available+reserved) and per symbol SUM(quantity+reserved) are
// unchanged on any Compensated outcome, and the contract stays "active" unless
// the flow Completes.
func (s *OTCOfferService) ExerciseContract(ctx context.Context, in ExerciseInput) (*model.OptionContract, error) {
	if s.sagaRepo == nil || s.accounts == nil || s.holdingRes == nil || s.holdingRepo == nil {
		return nil, errOTCSagaDepsNotWired
	}

	c, err := s.contracts.GetByID(in.ContractID)
	if err != nil {
		return nil, err
	}
	if c.Status == model.OptionContractStatusExercising {
		return nil, ErrContractExercising
	}
	if c.Status != model.OptionContractStatusActive {
		return nil, status.Error(codes.FailedPrecondition, "contract is not active")
	}

	if !c.SettlementDate.After(time.Now().UTC().Truncate(24 * time.Hour)) {
		return nil, status.Error(codes.FailedPrecondition, "contract has expired (settlement_date <= today)")
	}
	// Only the contract buyer may exercise. Comparison runs through the
	// (owner_type, owner_id) identity, derived from the actor's legacy pair.
	actorOwnerType, actorOwnerID := model.OwnerFromLegacy(uint64(in.ActorUserID), in.ActorSystemType)
	if c.BuyerOwnerType != actorOwnerType || !ownerIDEqual(c.BuyerOwnerID, actorOwnerID) {
		return nil, status.Error(codes.PermissionDenied, "only the contract buyer can exercise")
	}

	if c.BuyerAccountID == 0 || c.SellerAccountID == 0 {
		return nil, status.Error(codes.FailedPrecondition, "contract has no bound accounts")
	}

	sagaID := uuid.NewString()
	sg, state, err := s.buildExerciseSaga(ctx, sagaID, c)
	if err != nil {
		return nil, err
	}
	err = sg.Execute(ctx, state)
	if errors.Is(err, saga.ErrInterrupted) && c.Status == model.OptionContractStatusExercising {
		log.Printf("WARN: exercise of contract %d is not finished: %v", c.ID, err)
		return c, nil // FinishExercises goes on
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// FinishExercises continues the exercises that their request could not end. A contract is
// EXERCISED afterwards, or ACTIVE again.
func (s *OTCOfferService) FinishExercises(ctx context.Context) error {
	contracts, err := s.contracts.ListExercising(unfinishedAfter)
	if err != nil {
		return err
	}
	for i := range contracts {
		if err := s.RecoverExerciseSaga(ctx, contracts[i].ExerciseSagaID, contracts[i].ID); err != nil {
			log.Printf("WARN: exercise of contract %d is not finished: %v", contracts[i].ID, err)
		}
		if c, err := s.contracts.GetByID(contracts[i].ID); err == nil && c.Status == model.OptionContractStatusActive {
			s.notifyOTCParty(ctx, kafkamsg.OTCParty{OwnerType: string(c.BuyerOwnerType), OwnerID: c.BuyerOwnerID}, "OTC_CONTRACT_FAILED", "otc_contract", c.ID,
				map[string]string{"failure_reason": "the exercise of " + c.Ticker + " was refused; the contract is active again"})
		}
	}
	return nil
}

// buildExerciseSaga assembles the exercise saga for contract c under the given
// sagaID. Pure assembly: it recomputes every derived value (account snapshots,
// strike amounts, FX, seller cost basis, idempotency keys) from the contract
// alone, so crash recovery can rebuild the identical saga from just
// (sagaID, contractID) and re-drive it (RecoverExerciseSaga). Request-time
// gates (status, expiry, actor permission) live in ExerciseContract, not here,
// so recovery is not blocked by a since-expired contract. state["order_id"] is
// set to the contract id so every persisted saga_logs row carries it for the
// recovery lookup.
func (s *OTCOfferService) buildExerciseSaga(ctx context.Context, sagaID string, c *model.OptionContract) (*saga.Saga, *saga.State, error) {
	if s.sagaRepo == nil || s.accounts == nil || s.holdingRes == nil || s.holdingRepo == nil {
		return nil, nil, errOTCSagaDepsNotWired
	}

	// A later run of an exercise that has claimed the contract uses what the first one saw.
	claimed := c.ExerciseSagaID == sagaID
	if !claimed {
		// A failed attempt may have left amounts at an older rate.
		c.BuyerStrikeAmount, c.SellerStrikeAmount = decimal.Zero, decimal.Zero
		c.SellerCostBasis, c.ExerciseMarketPrice = nil, nil
	}
	// The seller's gain needs what they paid for the shares, before the shares leave.
	if !claimed && s.capitalGainRepo != nil && s.holdings != nil {
		sellerHolding, herr := s.holdings.GetByOwnerAndSecurity(c.SellerOwnerType, c.SellerOwnerID, "stock", c.StockID)
		if herr != nil {
			log.Printf("WARN: OTC exercise contract=%d: seller holding lookup failed (capital gain will be skipped): %v", c.ID, herr)
		} else if sellerHolding != nil {
			c.SellerCostBasis = &sellerHolding.AveragePrice
		}
	}
	sellerCostBasisKnown := c.SellerCostBasis != nil
	var sellerCostBasis decimal.Decimal
	if sellerCostBasisKnown {
		sellerCostBasis = *c.SellerCostBasis
	}
	// Snapshot the underlying's current market price for the buyer's
	// exercise-gain row ((market-strike)*qty - premium, resolution-month
	// model). Done pre-saga so a lookup failure degrades to "skip the buyer
	// tax row + keep basis at strike" rather than blocking the exercise (money
	// safety first). Market price is in the underlying's exchange currency,
	// which equals the strike currency for a same-stock option.
	if !claimed && s.capitalGainRepo != nil && s.stockMeta != nil {
		if lst, lerr := s.stockMeta.GetListingBySecurityIDAndType(c.StockID, "stock"); lerr == nil && lst != nil && lst.Price.IsPositive() {
			c.ExerciseMarketPrice = &lst.Price
		} else if lerr != nil {
			log.Printf("WARN: OTC exercise saga: market price lookup for stock %d failed (buyer exercise gain skipped, basis falls back to strike): %v", c.StockID, lerr)
		}
	}
	marketPriceKnown := c.ExerciseMarketPrice != nil
	var marketPrice decimal.Decimal
	if marketPriceKnown {
		marketPrice = *c.ExerciseMarketPrice
	}
	buyerExerciseGainKey := fmt.Sprintf("%s:buyer-exercise-cg", sagaID)

	buyerAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: c.BuyerAccountID})
	if err != nil {
		return nil, nil, fmt.Errorf("get buyer account: %w", err)
	}
	sellerAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: c.SellerAccountID})
	if err != nil {
		return nil, nil, fmt.Errorf("get seller account: %w", err)
	}
	paid, err := s.payment(ctx, c.Quantity.Mul(c.StrikePrice), c.StrikeCurrency, buyerAcct.CurrencyCode, sellerAcct.CurrencyCode,
		c.BuyerStrikeAmount, c.SellerStrikeAmount)
	if err != nil {
		return nil, nil, fmt.Errorf("strike: %w", err)
	}
	if paid.converted() {
		// The first step stores both amounts, so that a later run uses them again.
		c.BuyerStrikeAmount, c.BuyerStrikeCurrency = paid.buyer, paid.buyerCurrency
		c.SellerStrikeAmount = paid.seller
	}

	// Gains and the price of the acquired shares are in the currency of the stock.
	// Contracts from before 2026-12 can have a strike price in another one.
	strike, gainCurrency := c.StrikePrice, c.StrikeCurrency
	if stockCurrency, err := s.stockCurrency(c.StockID); err != nil {
		return nil, nil, err
	} else if stockCurrency != c.StrikeCurrency {
		if strike, err = s.convert(ctx, c.StrikePrice, c.StrikeCurrency, stockCurrency, true); err != nil {
			return nil, nil, fmt.Errorf("strike: %w", err)
		}
		gainCurrency = stockCurrency
	}
	// A fund keeps its prices in RSD.
	fundPriceRSD := c.StrikePrice
	if c.OnBehalfOfFundID != nil && *c.OnBehalfOfFundID != 0 {
		if paid.buyerCurrency == "RSD" {
			fundPriceRSD = paid.buyer.Div(c.Quantity)
		} else if fundPriceRSD, err = s.convert(ctx, c.StrikePrice, c.StrikeCurrency, "RSD", true); err != nil {
			return nil, nil, fmt.Errorf("strike: %w", err)
		}
	}

	// Deterministic idempotency keys for capital-gain rows so their Backward
	// closures can delete the exact row by key (idempotent on retry).
	sellerStrikeGainKey := fmt.Sprintf("%s:seller-strike-cg", sagaID)

	// Synthetic txn ID for ConsumeForOTCContract idempotency: derived from
	// the contract ID so retries land in the same row.
	syntheticTxnID := c.ID + 1_000_000_000_000
	qty := c.Quantity.IntPart()

	settleMemo := fmt.Sprintf("OTC strike for contract #%d", c.ID)
	idemSeller := "otc-exercise-" + sagaID + "-seller"
	creditMemo := fmt.Sprintf("OTC strike credit for contract #%d", c.ID)
	compBuyerMemo := fmt.Sprintf("Compensating OTC strike #%d", c.ID)
	compBuyerKey := "otc-exercise-" + sagaID + "-comp-buyer"
	compSellerMemo := fmt.Sprintf("Compensating OTC strike credit #%d", c.ID)
	compSellerKey := "otc-exercise-" + sagaID + "-comp-seller"
	// Contract-scoped marker key making the buyer-credit step idempotent on
	// replay (saga retry / crash recovery). Forward and Backward share it so
	// the credit lands exactly once and its reversal pairs up exactly.
	buyerCreditKey := fmt.Sprintf("otc-exercise-buyer-credit-%d", c.ID)

	// Build buyer holding with metadata (resolved once outside the saga steps
	// to avoid repeated lookups on retry).
	// Basis step-up: under the resolution-month model the buyer is taxed on
	// (market-strike) at exercise, so their acquired-share cost basis is the
	// market price — otherwise a later sale at market would re-tax the same
	// appreciation (double taxation). Falls back to strike when the market
	// price is unknown (degraded mode, preserves pre-fix behaviour). Spec §3.1.
	buyerBasis := strike
	if marketPriceKnown {
		buyerBasis = marketPrice
	}
	buyerHolding := &model.Holding{
		OwnerType:    c.BuyerOwnerType,
		OwnerID:      c.BuyerOwnerID,
		SecurityType: "stock",
		SecurityID:   c.StockID,
		Ticker:       c.Ticker,
		Quantity:     qty,
		AveragePrice: buyerBasis,
		AccountID:    c.BuyerAccountID,
	}
	if s.stockMeta != nil {
		if stk, gerr := s.stockMeta.GetStockByID(c.StockID); gerr == nil && stk != nil {
			buyerHolding.Name = stk.Name
			if buyerHolding.Ticker == "" {
				buyerHolding.Ticker = stk.Ticker
			}
		} else if gerr != nil {
			log.Printf("WARN: OTC exercise saga=%s: stockMeta.GetStockByID(%d) failed (name will be blank): %v", sagaID, c.StockID, gerr)
		}
		if lst, lerr := s.stockMeta.GetListingBySecurityIDAndType(c.StockID, "stock"); lerr == nil && lst != nil {
			buyerHolding.ListingID = lst.ID
		} else if lerr != nil {
			log.Printf("WARN: OTC exercise saga=%s: stockMeta.GetListingBySecurityIDAndType(%d) failed (listing_id will be 0): %v", sagaID, c.StockID, lerr)
		}
	}

	state := saga.NewState()
	// Stamp the contract id as order_id on every persisted saga_logs row so
	// crash recovery can rebuild this saga from just (sagaID, contractID).
	state.Set("order_id", c.ID)
	state.Set("step:reserve_strike:amount", paid.buyer)
	state.Set("step:reserve_strike:currency", paid.buyerCurrency)
	state.Set("step:settle_strike_buyer:amount", paid.buyer)
	state.Set("step:settle_strike_buyer:currency", paid.buyerCurrency)
	state.Set("step:credit_strike_seller:amount", paid.seller)
	state.Set("step:credit_strike_seller:currency", paid.sellerCurrency)
	state.Set("step:consume_seller_holding:amount", c.Quantity)

	exercisedAt := time.Now().UTC()

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		WithInterrupt(saga.Uncertain).
		Add(saga.Step{
			Name:     saga.StepClaimContract,
			Forward:  func(context.Context, *saga.State) error { return s.claimForExercise(c, sagaID) },
			Backward: func(context.Context, *saga.State) error { return s.giveBackExercise(c, sagaID) },
		}).
		Add(saga.Step{
			Name: saga.StepReserveStrike,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.ReserveFunds(ctx, c.BuyerAccountID, syntheticTxnID, paid.buyer, paid.buyerCurrency,
					saga.IdempotencyKey(sagaID, saga.StepReserveStrike), orderkind.OTCStrike)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.ReleaseReservation(ctx, syntheticTxnID,
					saga.IdempotencyKey(sagaID, saga.StepReserveStrike)+":compensate", orderkind.OTCStrike)
				return e
			},
		}).
		Add(saga.Step{
			Name: saga.StepSettleStrikeBuyer,
			Forward: func(ctx context.Context, _ *saga.State) error {
				// order_transaction_id MUST be globally unique (account-service
				// enforces UNIQUE(order_transaction_id) on the settlements
				// table). A constant like literal 1 collides with the first-ever
				// settlement and silently no-ops every later OTC settle (buyer
				// never debited, seller still credited → money created). Derive
				// it from the saga id so it is unique AND deterministic on retry.
				settleTxnID := computeSettleSeq(sagaID, c.ID, 0)
				_, e := s.accounts.PartialSettleReservation(ctx, syntheticTxnID, settleTxnID, paid.buyer, settleMemo,
					saga.IdempotencyKey(sagaID, saga.StepSettleStrikeBuyer), orderkind.OTCStrike)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				// Reverse buyer debit (credit it back in buyer's currency).
				_, e := s.accounts.CreditAccount(ctx, buyerAcct.AccountNumber, paid.buyer, compBuyerMemo, compBuyerKey)
				return e
			},
		})
	sg = s.addBankSteps(sg, saga.StepBankTakesStrike, saga.StepBankGivesStrike, paid,
		func() string { return settleMemo }, "otc-exercise-"+sagaID)
	sg.
		Add(saga.Step{
			Name: saga.StepCreditStrikeSeller,
			Forward: func(ctx context.Context, _ *saga.State) error {
				// The seller is bound by the contract, also when the account was closed since.
				_, e := s.accounts.CreditAccount(saga.WithMoneyUnderWay(ctx), sellerAcct.AccountNumber, paid.seller, creditMemo, idemSeller)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.DebitAccount(ctx, sellerAcct.AccountNumber, paid.seller, compSellerMemo, compSellerKey)
				return e
			},
		}).
		Add(saga.Step{
			Name: saga.StepConsumeSellerHolding,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.holdingRes.ConsumeForOTCContract(ctx, c.ID, qty, syntheticTxnID)
				return e
			},
			// Pivot removed (2026-05-29): the share transfer is fully reversible
			// within the synchronous saga — compensation runs before Exercise
			// returns, so the buyer cannot act on the shares mid-flight. The
			// backward step returns the consumed shares (and their reservation)
			// to the seller, so a failure in any later step (F5 etc.) fully
			// unwinds rather than leaving money moved without shares.
			Backward: func(ctx context.Context, _ *saga.State) error {
				return s.holdingRes.RestoreForOTCContract(ctx, c.ID, syntheticTxnID)
			},
		}).
		Add(saga.Step{
			Name: saga.StepUpsertBuyerHolding,
			Forward: func(ctx context.Context, _ *saga.State) error {
				// E2: if the contract was placed on behalf of a fund, credit
				// fund_holdings instead of the buyer's personal holdings.
				if c.OnBehalfOfFundID != nil && *c.OnBehalfOfFundID != 0 && s.fundHoldingRepo != nil {
					fh := &model.FundHolding{
						FundID:          *c.OnBehalfOfFundID,
						SecurityType:    "stock",
						SecurityID:      c.StockID,
						Quantity:        qty,
						AveragePriceRSD: fundPriceRSD,
					}
					return s.fundHoldingRepo.UpsertIdempotent(fh, buyerCreditKey)
				}
				return s.holdingRepo.UpsertIdempotent(ctx, buyerHolding, buyerCreditKey)
			},
			// Reverse the buyer credit: remove the acquired shares again so a
			// later-step failure fully unwinds the transfer (pivot removal —
			// 2026-05-29). Mirrors the forward's fund-vs-personal branch; both
			// decrement helpers no-op when the row is absent, so the backward
			// pass is idempotent on retry.
			Backward: func(ctx context.Context, _ *saga.State) error {
				if c.OnBehalfOfFundID != nil && *c.OnBehalfOfFundID != 0 && s.fundHoldingRepo != nil {
					return s.fundHoldingRepo.DecrementForFundSecurityIdempotent(*c.OnBehalfOfFundID, "stock", c.StockID, qty, buyerCreditKey)
				}
				return s.holdingRepo.DecrementForOwnerIdempotent(ctx, c.BuyerOwnerType, c.BuyerOwnerID, "stock", c.StockID, qty, buyerCreditKey)
			},
		}).
		Add(saga.Step{
			Name: saga.StepRecordSellerStrikeGain,
			Forward: func(ctx context.Context, _ *saga.State) error {
				if s.capitalGainRepo == nil || !sellerCostBasisKnown {
					if s.capitalGainRepo != nil && !sellerCostBasisKnown {
						log.Printf("WARN: OTC exercise saga=%s: seller capital gain skipped (cost basis unknown — holding lookup failed pre-saga)", sagaID)
					}
					return nil
				}
				gain := strike.Sub(sellerCostBasis).Mul(decimal.NewFromInt(qty))
				cg := &model.CapitalGain{
					OwnerType:        c.SellerOwnerType,
					OwnerID:          c.SellerOwnerID,
					OTC:              true,
					SecurityType:     "stock",
					Ticker:           c.Ticker,
					Quantity:         qty,
					BuyPricePerUnit:  sellerCostBasis,
					SellPricePerUnit: strike,
					TotalGain:        gain,
					Currency:         gainCurrency,
					AccountID:        c.SellerAccountID,
					TaxYear:          exercisedAt.Year(),
					TaxMonth:         int(exercisedAt.Month()),
					IdempotencyKey:   &sellerStrikeGainKey,
				}
				return s.capitalGainRepo.Create(cg)
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				// Delete the seller's capital-gain row by its deterministic key.
				// This step is post-pivot: the stocks already transferred, but
				// if a later post-pivot step fails (e.g. mark_contract_exercised)
				// and rollback unwinds through here, the CG row must be removed
				// because the exercise is not yet finalized. Without deletion the
				// accounting ledger permanently over-reports the seller's gain
				// even though the contract was never marked exercised.
				if s.capitalGainRepo == nil {
					return nil
				}
				return s.capitalGainRepo.DeleteByIdempotencyKey(sellerStrikeGainKey)
			},
		}).
		Add(saga.Step{
			Name: saga.StepRecordBuyerExerciseCost,
			// Resolution-month model (2026-06-04): tax the buyer at exercise on
			// (market - strike) * qty - premium, in the exercise month. The
			// premium is no longer booked at accept (see otc_accept_saga.go).
			// The buyer's basis is stepped up to market on the credited holding
			// (above) so a later sale does not re-tax (market - strike).
			// Best-effort: skipped when the market price is unknown. The row may
			// be negative (premium > bargain), which correctly reduces the
			// buyer's month gain. Spec §3.1, §4 C2.
			Forward: func(ctx context.Context, _ *saga.State) error {
				if s.capitalGainRepo == nil || !marketPriceKnown {
					return nil
				}
				premium, err := s.convert(ctx, c.PremiumPaid, c.PremiumCurrency, gainCurrency, true)
				if err != nil {
					log.Printf("WARN: OTC exercise saga=%s: premium FX convert failed (buyer gain skipped): %v", sagaID, err)
					return nil
				}
				gain := marketPrice.Sub(strike).Mul(decimal.NewFromInt(qty)).Sub(premium)
				cg := &model.CapitalGain{
					OwnerType:        c.BuyerOwnerType,
					OwnerID:          c.BuyerOwnerID,
					OTC:              true,
					SecurityType:     "option",
					Ticker:           c.Ticker,
					Quantity:         qty,
					BuyPricePerUnit:  strike,
					SellPricePerUnit: marketPrice,
					TotalGain:        gain,
					Currency:         gainCurrency,
					AccountID:        c.BuyerAccountID,
					TaxYear:          exercisedAt.Year(),
					TaxMonth:         int(exercisedAt.Month()),
					IdempotencyKey:   &buyerExerciseGainKey,
				}
				return s.capitalGainRepo.Create(cg)
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				if s.capitalGainRepo == nil {
					return nil
				}
				return s.capitalGainRepo.DeleteByIdempotencyKey(buyerExerciseGainKey)
			},
		}).
		Add(saga.Step{
			Name: saga.StepMarkContractExercised,
			Forward: func(ctx context.Context, _ *saga.State) error {
				exercised, err := s.contracts.Change(c.ID, func(_ *gorm.DB, fresh *model.OptionContract) error {
					if fresh.ExerciseSagaID != sagaID {
						return ErrContractExercising
					}
					if fresh.Status == model.OptionContractStatusExercising {
						fresh.Status, fresh.ExercisedAt = model.OptionContractStatusExercised, &exercisedAt
					}
					return nil
				})
				if err == nil {
					*c = *exercised
				}
				return err
			},
			// claim_contract makes the contract ACTIVE again, after everything else is undone.
		}).
		Add(saga.Step{
			Name: saga.StepPublishOTCExercise,
			Forward: func(ctx context.Context, _ *saga.State) error {
				payload := kafkamsg.OTCContractExercisedMessage{
					MessageID:         uuid.NewString(),
					OccurredAt:        exercisedAt.Format(time.RFC3339),
					ContractID:        c.ID,
					Buyer:             kafkamsg.OTCParty{OwnerType: string(c.BuyerOwnerType), OwnerID: c.BuyerOwnerID},
					Seller:            kafkamsg.OTCParty{OwnerType: string(c.SellerOwnerType), OwnerID: c.SellerOwnerID},
					StrikeAmountPaid:  paid.seller.String(),
					SharesTransferred: decimal.NewFromInt(qty).String(),
					ExercisedAt:       exercisedAt.Format(time.RFC3339),
				}
				if data, merr := json.Marshal(payload); merr == nil {
					s.publishViaOutboxOrDirect(ctx, kafkamsg.TopicOTCContractExercised, data, sagaID)
				}
				// In-app notifications — best-effort.
				exData := map[string]string{
					"ticker": c.Ticker, "shares_transferred": decimal.NewFromInt(qty).String(),
					"strike_amount_paid": paid.seller.String(),
				}
				s.notifyOTCParty(ctx, kafkamsg.OTCParty{OwnerType: string(c.BuyerOwnerType), OwnerID: c.BuyerOwnerID}, "OTC_CONTRACT_EXERCISED", "otc_contract", c.ID, exData)
				s.notifyOTCParty(ctx, kafkamsg.OTCParty{OwnerType: string(c.SellerOwnerType), OwnerID: c.SellerOwnerID}, "OTC_CONTRACT_EXERCISED", "otc_contract", c.ID, exData)
				return nil
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				// Publish step backward: no-op. Past the pivot, and outbox
				// ensures delivery — we don't need to undo a publish.
				return nil
			},
		})

	return sg, state, nil
}

// claimForExercise lets one exercise at a time work on the contract.
func (s *OTCOfferService) claimForExercise(c *model.OptionContract, sagaID string) error {
	claimed, err := s.contracts.Change(c.ID, func(_ *gorm.DB, fresh *model.OptionContract) error {
		if fresh.ExerciseSagaID == sagaID {
			return nil // a repeat
		}
		if fresh.Status != model.OptionContractStatusActive {
			return ErrContractExercising
		}
		fresh.Status, fresh.ExerciseSagaID = model.OptionContractStatusExercising, sagaID
		fresh.BuyerStrikeAmount, fresh.BuyerStrikeCurrency = c.BuyerStrikeAmount, c.BuyerStrikeCurrency
		fresh.SellerStrikeAmount = c.SellerStrikeAmount
		fresh.SellerCostBasis, fresh.ExerciseMarketPrice = c.SellerCostBasis, c.ExerciseMarketPrice
		return nil
	})
	if err == nil {
		*c = *claimed
	}
	return err
}

// giveBackExercise makes the contract ACTIVE again after an exercise was undone.
func (s *OTCOfferService) giveBackExercise(c *model.OptionContract, sagaID string) error {
	active, err := s.contracts.Change(c.ID, func(_ *gorm.DB, fresh *model.OptionContract) error {
		if fresh.ExerciseSagaID != sagaID {
			return nil
		}
		fresh.Status, fresh.ExerciseSagaID, fresh.ExercisedAt = model.OptionContractStatusActive, "", nil
		fresh.BuyerStrikeAmount, fresh.SellerStrikeAmount = decimal.Zero, decimal.Zero
		fresh.SellerCostBasis, fresh.ExerciseMarketPrice = nil, nil
		return nil
	})
	if err == nil {
		*c = *active
	}
	return err
}
