//go:build integration

package workflows

import (
	"fmt"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// interrupted is one payment or transfer that waits inside a chosen step when
// transaction-service is killed.
type interrupted struct {
	name, kind    string // kind is "payment" or "transfer"
	id            int
	from, to      string
	debit, credit float64
	steps         []string // the accounts in the order in which they are changed
	refused       bool     // the recipient's account is gone meanwhile
	challenge     int
}

// prepareInterrupted creates a payment or transfer of 1000 RSD between two new accounts.
func prepareInterrupted(t *testing.T, adminC, payer *client.APIClient, payerID, recipientID int, kind, currency string) *interrupted {
	t.Helper()
	owner := recipientID
	if kind == "transfer" {
		owner = payerID
	}
	i := &interrupted{kind: kind}
	_, i.from = createClientAccount(t, adminC, payerID, "RSD", 5000)
	if currency == "RSD" {
		_, i.to = createClientAccount(t, adminC, owner, currency, 5000)
	} else {
		_, i.to = createClientForeignAccount(t, adminC, owner, currency, 5000)
	}
	resp, err := payer.POST("/api/v3/me/"+kind+"s", map[string]interface{}{
		"from_account_number": i.from, "to_account_number": i.to, "amount": 1000, "payment_purpose": "interrupted",
	})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 201)
	i.id = int(helpers.GetNumberField(t, resp, "id"))
	row := dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf(map[string]string{
		"payment":  "SELECT final_amount || ' ' || CASE WHEN received_amount > 0 THEN received_amount ELSE initial_amount END FROM payments WHERE id = %d",
		"transfer": "SELECT initial_amount + commission || ' ' || final_amount FROM transfers WHERE id = %d",
	}[kind], i.id))
	if _, err := fmt.Sscan(row, &i.debit, &i.credit); err != nil {
		t.Fatalf("amounts %q: %v", row, err)
	}
	i.steps = []string{i.from, i.to}
	if currency != "RSD" {
		i.steps = []string{i.from, bankAccount(t, "RSD"), bankAccount(t, currency), i.to}
	} else if kind == "payment" {
		i.steps = []string{i.from, i.to, bankAccount(t, "RSD")}
	}
	i.challenge = createAndVerifyChallenge(t, payer, kind, i.id)
	return i
}

func bankAccount(t *testing.T, currency string) string {
	t.Helper()
	return dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
		"SELECT account_number FROM accounts WHERE is_bank_account AND currency_code = '%s' ORDER BY id LIMIT 1", currency))
}

func lockAccount(t *testing.T, number string) (release func()) {
	t.Helper()
	return holdRows(t, "account-db", "accountdb", fmt.Sprintf("SELECT id FROM accounts WHERE account_number = '%s' FOR UPDATE", number))
}

func (i *interrupted) status(t *testing.T) string {
	return dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf("SELECT status FROM %ss WHERE id = %d", i.kind, i.id))
}

// check returns what is wrong with the end state, or "".
func (i *interrupted) check(t *testing.T) string {
	want, from, to := "completed", 5000-i.debit, 5000+i.credit
	if i.refused {
		want, from, to = "failed", 5000, 5000
	}
	if got := i.status(t); got != want {
		return fmt.Sprintf("%s: status %s, want %s", i.name, got, want)
	}
	balances := dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
		"SELECT string_agg(balance || ' ' || available_balance, ' ' ORDER BY account_number = '%s') FROM accounts WHERE account_number IN ('%s','%s')", i.to, i.from, i.to))
	var b [4]float64
	if _, err := fmt.Sscan(balances, &b[0], &b[1], &b[2], &b[3]); err != nil {
		return fmt.Sprintf("%s: balances %q", i.name, balances)
	}
	if near(b[0], from) && near(b[1], from) && near(b[2], to) && near(b[3], to) {
		return ""
	}
	return fmt.Sprintf("%s: %s, balances %s, want %.4f and %.4f", i.name, want, balances, from, to)
}

func near(a, b float64) bool { return a-b < 0.0001 && b-a < 0.0001 }

func bankMoney(t *testing.T) (rsd, eur float64) {
	t.Helper()
	row := dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
		"SELECT string_agg(balance::text, ' ' ORDER BY currency_code DESC) FROM accounts WHERE account_number IN ('%s','%s')", bankAccount(t, "RSD"), bankAccount(t, "EUR")))
	if _, err := fmt.Sscan(row, &rsd, &eur); err != nil {
		t.Fatal(err)
	}
	return rsd, eur
}

