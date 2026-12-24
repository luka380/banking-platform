// Package service — MintContractFromAcceptedNegotiation is the contract-
// formation primitive used by OTCNegotiationService.AcceptNegotiation
// (Phase 9). It mirrors the existing legacy OTCOfferService.Accept saga
// but is driven by an OTCNegotiation snapshot (qty/strike/premium/
// settlement) rather than the parent OTCOffer's posted terms — the two
// can diverge after counter-offers in the parallel-chains model.
//
// Safety guarantees enforced (the user's "cannot sell what you don't
// have / cannot buy if you don't have money" invariant):
//
//   - Step 1 reserve_and_contract: ReserveForOTCContract on the
//     seller's holding atomically — if the seller no longer has the
//     shares, the entire saga aborts and the contract row is deleted
//     in the Backward path.
//   - Step 2 reserve_premium: ReserveFunds on the buyer's account
//     atomically — if the buyer's balance has dropped below the
//     premium, the saga aborts and the seller's share reservation
//     is released.
//   - Step 3 settle_premium_buyer: PartialSettleReservation only
//     succeeds against an existing reservation; can't double-charge.
//   - Step 4 credit_premium_seller: idempotent CreditAccount.
//
// Failure of any step triggers compensation in reverse order. The
// caller (OTCNegotiationService) is responsible for marking the
// negotiation's status (typically to "failed") when this returns an
// error so the front-end sees a coherent state.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"gorm.io/gorm"

	kafkamsg "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// MintFromNegotiationInput drives MintContractFromAcceptedNegotiation.
type MintFromNegotiationInput struct {
	Parent             *model.OTCOffer
	Negotiation        *model.OTCNegotiation
	AcceptorOwnerType  model.OwnerType
	AcceptorOwnerID    *uint64
	AcceptorAccountID  uint64
	ActorPrincipalType string
	ActorPrincipalID   uint64
	// OnBehalfOfFundID, when non-zero, tags the minted contract so that on
	// exercise the acquired shares land in fund_holdings. The fund manager
	// enforcement and account-ID match are verified by the caller before
	// this input is constructed.
	OnBehalfOfFundID uint64
}

