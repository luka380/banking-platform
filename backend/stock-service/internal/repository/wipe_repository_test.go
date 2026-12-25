package repository_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// setupWipeTestDB opens a fresh in-memory SQLite DB and auto-migrates all
// stock-service models in FK-safe order.
func setupWipeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)

	// Migrate parents before children.
	require.NoError(t, db.AutoMigrate(
		&model.StockExchange{},
		&model.Stock{},
		&model.FuturesContract{},
		&model.ForexPair{},
		&model.Listing{},
		&model.ListingDailyPriceInfo{},
		&model.Option{},
		&model.Order{},
		&model.Holding{},
		&model.OrderTransaction{},
		&model.CapitalGain{},
		&model.TaxCollection{},
		&model.HoldingReservation{},
		&model.FundHolding{},
		&model.PriceAlert{},
		&model.WatchlistItem{},
		&model.RecurringOrder{},
		&model.OTCOffer{},
		&model.OTCNegotiation{},
		&model.OptionContract{},
		&model.FundContribution{},
		&model.OptionExercise{},
		&model.SystemSetting{},
	))
	return db
}

func TestWipeAll_DeletesAllStockAndTradingState(t *testing.T) {
	db := setupWipeTestDB(t)

	// ---- seed one row in every wiped table ---------------------------------

	// 1. StockExchange (root)
	exch := model.StockExchange{
		Name:      "Test Exchange",
		Acronym:   "TST",
		MICCode:   "TTST",
		Polity:    "Testland",
		Currency:  "USD",
		TimeZone:  "UTC",
		OpenTime:  "09:30",
		CloseTime: "16:00",
	}
	require.NoError(t, db.Create(&exch).Error)

	// 2. Stock (child of StockExchange)
	stock := model.Stock{
		Ticker:     "TSTK",
		Name:       "Test Stock",
		ExchangeID: exch.ID,
	}
	require.NoError(t, db.Create(&stock).Error)

	// 3. FuturesContract (child of StockExchange)
	future := model.FuturesContract{
		Ticker:         "TFC1",
		Name:           "Test Futures",
		ContractSize:   100,
		ContractUnit:   "barrels",
		SettlementDate: time.Now().Add(30 * 24 * time.Hour),
		ExchangeID:     exch.ID,
	}
	require.NoError(t, db.Create(&future).Error)

	// 4. ForexPair (child of StockExchange)
	forex := model.ForexPair{
		Ticker:        "EUR/USD",
		Name:          "Euro / US Dollar",
		BaseCurrency:  "EUR",
		QuoteCurrency: "USD",
		ExchangeRate:  decimal.NewFromFloat(1.08),
		ExchangeID:    exch.ID,
	}
	require.NoError(t, db.Create(&forex).Error)

	// 5. Listing (child of StockExchange, references security by ID/type)
	listing := model.Listing{
		SecurityID:   stock.ID,
		SecurityType: "stock",
		ExchangeID:   exch.ID,
		Price:        decimal.NewFromFloat(100),
	}
	require.NoError(t, db.Create(&listing).Error)

	// 5b. ListingDailyPriceInfo (child of Listing) — regression: this table
	// was missing from the wipe list and its FK to listings caused the
	// switch-source flow to fail with SQLSTATE 23503.
	priceInfo := model.ListingDailyPriceInfo{
		ListingID: listing.ID,
		Date:      time.Now(),
		Price:     decimal.NewFromFloat(100),
		High:      decimal.NewFromFloat(101),
		Low:       decimal.NewFromFloat(99),
		Change:    decimal.NewFromFloat(1),
		Volume:    1000,
	}
	require.NoError(t, db.Create(&priceInfo).Error)

	// 6. Option (child of Stock)
	opt := model.Option{
		Ticker:         "TSTK240101C00100000",
		Name:           "Test Option",
		StockID:        stock.ID,
		OptionType:     "call",
		StrikePrice:    decimal.NewFromFloat(100),
		Premium:        decimal.NewFromFloat(5),
		SettlementDate: time.Now().Add(30 * 24 * time.Hour),
	}
	require.NoError(t, db.Create(&opt).Error)

	// 7. Order (child of Listing)
	wipeUID := uint64(1)
	order := model.Order{
		OwnerType:         model.OwnerClient,
		OwnerID:           &wipeUID,
		ListingID:         listing.ID,
		SecurityType:      "stock",
		Ticker:            "TSTK",
		Direction:         "buy",
		OrderType:         "market",
		Quantity:          10,
		ContractSize:      1,
		PricePerUnit:      decimal.NewFromFloat(100),
		ApproximatePrice:  decimal.NewFromFloat(1000),
		RemainingPortions: 10,
		AccountID:         1,
		LastModification:  time.Now(),
	}
	require.NoError(t, db.Create(&order).Error)

	// 8. Holding (independent)
	holding := model.Holding{
		OwnerType:     model.OwnerClient,
		OwnerID:       &wipeUID,
		UserFirstName: "Test",
		UserLastName:  "User",
		SecurityType:  "stock",
		SecurityID:    stock.ID,
		ListingID:     listing.ID,
		Ticker:        "TSTK",
		Name:          "Test Stock",
		Quantity:      10,
		AveragePrice:  decimal.NewFromFloat(100),
		AccountID:     1,
	}
	require.NoError(t, db.Create(&holding).Error)

	// 9. OrderTransaction (child of Order)
	orderTx := model.OrderTransaction{
		OrderID:      order.ID,
		Quantity:     10,
		PricePerUnit: decimal.NewFromFloat(100),
		TotalPrice:   decimal.NewFromFloat(1000),
		ExecutedAt:   time.Now(),
	}
	require.NoError(t, db.Create(&orderTx).Error)

	// 10. CapitalGain (independent)
	cg := model.CapitalGain{
		OwnerType:          model.OwnerClient,
		OwnerID:            &wipeUID,
		OrderTransactionID: orderTx.ID,
		SecurityType:       "stock",
		Ticker:             "TSTK",
		Quantity:           10,
		BuyPricePerUnit:    decimal.NewFromFloat(90),
		SellPricePerUnit:   decimal.NewFromFloat(100),
		TotalGain:          decimal.NewFromFloat(100),
		Currency:           "USD",
		AccountID:          1,
		TaxYear:            2026,
		TaxMonth:           4,
	}
	require.NoError(t, db.Create(&cg).Error)

	// 11. TaxCollection (independent)
	tc := model.TaxCollection{
		OwnerType:    model.OwnerClient,
		OwnerID:      &wipeUID,
		Year:         2026,
		Month:        4,
		AccountID:    1,
		Currency:     "USD",
		TotalGain:    decimal.NewFromFloat(100),
		TaxAmount:    decimal.NewFromFloat(15),
		TaxAmountRSD: decimal.NewFromFloat(1800),
		CollectedAt:  time.Now(),
	}
	require.NoError(t, db.Create(&tc).Error)

	// ---- run WipeAll -------------------------------------------------------
	fundHolding := model.FundHolding{FundID: 3, SecurityType: "stock", SecurityID: stock.ID, Quantity: 1}
	require.NoError(t, db.Create(&fundHolding).Error)
	contract := model.OptionContract{
		BuyerOwnerType: model.OwnerBank, SellerOwnerType: model.OwnerClient, SellerOwnerID: &wipeUID, StockID: stock.ID,
		Quantity: decimal.NewFromInt(1), Status: model.OptionContractStatusActive, SettlementDate: time.Now().AddDate(0, 1, 0),
	}
	require.NoError(t, db.Create(&contract).Error)
	reservation := model.HoldingReservation{HoldingID: holding.ID, OTCContractID: &contract.ID, Quantity: 1, Status: model.HoldingReservationStatusActive}
	require.NoError(t, db.Create(&reservation).Error)
	day := 1
	recurring := model.RecurringOrder{
		OwnerType: model.OwnerBank, ListingID: listing.ID, Side: "buy", Quantity: 1, AccountID: 1, Interval: model.RecurrenceMonthly,
		DayOfMonth: &day, StartDate: time.Now(), NextRun: time.Now(), Status: model.RecurringOrderStatusActive,
	}
	require.NoError(t, db.Create(&recurring).Error)

	// An open order holds money in account-service, so nothing is deleted.
	wipe := repository.NewWipeRepository(db)
	require.ErrorIs(t, wipe.WipeAll("generated"), repository.ErrTradesUnfinished)
	require.NoError(t, wipe.CanWipe())
	require.NoError(t, db.First(&model.Holding{}, holding.ID).Error)
	require.NoError(t, db.Exec("UPDATE orders SET status = 'cancelled', is_done = true, release_pending = true").Error)
	require.ErrorIs(t, wipe.WipeAll("generated"), repository.ErrTradesUnfinished)
	require.NoError(t, db.Exec("UPDATE orders SET release_pending = false").Error)

	contribution := model.FundContribution{FundID: 3, OwnerType: model.OwnerBank, Direction: "redeem", Status: model.FundContributionStatusPending}
	require.NoError(t, db.Create(&contribution).Error)
	require.ErrorIs(t, wipe.CanWipe(), repository.ErrTradesUnfinished)
	require.ErrorIs(t, wipe.WipeAll("generated"), repository.ErrTradesUnfinished)
	require.NoError(t, db.Model(&contribution).Update("status", model.FundContributionStatusCompleted).Error)

	// The new source is stored together with the deletions, not before and not after them.
	settings := repository.NewSystemSettingRepository(db)
	source := func() string {
		active, err := settings.Get(repository.SettingActiveSource)
		require.NoError(t, err)
		planned, err := settings.Get(repository.SettingSourceSwitch)
		require.NoError(t, err)
		return active + "/" + planned
	}
	require.NoError(t, settings.Set(repository.SettingActiveSource, "external"))
	require.NoError(t, settings.Set(repository.SettingSourceSwitch, "generated"))
	require.NoError(t, db.Model(&contribution).Update("status", model.FundContributionStatusPending).Error)
	require.ErrorIs(t, wipe.WipeAll("generated"), repository.ErrTradesUnfinished)
	require.Equal(t, "external/generated", source())
	require.NoError(t, db.Model(&contribution).Update("status", model.FundContributionStatusCompleted).Error)

	require.NoError(t, wipe.WipeAll("generated"))
	require.Equal(t, "generated/", source())
	require.NoError(t, db.First(&contract, contract.ID).Error)
	require.Equal(t, model.OptionContractStatusExpired, contract.Status)
	require.NoError(t, db.First(&recurring, recurring.ID).Error)
	require.Equal(t, model.RecurringOrderStatusCancelled, recurring.Status)

	// ---- verify every table is empty --------------------------------------
	tables := []string{
		"stock_exchanges",
		"stocks",
		"listings",
		"listing_daily_price_infos",
		"options",
		"futures_contracts",
		"forex_pairs",
		"orders",
		"holdings",
		"order_transactions",
		"capital_gains",
		"tax_collections",
		"fund_holdings",
		"holding_reservations",
	}
	for _, tbl := range tables {
		var n int64
		require.NoError(t, db.Table(tbl).Count(&n).Error)
		require.Equal(t, int64(0), n, "table %s should be empty after wipe", tbl)
	}
}