// transaction-service is killed while payments and transfers wait in every one of their
// steps. In the first round the change that was asked for last is still made, in the
// second one account-service dies as well and it is not. After the restart each of them
// is completed, or returned when the recipient's account is gone, and every change is
// made once.
func TestInterruptedPayment_IsFinishedAfterARestart(t *testing.T) {
	needsContainers(t)
	adminC := loginAsAdmin(t)
	payerID, _, payer, _ := setupActivatedClient(t, adminC)
	recipientID, _, _, _ := setupActivatedClient(t, adminC)

	for _, accountDies := range []bool{false, true} {
		t.Run(fmt.Sprintf("account-service dies %v", accountDies), func(t *testing.T) {
			bankRSD, bankEUR := bankMoney(t)
			var all []*interrupted
			var requests sync.WaitGroup
			var releases []func()
			// Everything is created first: an execution gives up after 45 seconds.
			prepare := func(name, kind, currency string) *interrupted {
				i := prepareInterrupted(t, adminC, payer, payerID, recipientID, kind, currency)
				i.name = fmt.Sprintf("%s to %s, %s", kind, currency, name)
				all = append(all, i)
				return i
			}
			type variant struct {
				unfinished, refused *interrupted
				atStep              []*interrupted
			}
			variants := map[string]*variant{}
			for _, kind := range []string{"payment", "transfer"} {
				for _, currency := range []string{"RSD", "EUR"} {
					v := &variant{unfinished: prepare("last status", kind, currency), refused: prepare("return", kind, currency)}
					v.refused.refused = true
					for n := range v.refused.steps {
						v.atStep = append(v.atStep, prepare(fmt.Sprintf("step %d", n+1), kind, currency))
					}
					variants[kind+" "+currency] = v
				}
			}
			execute := func(i *interrupted, step int) {
				requests.Add(1)
				go func() {
					defer requests.Done()
					_, _ = payer.POST(fmt.Sprintf("/api/v3/me/%ss/%d/execute", i.kind, i.id), map[string]interface{}{"challenge_id": i.challenge})
				}()
				i.waitForRows(t, "NOT is_compensation", step+1)
			}

			for _, v := range variants {
				// All money is moved, only the last status is missing.
				i, last := v.unfinished, len(v.unfinished.steps)-1
				free := lockAccount(t, i.to)
				execute(i, i.recipientStep())
				releases = append(releases, holdRows(t, "transaction-db", "transactiondb",
					fmt.Sprintf("SELECT id FROM %ss WHERE id = %d FOR UPDATE", i.kind, i.id)))
				free()
				i.waitForRows(t, "NOT is_compensation AND status = 'completed'", last+1)

				// The recipient's account no longer exists, and the money is on its way back.
				i = v.refused
				gone := "X" + i.to[1:]
				removeAccount := holdRows(t, "account-db", "accountdb",
					fmt.Sprintf("UPDATE accounts SET account_number = '%s' WHERE account_number = '%s'", gone, i.to))
				step := i.recipientStep()
				execute(i, step)
				releases = append(releases, lockAccount(t, i.from))
				removeAccount()
				i.to = gone
				i.waitForRows(t, "is_compensation", step)
			}
			atStep := func(name string, step int, hold bool) {
				i := variants[name].atStep[step]
				if hold {
					releases = append(releases, lockAccount(t, i.steps[step]))
				}
				execute(i, step)
			}
			// The accounts of the bank come last: everybody needs them.
			atStep("payment EUR", 3, true)
			atStep("transfer EUR", 3, true)
			atStep("payment RSD", 1, true)
			atStep("transfer RSD", 1, true)
			for name := range variants {
				atStep(name, 0, true)
			}
			atStep("payment EUR", 2, true)
			atStep("transfer EUR", 2, false)
			atStep("payment RSD", 2, true)
			atStep("payment EUR", 1, false)
			atStep("transfer EUR", 1, false)

			if accountDies {
				killService(t, "account-service")
			}
			killService(t, "transaction-service")
			for _, release := range releases {
				release()
			}
			requests.Wait()
			if accountDies {
				startService(t, "account-service")
			}
			for _, i := range all {
				if got := i.status(t); got != "processing" {
					t.Errorf("%s: %s before the restart; it was not interrupted", i.name, got)
				}
			}
			startService(t, "transaction-service")

			eventually(t, 3*time.Minute, func() string {
				for _, i := range all {
					if problem := i.check(t); problem != "" {
						return problem
					}
				}
				return ""
			})
			// What the bank keeps: the commissions, and the RSD of the converted ones.
			for _, i := range all {
				switch {
				case i.refused:
				case len(i.steps) == 4:
					bankRSD, bankEUR = bankRSD+i.debit, bankEUR-i.credit
				case i.kind == "payment":
					bankRSD += i.debit - 1000
				}
			}
			if rsd, eur := bankMoney(t); !near(rsd, bankRSD) || !near(eur, bankEUR) {
				t.Errorf("the bank has %.4f RSD and %.4f EUR, want %.4f and %.4f", rsd, eur, bankRSD, bankEUR)
			}
		})
	}
}

