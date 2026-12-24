//go:build integration

package workflows

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// book is a second, simple calculation of what everybody must have. Money only moves from
// one place to another, so it cannot appear or disappear here. A place is the number of an
// account, "bank EUR" for all accounts of the bank in a currency, "state", or one outside
// the bank: "market" and "company" (which pays dividends).
type book struct {
	mu     sync.Mutex
	money  map[string]float64
	held   map[string]float64
	gains  map[string]float64 // untaxed gain in USD per account
	shares map[*saver]*position
	units  map[*saver]float64 // what a client has in the fund, in RSD
}

type position struct {
	quantity, reserved float64
	average            float64
	account            string // which gets the dividends
}

type saver struct {
	*trader
	id       int
	accounts map[string]string // number by currency
	ids      map[string]uint64
}

func (b *book) move(from, to string, amount float64) {
	b.money[from] -= amount
	b.money[to] += amount
}

// exchange moves money of one currency from an account into another currency. The bank
// takes the first amount and gives the second.
func (b *book) exchange(from, fromCurrency string, gives float64, to, toCurrency string, gets float64) {
	if fromCurrency == toCurrency {
		b.move(from, to, gives)
		return
	}
	b.move(from, "bank "+fromCurrency, gives)
	b.move("bank "+toCurrency, to, gets)
}

func (b *book) buy(p *saver, quantity, price float64, account string) {
	pos := b.shares[p]
	pos.average = (pos.average*pos.quantity + price*quantity) / (pos.quantity + quantity)
	pos.quantity += quantity
	pos.account = account
}

// convert changes a currency with the rates that the bank publishes, always over RSD. Who
// pays an amount pays the higher rate, who gets it gets the lower one.
func convert(t *testing.T, amount float64, from, to string, pays bool) float64 {
	t.Helper()
	if from == to {
		return amount
	}
	if from != "RSD" && to != "RSD" {
		return convert(t, convert(t, amount, from, "RSD", pays), "RSD", to, pays)
	}
	var a, b float64
	row := dbQuery(t, "exchange-db", "exchangedb", fmt.Sprintf("SELECT buy_rate, sell_rate FROM exchange_rates WHERE from_currency = '%s' AND to_currency = '%s'", from, to))
	if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &a, &b); err != nil {
		t.Fatalf("rate %s to %s: %q", from, to, row)
	}
	if pays {
		return amount * math.Max(a, b)
	}
	return amount * math.Min(a, b)
}

// fee adds up the rules for payments and transfers that apply.
func fee(t *testing.T, kind string, amount float64, currency string) (total float64) {
	t.Helper()
	for _, row := range strings.Fields(dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf(
		`SELECT fee_type, fee_value, max_fee FROM transfer_fees WHERE active AND transaction_type IN ('%s', 'all')
		AND currency_code IN ('%s', '') AND min_amount <= %f`, kind, currency, amount))) {
		rule := strings.Split(row, "|")
		one, most := parseAmount(t, rule[1]), parseAmount(t, rule[2])
		if rule[0] == "percentage" {
			one *= amount / 100
		}
		if most > 0 {
			one = min(one, most)
		}
		total += one
	}
	return total
}

