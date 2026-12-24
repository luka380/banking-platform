package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc"

	accountpb "github.com/exbanka/contract/accountpb"
	contractsitx "github.com/exbanka/contract/sitx"
	stockpb "github.com/exbanka/contract/stockpb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

type sellerAccounts struct{ err error }

func (s *sellerAccounts) GetAccountByNumber(context.Context, *accountpb.GetAccountByNumberRequest, ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	return nil, errors.New("not used")
}

func (s *sellerAccounts) ListAccountsByClient(_ context.Context, in *accountpb.ListAccountsByClientRequest, _ ...grpc.CallOption) (*accountpb.ListAccountsResponse, error) {
	if in.GetClientId() != 7 {
		return nil, errors.New("accounts of the wrong owner")
	}
	return &accountpb.ListAccountsResponse{Accounts: []*accountpb.AccountResponse{
		{Id: 1, CurrencyCode: "RSD", Status: "active"},
		{Id: 2, CurrencyCode: "USD", Status: "inactive"},
		{Id: 3, CurrencyCode: "USD", Status: "active"},
	}}, s.err
}

// The premium and the strike price that a buyer at another bank pays are gains of our
// seller. Both are recorded once, with the account from which the tax is taken.
func TestPeerOTC_GainsOfTheSeller(t *testing.T) {
	h, db, _, _ := newPeerOtcHandler(t)
	if err := db.AutoMigrate(&model.CapitalGain{}); err != nil {
		t.Fatal(err)
	}
	accounts := &sellerAccounts{}
	h.SetHoldingReserver(&fakeReserver{})
	h.WithCapitalGain(repository.NewCapitalGainRepository(db), accounts)

	usd := func(amount int64) contractsitx.MonetaryValue {
		return contractsitx.MonetaryValue{Amount: contractsitx.DecimalNumber{Decimal: decimal.NewFromInt(amount)}, Currency: "USD"}
	}
	buyer := &stockpb.PeerForeignBankId{RoutingNumber: 222, Id: "client-99"}
	seller := &stockpb.PeerForeignBankId{RoutingNumber: 111, Id: "client-7"}
	negotiation, err := h.CreateNegotiation(context.Background(), &stockpb.CreateNegotiationRequest{
		PeerBankCode: "222", BuyerId: buyer, SellerId: seller,
		Offer: &stockpb.PeerOtcOffer{Ticker: "AAPL", Amount: 5, PricePerStock: "100", Currency: "USD", Premium: "40", PremiumCurrency: "USD", SettlementDate: "2099-12-31"},
	})
	if err != nil {
		t.Fatal(err)
	}
	option, _ := json.Marshal(contractsitx.OptionDescription{
		NegotiationID: contractsitx.ForeignBankId{RoutingNumber: 111, ID: negotiation.GetNegotiationId().GetId()},
		Stock:         contractsitx.StockDescription{Ticker: "AAPL"},
		PricePerUnit:  usd(100), SettlementDate: "2099-12-31", Amount: 5,
	})
	record := func(intent, tx string) error {
		_, err := h.RecordOptionContract(context.Background(), &stockpb.RecordOptionContractRequest{
			CrossbankTxId: tx, Intent: intent, Direction: contractsitx.DirectionDebit,
			BuyerId: buyer, SellerId: seller, OptionDescriptionJson: string(option),
		})
		return err
	}
	for _, step := range []struct {
		intent, tx, security string
		total                int64
	}{{"accept", "tx-accept", "option", 40}, {"exercise", "tx-exercise", "stock", 500}} {
		accounts.err = errors.New("account-service is down")
		if err := record(step.intent, step.tx); err == nil {
			t.Fatalf("%s: without the account the message must be repeated", step.intent)
		}
		accounts.err = nil
		for range 2 {
			if err := record(step.intent, step.tx); err != nil {
				t.Fatalf("%s: %v", step.intent, err)
			}
		}
		var gains []model.CapitalGain
		if err := db.Where("security_type = ?", step.security).Find(&gains).Error; err != nil {
			t.Fatal(err)
		}
		if len(gains) != 1 || gains[0].OwnerID == nil || *gains[0].OwnerID != 7 || gains[0].AccountID != 3 ||
			gains[0].Currency != "USD" || !gains[0].TotalGain.Equal(decimal.NewFromInt(step.total)) {
			t.Errorf("%s: gains %+v", step.intent, gains)
		}
	}
}