// recipientStep is the position of the step that credits the recipient.
func (i *interrupted) recipientStep() int {
	for n, number := range i.steps {
		if number == i.to {
			return n
		}
	}
	return -1
}

// waitForRows waits until the log of the saga has this many rows of a kind.
func (i *interrupted) waitForRows(t *testing.T, condition string, want int) {
	t.Helper()
	eventually(t, 20*time.Second, func() string {
		got := dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf(
			"SELECT count(*) FROM saga_logs WHERE transaction_type = '%s' AND transaction_id = %d AND %s", i.kind, i.id, condition))
		if got == fmt.Sprint(want) {
			return ""
		}
		return fmt.Sprintf("%s: %s steps with %s, want %d", i.name, got, condition, want)
	})
}

// The database of transaction-service is killed while payments and transfers run. Each of
// them ends as completed or not carried out at all, on every account of it.
func TestInterruptedPayment_DatabaseRestart(t *testing.T) {
	needsContainers(t)
	adminC := loginAsAdmin(t)
	payerID, _, payer, _ := setupActivatedClient(t, adminC)
	recipientID, _, _, _ := setupActivatedClient(t, adminC)
	bankRSD, bankEUR := bankMoney(t)

	var all []*interrupted
	for n := range 16 {
		all = append(all, prepareInterrupted(t, adminC, payer, payerID, recipientID, []string{"payment", "transfer"}[n%2], []string{"RSD", "EUR"}[n/2%2]))
	}
	var requests sync.WaitGroup
	for n, i := range all {
		requests.Add(1)
		go func() {
			defer requests.Done()
			time.Sleep(time.Duration(n*25) * time.Millisecond)
			_, _ = payer.POST(fmt.Sprintf("/api/v3/me/%ss/%d/execute", i.kind, i.id), map[string]interface{}{"challenge_id": i.challenge})
		}()
	}
	eventually(t, 30*time.Second, func() string {
		for _, i := range all {
			if i.status(t) == "completed" {
				return ""
			}
		}
		return "nothing completed yet"
	})
	killService(t, "transaction-db")
	requests.Wait()
	startService(t, "transaction-db")
	eventually(t, time.Minute, func() string {
		if out, err := exec.Command("docker", psqlArgs("transaction-db", "transactiondb")...).CombinedOutput(); err != nil {
			return string(out)
		}
		return ""
	})

	eventually(t, 4*time.Minute, func() string {
		for _, i := range all {
			switch status := i.status(t); status {
			case "processing":
				return fmt.Sprintf("%s %d is processing", i.kind, i.id)
			case "completed", "failed", "pending_verification":
				i.refused = status != "completed"
			default:
				t.Fatalf("%s %d is %s", i.kind, i.id, status)
			}
		}
		return ""
	})
	completed := 0
	for _, i := range all {
		debit, credit := i.debit, i.credit
		if i.refused {
			debit, credit = 0, 0
		} else {
			completed++
			switch {
			case len(i.steps) == 4:
				bankRSD, bankEUR = bankRSD+debit, bankEUR-credit
			case i.kind == "payment":
				bankRSD += debit - 1000
			}
		}
		from, to := getAccountBalance(t, adminC, i.from), getAccountBalance(t, adminC, i.to)
		if !near(from, 5000-debit) || !near(to, 5000+credit) {
			t.Errorf("%s %d is %s: %.4f and %.4f, want %.4f and %.4f", i.kind, i.id, i.status(t), from, to, 5000-debit, 5000+credit)
		}
	}
	t.Logf("%d of %d completed", completed, len(all))
	if rsd, eur := bankMoney(t); !near(rsd, bankRSD) || !near(eur, bankEUR) {
		t.Errorf("the bank has %.4f RSD and %.4f EUR, want %.4f and %.4f", rsd, eur, bankRSD, bankEUR)
	}
}