// Clients do random things at the same time. In the end every account, hold, share, fee
// and tax must be what the book says, also the accounts of the bank and of the state.
// RECONCILIATION_SEED repeats a run.
func TestReconciliation_NoMoneyAppearsOrDisappears(t *testing.T) {
	needsContainers(t)
	seed := time.Now().UnixNano()
	if s := os.Getenv("RECONCILIATION_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	t.Logf("RECONCILIATION_SEED=%d", seed)
	random := rand.New(rand.NewSource(seed))
	b := ownBank(t)
	admin := &trader{APIClient: b.admin, bank: b}
	collectTaxes := func() float64 {
		answer := admin.call(t, "POST", "/api/v3/tax/collect", nil, 200)
		return parseAmountAny(answer["total_collected_rsd"])
	}

	// A stock nobody has, so that its dividend is for these clients only.
	var stock, listing uint64
	var ticker string
	row := dbQuery(t, "stock-db", "stockdb", `SELECT s.id, l.id, s.ticker FROM stocks s JOIN listings l ON l.security_id = s.id AND l.security_type = 'stock'
		JOIN stock_exchanges e ON e.id = l.exchange_id WHERE e.currency = 'USD' AND l.price BETWEEN 1 AND 2000
		AND NOT EXISTS (SELECT 1 FROM holdings h WHERE h.security_type = 'stock' AND h.security_id = s.id)
		AND NOT EXISTS (SELECT 1 FROM fund_holdings h WHERE h.security_type = 'stock' AND h.security_id = s.id)
		AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.listing_id = l.id AND NOT o.is_done) ORDER BY random() LIMIT 1`)
	if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &stock, &listing, &ticker); err != nil {
		t.Fatalf("every stock in USD has an owner: %q", row)
	}

	people := make([]*saver, 4)
	for i := range people {
		id, _, c, _ := setupActivatedClient(t, b.admin)
		p := &saver{trader: &trader{APIClient: c, bank: b}, id: id, accounts: map[string]string{}, ids: map[string]uint64{}}
		p.ids["RSD"], p.accounts["RSD"] = createClientAccount(t, b.admin, id, "RSD", 1_000_000)
		for _, currency := range []string{"EUR", "USD"} {
			p.ids[currency], p.accounts[currency] = createClientForeignAccount(t, b.admin, id, currency, 100_000)
		}
		people[i] = p
	}
	fund := jsonInt(admin.call(t, "POST", "/api/v3/investment-funds", map[string]interface{}{
		"name": fmt.Sprintf("Reconciliation-%d", seed), "description": "x", "minimum_contribution_rsd": "0"}, 201)["fund"].(map[string]interface{})["id"])
	fundPath := fmt.Sprintf("/api/v3/investment-funds/%d", fund)
	fundAccount := dbQuery(t, "account-db", "accountdb", "SELECT account_number FROM accounts WHERE id = "+
		dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT rsd_account_id FROM investment_funds WHERE id = %d", fund)))

	// What other tests have left must be over: their taxes, and orders that are being filled.
	collectTaxes()
	last, since := "", time.Now()
	eventually(t, 5*time.Minute, func() string {
		if now := dbQuery(t, "account-db", "accountdb", "SELECT max(id) FROM ledger_entries"); now != last {
			last, since = now, time.Now()
		}
		if time.Since(since) < 15*time.Second {
			return "money still moves in the bank"
		}
		return ""
	})

	expected := &book{money: map[string]float64{}, held: map[string]float64{}, gains: map[string]float64{}, shares: map[*saver]*position{}, units: map[*saver]float64{}}
	for currency, balance := range bankBalances(t) {
		if currency == "state" {
			expected.money["state"] = balance
		} else {
			expected.money["bank "+currency] = balance
		}
	}
	expected.money[fundAccount] = 0
	for _, p := range people {
		expected.money[p.accounts["RSD"]], expected.money[p.accounts["EUR"]], expected.money[p.accounts["USD"]] = 1_000_000, 100_000, 100_000
		expected.shares[p] = &position{}
	}
	write := func(fn func(b *book)) {
		expected.mu.Lock()
		defer expected.mu.Unlock()
		fn(expected)
	}

	// --- what a client can do ---

	currencies := []string{"RSD", "EUR", "USD"}
	send := func(kind string, from, to *saver, fromCurrency, toCurrency string, amount float64) {
		path := "/api/v3/me/" + kind + "s"
		created := from.call(t, "POST", path, map[string]interface{}{
			"from_account_number": from.accounts[fromCurrency], "to_account_number": to.accounts[toCurrency], "amount": amount}, 201)
		id := jsonInt(created["id"])
		body := map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, from.APIClient, kind, id)}
		var wg sync.WaitGroup
		for range 3 { // an impatient client
			wg.Go(func() {
				if resp, err := from.POST(fmt.Sprintf("%s/%d/execute", path, id), body); err != nil || resp.StatusCode != 200 {
					t.Errorf("execute %s %d: %v %v", kind, id, resp, err)
				}
			})
		}
		wg.Wait()
		if fromCurrency != toCurrency {
			kind = "transfer" // a converted payment costs the same as a converted transfer
		}
		cost, gets := fee(t, kind, amount, fromCurrency), convert(t, amount, fromCurrency, toCurrency, false)
		write(func(b *book) {
			b.move(from.accounts[fromCurrency], "bank "+fromCurrency, cost)
			b.exchange(from.accounts[fromCurrency], fromCurrency, amount, to.accounts[toCurrency], toCurrency, gets)
		})
	}
	// trade places a market order and books every part of it.
	trade := func(p *saver, direction, currency string, quantity int) {
		order := p.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
			"listing_id": listing, "direction": direction, "order_type": "market", "quantity": quantity, "account_id": p.ids[currency]}, 201)
		path := fmt.Sprintf("/api/v3/me/orders/%d", jsonInt(order["id"]))
		eventually(t, 5*time.Minute, func() string {
			if order = p.call(t, "GET", path, nil, 200); order["is_done"] != true {
				return fmt.Sprintf("the order to %s is not over: %v", direction, order)
			}
			return ""
		})
		account, buys := p.accounts[currency], direction == "buy"
		rate := convert(t, 1, "USD", currency, buys)
		filled, commission := 0.0, parseAmountAny(order["commission"])
		for _, txn := range objects(order["order_transactions"]) {
			price, part := parseAmountAny(txn["price_per_unit"]), parseAmountAny(txn["quantity"])
			filled += part
			write(func(b *book) {
				if buys {
					b.move(account, "market", price*part*rate)
					b.buy(p, part, price, account)
				} else {
					b.move("market", account, price*part*rate)
					b.gains[account] += (price - b.shares[p].average) * part
					b.shares[p].quantity -= part
				}
			})
		}
		write(func(b *book) { b.move(account, "bank "+currency, commission*filled/float64(quantity)*rate) })
	}
	free := func(p *saver) int {
		expected.mu.Lock()
		defer expected.mu.Unlock()
		return int(expected.shares[p].quantity - expected.shares[p].reserved)
	}
	var openOrders []struct {
		p    *saver
		id   int
		hold float64
	}
	var loans []struct {
		p           *saver
		id          int
		installment float64
	}

	_, supervisor, _ := setupSupervisorEmployee(t, b.admin)
	boss := &trader{APIClient: supervisor, bank: b}
	bankUSD := getAccountIDByNumber(t, b.admin, bankAccount(t, "USD"))
	var options sync.Mutex
	actions := []func(p, other *saver, r *rand.Rand){
		func(_, _ *saver, _ *rand.Rand) { // the bank buys an option of the market and exercises it
			options.Lock()
			defer options.Unlock()
			var listing, option uint64
			var strike float64
			row := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(`SELECT l.id, o.id, o.strike_price FROM options o JOIN listings l ON l.id = o.listing_id
				JOIN listings p ON p.security_id = o.stock_id AND p.security_type = 'stock' JOIN stock_exchanges e ON e.id = p.exchange_id
				WHERE e.currency = 'USD' AND o.option_type = 'call' AND l.price > 0 AND o.settlement_date > now() AND p.price > o.strike_price * 1.05 AND o.strike_price < 100
				AND o.stock_id <> %d AND NOT EXISTS (SELECT 1 FROM holdings h WHERE h.security_type = 'option' AND h.security_id = o.id) ORDER BY o.strike_price LIMIT 1`, stock))
			if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &listing, &option, &strike); err != nil {
				t.Logf("no option is left: %q", row)
				return
			}
			order := jsonInt(boss.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
				"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 1, "account_id": bankUSD}, 201)["id"])
			waitForOrderFill(t, supervisor, order, 5*time.Minute)
			price := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT sum(price_per_unit * quantity) FROM order_transactions WHERE order_id = %d", order)))
			holding := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT id FROM holdings WHERE owner_type = 'bank' AND security_type = 'option' AND security_id = %d", option))
			onlyOnce(t, "exercise of the bank", boss.atOnce(3, "/api/v3/me/portfolio/"+holding+"/exercise", nil))
			write(func(b *book) { b.move("bank USD", "market", 100*(price+strike)) })
		},
		func(p, other *saver, r *rand.Rand) {
			from, to := currencies[r.Intn(3)], currencies[r.Intn(3)]
			send("payment", p, other, from, to, []float64{37.5, 999.99, 1000, 4999, 5200.25}[r.Intn(5)])
		},
		func(p, _ *saver, r *rand.Rand) {
			from := r.Intn(3)
			send("transfer", p, p, currencies[from], currencies[(from+1+r.Intn(2))%3], []float64{12.34, 1000, 5000}[r.Intn(3)])
		},
		func(p, other *saver, _ *rand.Rand) { // more than there is
			id := jsonInt(p.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
				"from_account_number": p.accounts["USD"], "to_account_number": other.accounts["RSD"], "amount": 200_000}, 201)["id"])
			p.call(t, "POST", fmt.Sprintf("/api/v3/me/payments/%d/execute", id),
				map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, p.APIClient, "payment", id)}, 409)
		},
		func(p, _ *saver, r *rand.Rand) {
			amount := float64(30_000 + r.Intn(5)*10_000)
			id := createLoanAndApprove(t, b.admin, p.APIClient, "cash", amount, p.accounts["RSD"], 12, p.id)
			loan := p.call(t, "GET", fmt.Sprintf("/api/v3/me/loans/%d", id), nil, 200)
			monthly := parseAmountAny(loan["nominal_interest_rate"]) / 1200
			write(func(b *book) {
				b.move("bank RSD", p.accounts["RSD"], amount)
				loans = append(loans, struct {
					p           *saver
					id          int
					installment float64
				}{p, id, amount * monthly / (1 - math.Pow(1+monthly, -12))})
			})
		},
		func(p, _ *saver, r *rand.Rand) {
			currency := currencies[r.Intn(3)]
			amount := map[string]float64{"RSD": 11_000, "EUR": 90, "USD": 110}[currency] + float64(r.Intn(100))/8
			p.call(t, "POST", fundPath+"/invest", map[string]interface{}{"source_account_id": p.ids[currency], "amount": fmt.Sprint(amount), "currency": currency}, 201)
			gets := convert(t, amount, currency, "RSD", false)
			write(func(b *book) {
				b.exchange(p.accounts[currency], currency, amount, fundAccount, "RSD", gets)
				b.units[p] += gets
			})
		},
		func(p, _ *saver, r *rand.Rand) {
			expected.mu.Lock()
			has := expected.units[p]
			expected.mu.Unlock()
			if has == 0 {
				return
			}
			amount, currency := math.Floor(has/3), currencies[r.Intn(3)]
			p.call(t, "POST", fundPath+"/redeem", map[string]interface{}{"amount_rsd": fmt.Sprint(amount), "target_account_id": p.ids[currency]}, 201)
			cost := amount * 0.005
			gets := convert(t, amount-cost, "RSD", currency, false)
			write(func(b *book) {
				b.move(fundAccount, "bank RSD", cost)
				b.exchange(fundAccount, "RSD", amount-cost, p.accounts[currency], currency, gets)
				b.units[p] -= amount
			})
		},
		func(p, _ *saver, r *rand.Rand) { trade(p, "buy", []string{"RSD", "USD"}[r.Intn(2)], 2+r.Intn(4)) },
		func(p, _ *saver, r *rand.Rand) {
			if n := free(p); n > 0 {
				trade(p, "sell", []string{"RSD", "USD"}[r.Intn(2)], 1+r.Intn(n))
			}
		},
		func(p, _ *saver, r *rand.Rand) { // an order that waits, because the price is too low
			quantity := 1 + r.Intn(3)
			order := p.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{"listing_id": listing, "direction": "buy",
				"order_type": "limit", "limit_value": "0.5", "quantity": quantity, "account_id": p.ids["USD"]}, 201)
			hold := 0.5*float64(quantity) + parseAmountAny(order["commission"])
			write(func(b *book) {
				b.held[p.accounts["USD"]] += hold
				openOrders = append(openOrders, struct {
					p    *saver
					id   int
					hold float64
				}{p, jsonInt(order["id"]), hold})
			})
		},
		func(p, buyer *saver, r *rand.Rand) { // an option for two shares
			if free(p) < 2 {
				trade(p, "buy", "USD", 3)
			}
			offer := jsonInt(p.call(t, "POST", "/api/v3/me/otc/options", map[string]interface{}{
				"direction": "sell_initiated", "ticker": ticker, "quantity": "2", "account_id": p.ids["USD"]}, 201)["offer"].(map[string]interface{})["id"])
			strike, premium := float64(5+r.Intn(20)), 10+float64(r.Intn(100))/4
			currency := []string{"RSD", "EUR", "USD"}[r.Intn(3)]
			bid := terms(fmt.Sprint(strike), fmt.Sprint(premium))
			bid["bidder_account_id"] = buyer.ids[currency]
			chain := jsonInt(buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/options/%d/bid", offer), bid, 201)["negotiation"].(map[string]interface{})["id"])
			onlyOnce(t, "accept", p.atOnce(3, fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d/accept", offer, chain),
				map[string]interface{}{"acceptor_account_id": p.ids["USD"]}))
			pay := func(amount float64) {
				cost := convert(t, amount, "USD", currency, true)
				write(func(b *book) {
					b.exchange(buyer.accounts[currency], currency, cost, p.accounts["USD"], "USD", amount)
				})
			}
			pay(premium)
			write(func(b *book) {
				b.gains[p.accounts["USD"]] += premium
				b.shares[p].reserved += 2
			})
			if r.Intn(3) == 0 {
				return // not used yet, so the shares stay reserved
			}
			id := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT max(id) FROM option_contracts WHERE buyer_owner_type = 'client' AND buyer_owner_id = %d", buyer.id))
			onlyOnce(t, "exercise", buyer.atOnce(3, "/api/v3/otc/contracts/"+id+"/exercise", map[string]interface{}{}))
			pay(2 * strike)
			// The buyer got the shares at the price of the market, and owes tax for the difference.
			market := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(`SELECT sell_price_per_unit FROM capital_gains
				WHERE owner_type = 'client' AND owner_id = %d AND otc AND security_type = 'option' ORDER BY id DESC LIMIT 1`, buyer.id)))
			write(func(b *book) {
				b.gains[p.accounts["USD"]] += 2 * (strike - b.shares[p].average)
				b.shares[p].quantity -= 2
				b.shares[p].reserved -= 2
				b.gains[buyer.accounts[currency]] += 2*(market-strike) - premium
				b.buy(buyer, 2, market, buyer.accounts[currency])
			})
		},
	}

	// compare returns the first differences between the bank and the book.
	compare := func() string {
		var wrong []string
		check := func(what string, got, want float64) {
			if math.Abs(got-want) > 0.02 {
				wrong = append(wrong, fmt.Sprintf("%s: %.4f, want %.4f", what, got, want))
			}
		}
		banks := bankBalances(t)
		check("state", banks["state"], expected.money["state"])
		for place, want := range expected.money {
			if currency, ok := strings.CutPrefix(place, "bank "); ok {
				check(place, banks[currency], want)
				continue
			}
			if place == "state" || place == "market" || place == "company" {
				continue
			}
			var balance, available, reserved float64
			row := dbQuery(t, "account-db", "accountdb", "SELECT balance, available_balance, reserved_balance FROM accounts WHERE account_number = '"+place+"'")
			_, _ = fmt.Sscan(strings.ReplaceAll(row, "|", " "), &balance, &available, &reserved)
			check("balance of "+place, balance, want)
			check("held on "+place, reserved, expected.held[place])
			check("available on "+place, available, balance-reserved)
		}
		for _, p := range people {
			quantity, reserved, average := 0.0, 0.0, 0.0
			row := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT quantity, reserved_quantity, average_price FROM holdings WHERE owner_type = 'client' AND owner_id = %d AND security_type = 'stock'", p.id))
			_, _ = fmt.Sscan(strings.ReplaceAll(row, "|", " "), &quantity, &reserved, &average)
			want := expected.shares[p]
			check(fmt.Sprintf("shares of client %d", p.id), quantity, want.quantity)
			check(fmt.Sprintf("reserved shares of client %d", p.id), reserved, want.reserved)
			if quantity > 0 {
				check(fmt.Sprintf("average price of client %d", p.id), average, want.average)
			}
			invested := 0.0
			for _, f := range objects(p.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"]) {
				invested += parseAmountAny(f["current_value_rsd"])
			}
			check(fmt.Sprintf("client %d in the fund", p.id), invested, expected.units[p])
		}
		return strings.Join(wrong, "\n")
	}

	// --- the run ---

	const rounds = 15
	for round := range rounds {
		random.Shuffle(len(people), func(i, j int) { people[i], people[j] = people[j], people[i] })
		var wg sync.WaitGroup
		for i := 0; i < len(people); i++ {
			// The first rounds do everything once.
			n := random.Intn(len(actions))
			if first := round*2 + i; i < 2 && first < len(actions) {
				n = first
			}
			p, other, r := people[i], people[(i+1)%len(people)], rand.New(rand.NewSource(random.Int63()))
			if n == len(actions)-1 {
				if i+1 == len(people) {
					n = 0 // nobody is left to buy the option
				} else {
					i++ // the shares of both change, so the buyer does nothing else
				}
			}
			wg.Go(func() { actions[n](p, other, r) })
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
		eventually(t, time.Minute, compare)
	}

	// Installments, once each.
	for _, loan := range loans {
		dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("UPDATE installments SET expected_date = now() - interval '1 hour' WHERE id = (SELECT min(id) FROM installments WHERE loan_id = %d)", loan.id))
		expected.move(loan.p.accounts["RSD"], "bank RSD", loan.installment)
	}
	for range 2 {
		admin.call(t, "POST", "/api/v3/admin/crons/credit-service/credit-installment-collection/trigger", map[string]interface{}{"force": true}, 200)
		eventually(t, time.Minute, compare)
	}

	// A dividend: the company pays RSD, the state gets 15 %, the bank changes the rest.
	const share = 250.0
	declared, err := b.admin.POST("/api/v3/admin/dividends", map[string]interface{}{
		"security_id": stock, "ticker": ticker, "amount_per_share_rsd": fmt.Sprint(share), "payment_date": time.Now().AddDate(0, 0, random.Intn(3000)).Format("2006-01-02")})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, declared, 201)
	dividend, _ := declared.Body["dividend_payment"].(map[string]interface{})
	if dividend == nil {
		dividend = declared.Body
	}
	admin.call(t, "POST", fmt.Sprintf("/api/v3/admin/dividends/%d/payout", jsonInt(dividend["id"])), nil, 200)
	for _, p := range people {
		pos := expected.shares[p]
		if pos.quantity == 0 {
			continue
		}
		for currency, number := range p.accounts {
			if number == pos.account {
				gross := share * pos.quantity
				expected.move("company", "state", gross*0.15)
				expected.exchange("company", "RSD", gross*0.85, number, currency, convert(t, gross*0.85, "RSD", currency, false))
			}
		}
	}
	eventually(t, time.Minute, compare)

	// Orders that nobody wants any more give back what they held.
	for _, order := range openOrders {
		order.p.call(t, "POST", fmt.Sprintf("/api/v3/me/orders/%d/cancel", order.id), nil, 200)
		expected.held[order.p.accounts["USD"]] -= order.hold
	}
	eventually(t, time.Minute, compare)

	// Taxes: 15 % of the gain on every account.
	total := 0.0
	for _, p := range people {
		for currency, number := range p.accounts {
			gain := expected.gains[number]
			if gain <= 0 {
				continue
			}
			rsd := convert(t, gain*0.15, "USD", "RSD", false)
			pays := gain * 0.15
			switch currency {
			case "RSD":
				pays = rsd
			case "EUR":
				pays = convert(t, rsd, "RSD", "EUR", true)
			}
			expected.exchange(number, currency, pays, "state", "RSD", rsd)
			total += rsd
		}
	}
	if collected := collectTaxes(); math.Abs(collected-total) > 0.05 {
		t.Errorf("%.2f RSD of taxes collected, want %.2f", collected, total)
	}
	eventually(t, time.Minute, compare)
	if again := collectTaxes(); again != 0 {
		t.Errorf("%.2f RSD of taxes collected again", again)
	}
}