// Contracts and negotiations with another bank have their own words for the same states.
func TestWipeAll_ContractsWithAnotherBank(t *testing.T) {
	model.SetOwnRouting("111")
	debit, credit, native := "DEBIT", "CREDIT", 0
	next := func() *string { native++; id := strconv.Itoa(native); return &id }
	contract := func(t *testing.T, db *gorm.DB, status string, direction *string, reserved bool) *model.OptionContract {
		t.Helper()
		c := &model.OptionContract{RoutingNumber: 222, NativeID: next(), BuyerOwnerType: model.OwnerBank, SellerOwnerType: model.OwnerBank, Quantity: decimal.NewFromInt(1),
			Status: status, SettlementDate: time.Now().AddDate(0, 1, 0), RemoteDirection: direction}
		require.NoError(t, db.Create(c).Error)
		if reserved {
			require.NoError(t, db.Create(&model.HoldingReservation{HoldingID: 1, PeerOptionContractID: &c.ID, Quantity: 1, Status: model.HoldingReservationStatusActive}).Error)
		}
		return c
	}
	status := func(t *testing.T, db *gorm.DB, row any, id uint64) (s string) {
		t.Helper()
		require.NoError(t, db.Model(row).Where("id = ?", id).Pluck("status", &s).Error)
		return s
	}

	t.Run("an active one ends with the shares, one with shares of the other bank stays", func(t *testing.T) {
		db := setupWipeTestDB(t)
		sold, bought := contract(t, db, "active", &debit, true), contract(t, db, "active", &credit, false)
		require.NoError(t, repository.NewWipeRepository(db).WipeAll("generated"))
		require.Equal(t, "expired", status(t, db, &model.OptionContract{}, sold.ID))
		require.Equal(t, "active", status(t, db, &model.OptionContract{}, bought.ID))
	})
	for _, direction := range []*string{&debit, &credit} {
		t.Run("an exercise under way stops the switch: "+*direction, func(t *testing.T) {
			db := setupWipeTestDB(t)
			c := contract(t, db, "exercising", direction, direction == &debit)
			wipe := repository.NewWipeRepository(db)
			require.ErrorIs(t, wipe.CanWipe(), repository.ErrTradesUnfinished)
			require.ErrorIs(t, wipe.WipeAll("generated"), repository.ErrTradesUnfinished)
			require.Equal(t, "exercising", status(t, db, &model.OptionContract{}, c.ID))
		})
	}

	chain := func(t *testing.T, db *gorm.DB, state string, seller int64, accepting bool) *model.OTCNegotiation {
		t.Helper()
		id := *next()
		n := &model.OTCNegotiation{RoutingNumber: 222, NativeID: &id, BidderOwnerType: model.OwnerBank, Status: state, RemoteSellerRouting: &seller, RemoteAcceptOpen: accepting}
		require.NoError(t, db.Create(n).Error)
		return n
	}
	t.Run("a bid on our shares ends", func(t *testing.T) {
		db := setupWipeTestDB(t)
		ours, theirs := chain(t, db, "ongoing", 111, false), chain(t, db, "ongoing", 222, false)
		require.NoError(t, repository.NewWipeRepository(db).WipeAll("generated"))
		require.Equal(t, "cancelled", status(t, db, &model.OTCNegotiation{}, ours.ID))
		require.Equal(t, "ongoing", status(t, db, &model.OTCNegotiation{}, theirs.ID))
	})
	t.Run("an accept without its contract stops the switch", func(t *testing.T) {
		db := setupWipeTestDB(t)
		n := chain(t, db, "accepted", 111, true)
		wipe := repository.NewWipeRepository(db)
		require.ErrorIs(t, wipe.CanWipe(), repository.ErrTradesUnfinished)
		c := contract(t, db, "active", &debit, true)
		require.NoError(t, db.Model(c).UpdateColumns(map[string]any{"remote_negotiation_native_id": *n.NativeID, "remote_negotiation_routing": 111}).Error)
		require.NoError(t, wipe.CanWipe())
	})
}

