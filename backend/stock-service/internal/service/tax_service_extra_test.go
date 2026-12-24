package service

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/exbanka/stock-service/internal/model"
)

// TestTaxService_GetUserGainsAndTax exercises the rich portfolio summary
// endpoint over multiple gain windows + per-currency conversion paths.
func TestTaxService_GetUserGainsAndTax_HappyPath(t *testing.T) {
	svc, mocks := buildTaxService()
	now := time.Now()
	uid := uint64(42)

	// Record three gains, all in the current month → land in monthly,
	// yearly, and lifetime queries.
	for i, ccy := range []string{"RSD", "USD", "RSD"} {
		_ = mocks.capitalGainRepo.Create(&model.CapitalGain{
			OwnerType: model.OwnerClient, OwnerID: &uid,
			SecurityType: "stock", Ticker: "AAA",
			Quantity:         1,
			BuyPricePerUnit:  decimal.NewFromInt(100),
			SellPricePerUnit: decimal.NewFromInt(150),
			TotalGain:        decimal.NewFromInt(50),
			Currency:         ccy,
			AccountID:        uint64(100 + i),
			TaxYear:          now.Year(),
			TaxMonth:         int(now.Month()),
		})
	}
	mocks.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(100))
	got, err := svc.GetUserGainsAndTax(model.OwnerClient, &uid)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got.RealizedGainThisMonthRSD.IsZero() {
		t.Errorf("expected non-zero monthly gain")
	}
	if got.RealizedGainThisYearRSD.IsZero() {
		t.Errorf("expected non-zero yearly gain")
	}
	if got.RealizedGainLifetimeRSD.IsZero() {
		t.Errorf("expected non-zero lifetime gain")
	}
	if got.ClosedTradesThisYear == 0 {
		t.Errorf("expected closed trade count > 0")
	}
}

// sumGainsInRSD: pure unit test of the conversion fallback.
func TestTaxService_SumGainsInRSD_NoConversion(t *testing.T) {
	svc, _ := buildTaxService()
	got := svc.sumGainsInRSD([]AccountGainSummary{
		{AccountID: 1, Currency: "RSD", TotalGain: decimal.NewFromInt(100)},
		{AccountID: 2, Currency: "RSD", TotalGain: decimal.NewFromInt(50)},
	})
	if !got.Equal(decimal.NewFromInt(150)) {
		t.Errorf("got %s want 150", got)
	}
}

func TestTaxService_SumGainsInRSD_WithConversion(t *testing.T) {
	svc, mocks := buildTaxService()
	mocks.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(100)) // 1 USD = 100 RSD
	got := svc.sumGainsInRSD([]AccountGainSummary{
		{AccountID: 1, Currency: "USD", TotalGain: decimal.NewFromInt(2)},
	})
	// 2 USD * 100 RSD/USD = 200 RSD
	if !got.Equal(decimal.NewFromInt(200)) {
		t.Errorf("got %s want 200", got)
	}
}

// Only the profit since the last collection is owed. A loss never makes a debt negative.
func TestTaxService_UnpaidTax_AfterACollection(t *testing.T) {
	svc, mocks := buildTaxService()
	mocks.accountClient.addAccount(1, "USER-RSD")
	now := time.Now()
	gain := func(amount int64) {
		if err := mocks.capitalGainRepo.Create(&model.CapitalGain{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "stock", Ticker: "AAPL",
			Quantity: 1, TotalGain: decimal.NewFromInt(amount), Currency: "RSD", AccountID: 1, TaxYear: now.Year(), TaxMonth: int(now.Month())}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, wantPaid, wantOwed int64) {
		t.Helper()
		paid, owed, err := svc.GetUserTaxSummary(model.OwnerClient, ptrU64(42))
		if err != nil {
			t.Fatal(err)
		}
		all, err := svc.GetUserGainsAndTax(model.OwnerClient, ptrU64(42))
		if err != nil {
			t.Fatal(err)
		}
		if !paid.Equal(decimal.NewFromInt(wantPaid)) || !owed.Equal(decimal.NewFromInt(wantOwed)) {
			t.Errorf("%s: paid %s and owes %s, want %d and %d", step, paid, owed, wantPaid, wantOwed)
		}
		if !all.TaxPaidThisYearRSD.Equal(paid) || !all.TaxUnpaidThisMonthRSD.Equal(owed) || !all.TaxUnpaidTotalRSD.Equal(owed) {
			t.Errorf("%s: the portfolio says %+v", step, all)
		}
	}
	gain(1000)
	check("profit", 0, 150)
	if _, _, failed, err := svc.CollectTax(now.Year(), int(now.Month())); err != nil || failed != 0 {
		t.Fatalf("collect: %d failed, %v", failed, err)
	}
	check("collected", 150, 0)
	gain(-500)
	check("loss", 150, 0)
	gain(700)
	check("profit again", 150, 30)
}

func TestTaxService_UnpaidTax_LossesAreSkipped(t *testing.T) {
	svc, _ := buildTaxService()
	got := svc.unpaidTax([]AccountGainSummary{
		{AccountID: 1, Currency: "RSD", TotalGain: decimal.NewFromInt(-500)},
		{AccountID: 2, Currency: "RSD", TotalGain: decimal.Zero},
		{AccountID: 3, Currency: "RSD", TotalGain: decimal.NewFromInt(100)},
	})
	if !got.Equal(decimal.NewFromInt(15)) {
		t.Errorf("got %s, want 15", got)
	}
}

func TestTaxService_ListUserTaxCollections_Empty(t *testing.T) {
	svc, _ := buildTaxService()
	uid := uint64(42)
	rows, err := svc.ListUserTaxCollections(model.OwnerClient, &uid)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("expected empty, got %d", len(rows))
	}
}

// TestTaxService_WithDB exercises the gorm handle wiring helper.
func TestTaxService_WithDB(t *testing.T) {
	svc, _ := buildTaxService()
	out := svc.WithDB(nil)
	if out == nil {
		t.Fatal("expected non-nil")
	}
}

func TestTaxService_ListUserTaxCollections_HasRows(t *testing.T) {
	svc, mocks := buildTaxService()
	uid := uint64(42)
	_ = mocks.taxCollectionRepo.Create(&model.TaxCollection{
		OwnerType: model.OwnerClient, OwnerID: &uid,
		Year: 2026, Month: 5, AccountID: 1, Currency: "RSD",
		TaxAmountRSD: decimal.NewFromInt(15),
	})
	rows, err := svc.ListUserTaxCollections(model.OwnerClient, &uid)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 {
		t.Errorf("got %d", len(rows))
	}
}

func TestTaxService_GetUserGainsAndTax_LossIsConverted(t *testing.T) {
	svc, mocks := buildTaxService()
	now, uid := time.Now(), uint64(42)
	if err := mocks.capitalGainRepo.Create(&model.CapitalGain{
		OwnerType: model.OwnerClient, OwnerID: &uid, SecurityType: "stock", Ticker: "AAA", Quantity: 1,
		TotalGain: decimal.NewFromInt(-4), Currency: "USD", AccountID: 100,
		TaxYear: now.Year(), TaxMonth: int(now.Month()),
	}); err != nil {
		t.Fatal(err)
	}
	mocks.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(100))
	got, err := svc.GetUserGainsAndTax(model.OwnerClient, &uid)
	if err != nil {
		t.Fatal(err)
	}
	if want := decimal.NewFromInt(-400); !got.RealizedGainLifetimeRSD.Equal(want) {
		t.Errorf("a loss of 4 USD is %s RSD, got %s", want, got.RealizedGainLifetimeRSD)
	}
}