// MintContractFromAcceptedNegotiation runs the contract-formation saga
// against a negotiation that has already been state-flipped to
// "accepted" by OTCNegotiationService.AcceptNegotiation. Returns the
// minted OptionContract on success; the caller is responsible for
// any negotiation-status compensation on error.
func (s *OTCOfferService) MintContractFromAcceptedNegotiation(ctx context.Context, in MintFromNegotiationInput) (*model.OptionContract, error) {
	if s.sagaRepo == nil || s.accounts == nil || s.holdingRes == nil {
		return nil, errOTCSagaDepsNotWired
	}
	parent := in.Parent
	neg := in.Negotiation
	if parent == nil || neg == nil {
		return nil, svcerr.New(codes.Internal, "parent and negotiation are required")
	}
	// Settlement must still be in the future. If the parent has aged
	// out between create and accept, refuse to mint.
	if !neg.SettlementDate.After(time.Now().UTC().Truncate(24 * time.Hour)) {
		return nil, ErrOTCSettlementNotFuture
	}

	// Resolve buyer/seller from parent.Direction. The PARENT POSTER
	// is the side they declared at create (seller for sell_initiated,
	// buyer for buy_initiated); the BIDDER (chain opener) takes the
	// opposite side; the ACCEPTOR is whoever ran AcceptNegotiation —
	// could be either the bidder OR the parent poster.
	posterOwnerType := parent.InitiatorOwnerType
	posterOwnerID := parent.InitiatorOwnerID
	posterAccountID := parent.InitiatorAccountID
	bidderOwnerType := neg.BidderOwnerType
	bidderOwnerID := neg.BidderOwnerID
	bidderAccountID := neg.BidderAccountID

	var (
		buyerOwnerType, sellerOwnerType model.OwnerType
		buyerOwnerID, sellerOwnerID     *uint64
		buyerAccountID, sellerAccountID uint64
	)
	if parent.Direction == model.OTCDirectionSellInitiated {
		// Poster is selling; bidder is buying.
		sellerOwnerType, sellerOwnerID, sellerAccountID = posterOwnerType, posterOwnerID, posterAccountID
		buyerOwnerType, buyerOwnerID, buyerAccountID = bidderOwnerType, bidderOwnerID, bidderAccountID
	} else {
		// Poster is buying; bidder is selling.
		buyerOwnerType, buyerOwnerID, buyerAccountID = posterOwnerType, posterOwnerID, posterAccountID
		sellerOwnerType, sellerOwnerID, sellerAccountID = bidderOwnerType, bidderOwnerID, bidderAccountID
	}
	// The acceptor's account overrides whichever side they're on. The
	// accept TX already verified the acceptor is one of the two
	// parties; here we just bind the acceptor's chosen account to
	// their side.
	if ownerMatches(buyerOwnerType, buyerOwnerID, in.AcceptorOwnerType, in.AcceptorOwnerID) {
		buyerAccountID = in.AcceptorAccountID
	} else {
		sellerAccountID = in.AcceptorAccountID
	}
	if buyerAccountID == 0 || sellerAccountID == 0 {
		return nil, ErrOTCAccountsNotBound
	}
	// A fund can only buy: what is sold here are the shares of the bank.
	if in.OnBehalfOfFundID != 0 && buyerAccountID != in.AcceptorAccountID {
		return nil, ErrOTCFundOnlyBuys
	}

	// The offer and the bids show the terms in the currency of the stock, so the contract
	// is in that currency, whichever accounts the two parties use.
	currency, err := s.stockCurrency(parent.StockID)
	if err != nil {
		return nil, err
	}

	sagaID := uuid.NewString()

	var onBehalfFundPtr *uint64
	if in.OnBehalfOfFundID != 0 {
		fid := in.OnBehalfOfFundID
		onBehalfFundPtr = &fid
	}

	var negotiationID *uint64
	if neg.ID != 0 {
		negotiationID = &neg.ID
	}
	parentOfferID := parent.ID
	contract := &model.OptionContract{
		OfferID:          &parentOfferID,
		NegotiationID:    negotiationID,
		BuyerOwnerType:   buyerOwnerType,
		BuyerOwnerID:     buyerOwnerID,
		SellerOwnerType:  sellerOwnerType,
		SellerOwnerID:    sellerOwnerID,
		StockID:          parent.StockID,
		Ticker:           parent.Ticker,
		Quantity:         neg.Quantity,
		StrikePrice:      neg.StrikePrice,
		PremiumPaid:      neg.Premium,
		PremiumCurrency:  currency,
		StrikeCurrency:   currency,
		SettlementDate:   neg.SettlementDate,
		Status:           model.OptionContractStatusPending,
		SagaID:           sagaID,
		PremiumPaidAt:    time.Now().UTC(),
		BuyerAccountID:   buyerAccountID,
		SellerAccountID:  sellerAccountID,
		OnBehalfOfFundID: onBehalfFundPtr, // E2: nil for personal, non-nil for fund
	}

	sg, state, err := s.buildAcceptSaga(ctx, sagaID, contract)
	if err != nil {
		return nil, err
	}
	err = sg.Execute(ctx, state)
	if errors.Is(err, saga.ErrInterrupted) && contract.ID != 0 {
		log.Printf("WARN: contract %d is not finished: %v", contract.ID, err)
		return contract, nil // still PENDING; FinishAccepts goes on
	}
	if err != nil {
		return nil, err
	}
	s.announceContract(ctx, contract)
	return contract, nil
}

// activateContract is the last step of an accept. In one transaction the contract becomes
// ACTIVE, the event is queued and the rest of the listing is offered again.
func (s *OTCOfferService) activateContract(contract *model.OptionContract) error {
	active, err := s.contracts.Change(contract.ID, func(tx *gorm.DB, c *model.OptionContract) error {
		if c.Status != model.OptionContractStatusPending {
			return nil // a repeat
		}
		c.Status = model.OptionContractStatusActive
		if c.OfferID == nil {
			return nil
		}
		if s.outbox != nil {
			data, err := json.Marshal(contractCreated(c))
			if err != nil {
				return err
			}
			if err := s.outbox.Enqueue(tx, kafkamsg.TopicOTCContractCreated, data, c.SagaID); err != nil {
				return err
			}
		}
		parent, err := repository.NewOTCOfferRepository(tx).LockByIDTx(tx, *c.OfferID)
		if err != nil {
			return err
		}
		return relistRemainder(tx, parent, c.Quantity)
	})
	if err != nil {
		return err
	}
	*contract = *active
	return nil
}