// Shares that a seller has sold in a contract with another bank cannot be offered again.
func TestSumActiveQuantityForSeller_ContractsWithAnotherBank(t *testing.T) {
	db := setupWipeTestDB(t)
	offers, client := repository.NewOTCOfferRepository(db), uint64(5)
	for i, owner := range []*uint64{&client, nil} {
		ownerType := model.OwnerClient
		if owner == nil {
			ownerType = model.OwnerBank
		}
		holding := model.Holding{OwnerType: ownerType, OwnerID: owner, SecurityType: "stock", SecurityID: 7, Ticker: "TSTK", Quantity: 10, AccountID: 1}
		require.NoError(t, db.Create(&holding).Error)
		ended, sold := uint64(10*i+1), uint64(10*i+2)
		require.NoError(t, db.Create(&model.HoldingReservation{HoldingID: holding.ID, PeerOptionContractID: &ended, Quantity: 5, Status: model.HoldingReservationStatusSettled}).Error)
		require.NoError(t, db.Create(&model.HoldingReservation{HoldingID: holding.ID, PeerOptionContractID: &sold, Quantity: 3, Status: model.HoldingReservationStatusActive}).Error)
		sum, err := offers.SumActiveQuantityForSeller(ownerType, owner, 7)
		require.NoError(t, err)
		require.Equal(t, "3", sum.String())
		sum, err = offers.SumActiveQuantityForSeller(ownerType, owner, 8)
		require.NoError(t, err)
		require.True(t, sum.IsZero())
	}
}