func contractCreated(c *model.OptionContract) kafkamsg.OTCContractCreatedMessage {
	return kafkamsg.OTCContractCreatedMessage{
		MessageID:      uuid.NewString(),
		OccurredAt:     time.Now().UTC().Format(time.RFC3339),
		ContractID:     c.ID,
		OfferID:        *c.OfferID,
		Buyer:          kafkamsg.OTCParty{OwnerType: string(c.BuyerOwnerType), OwnerID: c.BuyerOwnerID},
		Seller:         kafkamsg.OTCParty{OwnerType: string(c.SellerOwnerType), OwnerID: c.SellerOwnerID},
		Quantity:       c.Quantity.String(),
		StrikePrice:    c.StrikePrice.String(),
		PremiumPaid:    c.PremiumPaid.String(),
		SettlementDate: c.SettlementDate.Format("2006-01-02"),
		PremiumPaidAt:  c.PremiumPaidAt.Format(time.RFC3339),
	}
}

// announceContract tells both parties about a new contract. Best-effort.
func (s *OTCOfferService) announceContract(ctx context.Context, c *model.OptionContract) {
	if s.outbox == nil && s.producer != nil && c.OfferID != nil {
		if data, err := json.Marshal(contractCreated(c)); err == nil {
			_ = s.producer.PublishRaw(ctx, kafkamsg.TopicOTCContractCreated, data)
		}
	}
	data := map[string]string{
		"ticker":       c.Ticker,
		"quantity":     c.Quantity.String(),
		"strike_price": c.StrikePrice.String(),
		"premium_paid": c.PremiumPaid.String(),
	}
	s.notifyOTCParty(ctx, kafkamsg.OTCParty{OwnerType: string(c.BuyerOwnerType), OwnerID: c.BuyerOwnerID}, "OTC_CONTRACT_CREATED", "otc_contract", c.ID, data)
	s.notifyOTCParty(ctx, kafkamsg.OTCParty{OwnerType: string(c.SellerOwnerType), OwnerID: c.SellerOwnerID}, "OTC_CONTRACT_CREATED", "otc_contract", c.ID, data)
}

// relistRemainder offers again what an accept did not take. The accepted chain consumed the
// whole listing, but the contract only took `accepted` units, so the rest becomes a new open
// listing with its own chains. Nothing happens when everything was taken, or when the listing
// belongs to another bank, which offers its own shares again.
func relistRemainder(tx *gorm.DB, parent *model.OTCOffer, accepted decimal.Decimal) error {
	remainder := parent.Quantity.Sub(accepted)
	if !parent.Local || !remainder.IsPositive() {
		return nil
	}
	fresh := freshListing(parent, remainder)
	// The seller may have posted a new listing for the stock already. Then the rest stays
	// unlisted, and the contract is formed all the same.
	err := tx.Transaction(func(tx *gorm.DB) error {
		if err := repository.NewOTCOfferRepository(tx).Create(fresh); err != nil {
			return err
		}
		return repository.NewOTCOfferRevisionRepository(tx).Append(&model.OTCOfferRevision{
			OfferID:                 fresh.ID,
			RevisionNumber:          1,
			Quantity:                fresh.Quantity,
			ModifiedByPrincipalType: fresh.LastModifiedByPrincipalType,
			ModifiedByPrincipalID:   fresh.LastModifiedByPrincipalID,
			Action:                  model.OTCActionCreate,
		})
	})
	if repository.IsUniqueViolation(err) {
		log.Printf("WARN: the rest of listing %d (%s %s) is not offered again: %v", parent.ID, remainder, parent.Ticker, err)
		return nil
	}
	return err
}

func freshListing(parent *model.OTCOffer, remainder decimal.Decimal) *model.OTCOffer {
	return &model.OTCOffer{
		InitiatorOwnerType:          parent.InitiatorOwnerType,
		InitiatorOwnerID:            parent.InitiatorOwnerID,
		CounterpartyOwnerType:       parent.CounterpartyOwnerType,
		CounterpartyOwnerID:         parent.CounterpartyOwnerID,
		Direction:                   parent.Direction,
		StockID:                     parent.StockID,
		Ticker:                      parent.Ticker,
		Quantity:                    remainder,
		Status:                      model.OTCOfferStatusPending,
		LastModifiedByPrincipalType: parent.LastModifiedByPrincipalType,
		LastModifiedByPrincipalID:   parent.LastModifiedByPrincipalID,
		InitiatorAccountID:          parent.InitiatorAccountID,
		ActingEmployeeID:            parent.ActingEmployeeID,
		Public:                      parent.Public,
		Private:                     parent.Private,
		PrivateToBankCode:           parent.PrivateToBankCode,
	}
}
