# EXBanka — Missing & Incomplete Features

**Generated:** 2026-06-07, checked again against the running system on 2026-12-23 · **Source:** the requirements (Celina 1–5 + `TODO_final.pdf` + defense flow) reconciled against the implementation by the test plan in [`docs/test-plan/`](./test-plan/). The authoritative row-by-row checklist is [`docs/test-plan/coverage-matrix.md`](./test-plan/coverage-matrix.md); this document is the **curated, detailed** view of the genuine functional gaps.

## How to read this

Each entry states **what the requirement wants** (the feature intent, from the spec docs), the **current state**, the **source** (which requirements doc), the **test-case id** that will pass once it's built, and **what to build**.

Gaps are tagged:
- **MISSING** — the requirement has no implementing behaviour at all.
- **DIVERGES** — something is implemented, but it behaves differently from the requirement.
- **PARTIAL** — implemented for some channels/cases but not all (most often: in-app works, email/push don't).
- **FRONTEND** — a UI-only requirement with no backend surface (listed for completeness; not a backend gap).
- **VERIFY** — the requirement may be met but could not be confirmed; needs a check.

> **Not included here:** ~70 rows in the coverage matrix marked `partial` only because they lack an *integration test* (the behaviour exists and has unit coverage). Those are test-coverage gaps, not missing features — see the matrix gap list.

Priority is a rough call: **P1** = required for the defense / money-correctness / security; **P2** = required feature, lower blast radius; **P3** = nice-to-have / explicitly "if time permits".

---

## 1. Notifications (cross-cutting — highest concentration of gaps)

`TODO_final.pdf` (and Celina 2/3/4) require that **the user is notified of every significant change to their account, through email *and* in-app, with mobile push where applicable.** Today most events produce an in-app inbox item only; email is wired for a handful of events; mobile push carries verification challenges only — never business events.

### 1.1 Account-locked email — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** After 5 consecutive failed logins the account locks; the system **emails the user** that the account was locked, including a reset-password link that unlocks it and clears the counter. (Celina 1 "Bezbednosne mere"; `TODO_final` Celina 1.)
- **Was:** the user was never told, and after a password reset a single typo locked the account again, because the old failures still counted.
- **Fix:** auth-service sends one `ACCOUNT_LOCKED` email per lock, with a reset link. Only failures since the last successful login or unlock count. Tests: `auth-service ... TestLogin_LockingSendsOneEmailWithAResetLink`, `TestRecordFailureAndCheckLock_CountsConsecutiveFailures`, `TestLogin_Locked_Account_Returns_403_Forbidden`.
- **TC:** TC-C1-LOCK-050 / TC-NOTIF-001.

### 1.2 Dividend-received notification — **MISSING** · P2
- **Wants:** When a shareholder receives a dividend payout, notify them (amount, account, source currency). (Celina 3 dividends; `TODO_final` Celina 3.)
- **Current:** No notification of any kind (no in-app, email, or push).
- **TC:** TC-NOTIF-016. **Build:** emit notification on each `DividendPayout`.

### 1.3 Tax-deducted notification — **MISSING** · P2
- **Wants:** When the monthly capital-gains tax is deducted from the user's account, notify them (amount, period). (Celina 3 tax; `TODO_final`.)
- **Current:** No notification at all.
- **TC:** TC-NOTIF-017. **Build:** emit on tax collection.

### 1.4 Business-event mobile push — **MISSING** · P2
- **Wants:** Mobile push for important business events (orders, payments, transfers, OTC). (`TODO_final` — "email i mobilne notifikacije".)
- **Current:** `notification.mobile-push` carries only verification challenges; in-app is poll-only; no push for business events.
- **TC:** TC-NOTIF-023. **Build:** fan business notifications out to the mobile-push topic too.

### 1.5 Email for events that are in-app-only — **PARTIAL** · P2
The following events create an in-app item but send **no email** (the requirement asks for both). Add the missing email leg for each:
- Payment executed, transfer executed (TC-NOTIF-002/003). (Celina 2.)
- Credit created, credit approved (TC-NOTIF-007/008 — `LoanApproved` email type is defined but never published). (Celina 2.)
- Order created→Pending, order approved, order rejected, order fully executed, order partially filled, order auto-cancelled, price-alert fired, recurring-order skipped (TC-NOTIF-009…015, 018). (Celina 3; `TODO_final` Celina 3.)
- OTC counter-offer received, OTC offer accepted, OTC offer withdrawn, option-contract expiring in N days (TC-NOTIF-019…022; TC-C4-OTCNOTE-003). (Celina 4; `TODO_final` Celina 4 — "Notifikacije za OTC pregovaranje".)

### 1.6 Settlement-expiry order auto-cancel — **MISSING** · P2
- **Wants:** Orders on a security whose settlement date has passed are **automatically cancelled**, and the user is notified ("Kada se order automatski otkaže (npr. istekao settlement date)"). (`TODO_final` Celina 3.)
- **Current:** No settlement-expiry auto-cancel cron; expiry maps onto a generic manual cancel. Buying or approving a futures contract that has ended is refused.
- **TC:** TC-NOTIF-014 (note). **Build:** scheduler that cancels expired-settlement orders + notifies.

---

## 2. Celina 1 — User Management

### 2.1 Password reset does not unlock a locked account — ✅ **FIXED (2026-06-07)** · was P1
- **Wants:** "Reset lozinke otključava nalog i resetuje broj neuspešnih pokušaja" — resetting the password must clear the brute-force lock and zero the failed-attempt counter. (Celina 1; `TODO_final` Celina 1.)
- **Was:** `ResetPassword` did not call `UnlockAccount`; a locked user stayed locked for the full 30 min even after a successful reset.
- **Fix:** injected an `accountUnlocker` into `AccountService`; `ResetPassword` now calls `UnlockAccount(email)`. Test: `auth-service ... TestResetPassword_UnlocksLockedAccount`.
- **TC:** TC-C1-LOCK-051.

### 2.2 Create employee as inactive — **MISSING** · P2
- **Wants:** When an admin creates an employee, "po default-u … aktivan, ali moguće je napraviti i korisnika koji nije aktivan" — there must be a way to create an *inactive* employee. (Celina 1 "Kreiranje i aktivacija naloga".)
- **Current:** No create-time `active` flag; inactive is only reachable via a follow-up `PUT {active:false}`.
- **TC:** TC-C1-EMP-100b. **Build:** accept an `active` field on create.

### 2.3 Lockout threshold/duration divergence — **DIVERGES** · P3
- **Wants:** Celina 1 / `TODO_final` say **5 attempts → 10-minute lock**; the E2E doc says **3 attempts**.
- **Current:** Implementation is **5 attempts → 30-minute lock** (within a 15-min window). Pick the authoritative number and align docs + code.
- **TC:** TC-C1-LOCK-041/043.

### 2.4 Reset-link TTL divergence — **DIVERGES** · P3
- **Wants:** E2E doc says the reset link **expires after 15 minutes**.
- **Current:** Reset-token TTL is **1 hour** (activation token is 24h). Reconcile.
- **TC:** TC-C1-PWD-063.

### 2.5 Client field validations — **VERIFY** · P3
- **Wants:** DOB must not be in the future; phone may contain only digits and a leading `+`; email unique + valid format. (Celina 1/2 "Validacija podataka".)
- **Current:** Email format/uniqueness is enforced; DOB-not-future and phone digits/`+` enforcement is unverified.
- **TC:** TC-C1-CLI-143/144. **Action:** confirm enforcement; add validators if absent.

---

## 3. Celina 2 — Core Banking

### 3.1 Cross-currency payment between different clients — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** A client can **pay another client in a currency different from the source account**, with on-the-fly conversion. (Celina 2 payments; E2E "Plaćanje između računa različitih klijenata — različita valuta"; defense **Provera 4**.)
- **Was:** such a payment was rejected; conversion existed only for transfers between a client's own accounts.
- **Fix:** the payment is converted like a transfer: through the bank's accounts, with the same rate and commission. The preview shows the rate and what the recipient gets. Tests: `transaction-service ... payment_conversion_test.go`, `TestPayment_BetweenCurrencies`.
- **TC:** TC-C2-PAY-020.

### 3.2 Virtual card `unlimited` usage type — **MISSING** · P2
- **Wants:** Virtual cards support three usage types: `single_use`, `multi_use` (with `max_uses`), and **`unlimited`**. (Celina 2 cards / virtual cards.)
- **Current:** Gateway `oneOf` validation accepts only `single_use` and `multi_use`; `unlimited` cannot be created.
- **TC:** TC-C2-CARD-009. **Build:** allow `unlimited` end-to-end (gateway validation + service).

### 3.3 Card spend with multi-currency fee — **MISSING** · P2
- **Wants:** Spending on a card in a currency other than the account currency incurs a fee (e.g. conversion 2% + 0.5%). (Celina 2 "Multi-currency card fees".)
- **Current:** There is no card-spend / POS transaction endpoint at all, so the fee has nowhere to apply.
- **TC:** TC-C2-CARD-015. **Build:** a card-spend transaction path that converts + charges the fee. (Lower priority if card spend is out of project scope — confirm.)

### 3.4 Automatic monthly installment deduction + overdue notice — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** Loan installments are deducted automatically; on failure the installment goes overdue, the client is notified and the bank tries again. (Celina 2 loans "Automatsko skidanje rata".)
- **Was:** the daily job marked due installments as overdue first and then collected only unpaid ones, so nobody was ever charged.
- **Fix:** due and overdue installments are collected, a failed one again after 72 hours; a payment lowers the remaining debt. The job can be started from the admin cron endpoint. Tests: `credit-service ... TestCollect_*`.
- **TC:** TC-C2-INST-005/006.

---

## 4. Celina 3 — Securities Trading

### 4.1 Order while the exchange is closed — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** the two documents contradict each other. Celina 3 "Create Orders" says the order is accepted: the user is told that the exchange is closed or in "after-hours" (closed for less than four hours), and an after-hours order is filled more slowly, for example 30 minutes later. The E2E document says such an order is rejected with "Berza je zatvorena".
- **Decision:** the specification wins, so the order is accepted and waits until the exchange opens, as before.
- **Was:** the user was not told.
- **Fix:** the answer to placing an order has `exchange_status` (`open`, `after_hours`, `closed`), and the web shows a notice. Tests: `stock-service ... TestCreateOrder_ExchangeStatus`, web `CreateOrderView.test.tsx`.
- **TC:** TC-C3-EXC-030.

### 4.2 Client forex/options visibility restriction — ✅ **FIXED (2026-06-07)** · was P1
- **Wants:** Clients may view/trade **only stocks and futures** — never forex pairs or options. (Celina 3 portal access matrix; E2E.)
- **Was:** the backend served forex and option listings with a `200` to client tokens; the restriction was UI-only and trivially bypassed via the API.
- **Fix:** new `DenyClientToken()` gateway middleware on `/securities/forex*` and `/securities/options*` → `403` for client principals (candles stay open for stocks/futures). Live-verified: client→403, agent→200. Test: `api-gateway ... TestDenyClientToken_*`.
- **TC:** TC-C3-VIS-002/003.

### 4.3 Margin trading prerequisites — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** a **margin** order needs permission: an employee has it explicitly, a client gets it with an approved loan. The initial margin cost (= maintenance margin × 1.1) must be lower than a loan of the client, or lower than the money on the chosen account. (Celina 3 "Margin Order".)
- **Was:** the `margin` flag was stored and nothing was checked.
- **Fix:** employees need `orders.place.margin` (supervisor and admin by default; an existing database gets the grant at the first start of the new version). stock-service checks the loans of the client and the available balance of the account for the whole order. A paid-off, late or not disbursed loan does not count. Open margin orders of the same owner use up the loan or the balance, also when they are placed at the same time. Tests: `stock-service ... TestCreateOrder_Margin`, `TestMarginOrder_ParallelOrdersShareNoCover`, `api-gateway ... TestCreateOrder_MarginPermission`, integration `TestMarginOrder_NeedsLoanAndCover`.
- **TC:** TC-C3-MGN-002/003.

### 4.4 Order-approval condition is a conjunction, not a disjunction — ✅ **FIXED (2026-06-07)** · was P1
- **Wants:** An agent's order needs supervisor approval if **any** of: the agent has `needApproval=true`, **OR** the agent's daily limit is exhausted, **OR** the order would exceed the remaining daily limit. (Celina 3 approval workflow.)
- **Was:** the gate was a **conjunction** (`needApproval` AND over-limit), so an over-limit order from an agent without the flag auto-approved — money could move past the daily limit without review.
- **Fix:** extracted `decideNeedsApproval` as the spec'd disjunction (flag OR used+amount>limit) and wired it into the placement saga. Live-verified: need_approval=false + over-limit order → `pending`. Test: `stock-service ... TestDecideNeedsApproval` (9 cases).
- **TC:** TC-C3-APV-003.

### 4.5 Quarterly automatic dividend payout — **MISSING** · P2
- **Wants:** Dividends are paid **automatically, quarterly** (last business day of Mar/Jun/Sep/Dec) to every holder, `Dividend = Quantity × Price × (DividendYield / 4)`, in the listing currency, taxed at 15% (except bank-held). (Celina 3 / `TODO_final` "Isplata dividendi".)
- **Current:** Dividends are admin-declared with a manual payout; no quarterly scheduler and the per-holder `yield/4` formula isn't auto-applied.
- **TC:** TC-C3-DIV-030. **Build:** quarterly cron computing the formula per holder.

### 4.6 Dividend account-routing fallback — **VERIFY / PARTIAL** · P3
- **Wants:** Pay the dividend to the account the stock was bought from; if that account is gone, the client's default account in that currency; if none, convert to RSD via the menjačnica (no commission). (Celina 3 / `TODO_final`.)
- **Current:** Fallback chain is unverified.
- **TC:** TC-C3-DIV-010. **Action:** confirm/implement the fallback.

### 4.7 Tax report: PDF export — **MISSING** · P2
- **Wants:** The user's tax report can be **exported to PDF**. (Celina 3 / E2E "omogući izvoz u PDF".)
- **Current:** No PDF export endpoint.
- **TC:** TC-C3-TAX-040. **Build:** PDF rendering of the tax report.

### 4.8 Tax report: filter by fiscal year — **MISSING** · P2
- **Wants:** View the tax report for a **previous fiscal year** (filter by year). (Celina 3 / E2E "Pregled poreskog izveštaja za prethodnu fiskalnu godinu".)
- **Current:** No year filter.
- **TC:** TC-C3-TAX-041. **Build:** a `year` filter on the tax report.

### 4.9 Tax profit-discrepancy flagging — **MISSING** · P2
- **Wants:** If reported profit and system-computed profit disagree, **flag the transaction** for manual reconciliation. (Celina 3 / E2E "Otkrivanje neslaganja u profitu i označavanje transakcije".)
- **Current:** No discrepancy detection/flag.
- **TC:** TC-C3-TAX-042. **Build:** discrepancy check + a "flagged for review" state.

---

## 5. Celina 4 — OTC & Investment Funds

### 5.1 Fund partial liquidation on insufficient liquidity — **PARTIAL** · P2
- **Wants:** When a redemption exceeds the fund's liquid cash, the system **automatically sells fund securities** to cover the shortfall and notifies the client that payout will follow shortly. (Celina 4 funds; E2E "Delimična likvidacija sredstava".)
- **Current:** The fund sells securities and waits for them to be filled; if that does not raise enough cash, the redemption returns `409`. There is no deferred payout and no notice.
- **TC:** TC-C4-FUND-010. **Build:** deferred payout + notification.

### 5.2 Block deposit while a withdrawal is pending — **MISSING** · P2
- **Wants:** If a client has a pending withdrawal from a fund, **block new deposits** into that same fund until it resolves. (Celina 4 funds; E2E "Blokirati uplatu ako je isplata na čekanju".)
- **Current:** No such guard (tied to the liquidation follow-up above).
- **TC:** TC-C4-FUND-011. **Build:** reject deposit when a redemption is pending for that client+fund.

### 5.3 Local SAGA refund-retry → admin alert — **PARTIAL** · P2
- **Wants:** If a fund/option refund (compensation) fails, retry up to 3 times and **alert administrators** if all attempts fail. (Celina 4 SAGA; E2E "Ponovni pokušaj povraćaja … obavesti administratore".)
- **Current:** Realized on the cross-bank SI-TX path; the **local** admin-alert email is not wired.
- **TC:** TC-C4-SAGA-005. **Build:** admin-alert notification on exhausted local compensation retries.

### 5.4 OTC deviation color bands ±5/±20% — **FRONTEND** · P3
- **Wants:** Active-offers are color-coded by how far an offer deviates from a reference (green ≤5%, yellow 5–20%, red >20%). (Celina 4 / `TODO_final`.)
- **Current:** Frontend-only; the backend exposes the raw revision data needed to compute it. No backend work required unless a computed field is desired.
- **TC:** TC-C4-OTCNEG-011.

---

## 6. Celina 5 — Cross-Bank (SI-TX)

> Note: many cross-bank flows (exercise SAGA, compensation, premium/strike-gain tax, non-buyer-cannot-exercise) **are implemented and pass via local analogues**; they are only "unverified cross-bank" because confirming them needs two running stacks. Those are not listed as missing. The items below are genuine functional gaps against the requirements.

### 6.1 Cross-bank payment in a different currency + fee to the receiving bank — **MISSING** · P1 (defense item)
- **Wants:** A cross-bank payment can be **converted to the recipient's currency**, with the **receiving bank (Bank B)** computing the rate and charging its **commission** (the fee accrues to Bank B). (Celina 5 "Plaćanja" 2PC flow — the "Ready" reply carries *Krajnja vrednost*, *Kurs*, *Provizija*; defense **Provera 3** "plaćanje između banaka, različita valuta … provizija na račun banke primaoca".)
- **Current:** The shipped wire is single-currency balanced postings with a **sender-side** fee; there is no execution-time FX on the wire and no receiving-bank commission. The "Ready{endValue, FX, commission}" message has no representation (the reply is a `TransactionVote`).
- **TC:** TC-C5-PAY-040/041/042, TC-C5-E2E-030. **Build:** a conformant cross-bank FX + receiving-bank-fee path (note the SI-TX wire is frozen — coordinate with the cohort protocol).

### 6.2 Cross-bank buyer exercise tax — **MISSING** · P2 (deliberately deferred)
- **Wants:** A buyer who exercises a cross-bank option pays 15% on the strike gain, same as intra-bank. (Celina 5 "Obračun poreza".)
- **Current:** The frozen exercise wire carries neither the premium nor the market price, so the buyer-side tax cannot be computed cross-bank. Tracked as a known deferral.
- **TC:** TC-C5-TAX-030.

### 6.3 10-second no-response SLA — **DIVERGES** · P3
- **Wants:** If the receiving bank does not respond within **10 seconds**, the payment is cancelled and the sender refunded. (Celina 5 / E2E "Banka B ne odgovara 10 sekundi".)
- **Current:** Refund is driven by a replay-cron cap + ~10-minute reservation TTL, not a literal 10-second timeout.
- **TC:** TC-C5-PAY-043.

### 6.4 Combined inter-bank audit-trail record — **PARTIAL** · P3
- **Wants:** A single audit record per inter-bank transaction with sender bank, receiver bank, send time, receive time, status. (Celina 5 / E2E "Evidentirati kompletan audit trag".)
- **Current:** The data exists but is split across two status endpoints, not exposed as one combined log object.
- **TC:** TC-C5-PAY-030.

---

## 7. Verification & Quick Approve (security-sensitive)

### 7.1 A failed verification does not cancel the transaction — ✅ **FIXED (2026-12-23)** · was P2
- **Wants:** A money action proceeds **only after** the challenge is verified; after 3 wrong attempts the transaction is cancelled. (Celina 2 "Verifikacioni kod".)
- **Was:** after three wrong codes or an expired one the payment or transfer stayed in `pending_verification`, and a new challenge gave three new attempts.
- **Fix:** verification-service publishes `verification.challenge-failed` for failed and expired challenges, and sends it again if Kafka was away. transaction-service then sets the payment or transfer to `cancelled` and tells the client. Wrong codes count for the transaction, not for the single challenge. Tests: `transaction-service ... TestCancelUnverified`, `verification-service ... TestExpiredChallenge_*`, `TestWF_PaymentVerificationFailureAndRetry`, `TestWF_TransferCancelledAfterThreeWrongCodes`.
- **TC:** TC-VERIF-041/050/053.

### 7.2 `verification.skip` permission is not enforced — ✅ **FIXED (2026-12-23)** · was P1
- **Wants:** Only holders of `verification.skip` (supervisor/admin) may bypass verification. (Spec roles.)
- **Was:** any caller could skip by omitting `challenge_id`, and a client could reuse an old challenge or another client's.
- **Fix:** transaction-service asks every client for a matching challenge; the gateway refuses employees without the permission. Tests: `TestExecute_ClientNeedsOwnVerificationForThisTransaction`, `TestTx_ExecutePayment_EmployeeNeedsSkipPermission`.
- **TC:** TC-VERIF-060/061/062.

### 7.3 Challenge submission has no caller-ownership check — ✅ **FIXED (2026-12-23)** · was P2 (security)
- **Wants:** Only the challenge's owner can submit a response to it.
- **Was:** any logged-in user could submit a code for any challenge id, in the web app and from a phone, and use up the owner's attempts.
- **Fix:** verification-service answers `404` to everyone but the owner, for submitting and for reading the status. The type of user is stored too, because the ids of clients and employees overlap. Tests: `verification-service ... TestChallenge_OnlyTheOwnerCanUseIt`, `TestVerification_OnlyTheOwnerCanSubmit`.
- **TC:** TC-VERIF-070.

### 7.4 Only `code_pull` verification method works — **MISSING** · P2
- **Wants:** Verification methods include `code_pull`, `qr_scan`, `number_match`, and `email`. (Spec enum `verification_method`.)
- **Current:** Only `code_pull` is creatable; `qr_scan`/`number_match`/`email` return `400`; the QR-verify endpoint is therefore unusable.
- **TC:** TC-VERIF-020/021/022/074. **Build:** the other challenge methods (or trim the enum to match reality).

### 7.5 Verification not required on all sensitive actions — **PARTIAL** · P2
- **Wants:** Verification is required for client-initiated money/limit actions — payments, transfers, and **limit changes**; `TODO_final` Quick Approve "se primenjuje na sve akcije koje zahtevaju verifikaciju". (Celina 2/3.)
- **Current:** Payments, transfers and changes of the limits by a client (`PUT /api/v3/me/accounts/:id/limits`) are gated; OTC exercise is not.
- **TC:** TC-VERIF gated-action matrix. **Build:** gate any other spec'd sensitive action.

### 7.6 Quick Approve from push — **MISSING** · P3 (if-time-permits)
- **Wants:** Approve a verification-required action directly from the **push notification** (no code typed); the request **expires after 5 minutes** with no response; applies to all verification actions. (`TODO_final` mobile item 7.)
- **Current:** Approximated by the biometric path only; there is no dedicated push-approve endpoint, and the mobile `ack` is delivery-only (not approval).
- **TC:** TC-VERIF-080/081/082, TC-MOBILE-023. **Build:** a push-approve action with a 5-minute expiry.

### 7.7 A fixed code passes every verification — ✅ **FIXED (2026-12-23)** · was P1
- **Was:** `111111` was accepted for every `code_pull` challenge, on every installation.
- **Fix:** the fixed code is off. It works only when `VERIFICATION_DEV_CODE` sets it, and verification-service then logs a warning at start. `scripts/init-env.sh` sets it for local use and the integration tests; compose defaults to empty and the Helm charts do not set it. Tests: `verification-service ... TestSubmitCode_DevCodeIsOffByDefault`, `TestSubmitCode_DevCode_Verifies`.

### 7.8 A payment to another bank needs no verification code — ✅ **FIXED (2026-12-23)** · was P1 (security)
- **Wants:** Every payment is confirmed with a code. (Celina 2 "Verifikacioni kod".)
- **Was:** `POST /me/payments` to another bank moved the money at once, without a code, and the payment was missing from the history.
- **Fix:** the payment is stored as `pending_verification`; `execute` starts the inter-bank protocol after the client's own code, and the result is copied back. A job in transaction-service finishes payments that were interrupted. The messages between the banks did not change. Tests: `transaction-service ... peer_payment_test.go`, `interbank-service ... initiate_repeated_test.go`, `TestPeerPayment_*`.

---

## 8. Mobile App (explicitly "if time permits")

### 8.1 Per-card transaction history — **MISSING** · P3
- **Wants:** Transaction history **per card**, paginated. (`TODO_final` mobile item 3 — "Istorijat za svaku karticu odvaja po stranici".)
- **Current:** History is per-account only; no per-card endpoint.
- **TC:** TC-MOBILE-006. **Build:** per-card, paginated transaction history.

### 8.2 30-day exchange-rate (kursna lista) history — **MISSING** · P3
- **Wants:** View the exchange-rate list over the **last 30 days** before transacting. (`TODO_final` mobile item 5.)
- **Current:** exchange-service stores only the current rate; no history.
- **TC:** TC-MOBILE-009. **Build:** persist daily rate snapshots + a 30-day history endpoint.

> Other mobile items from `TODO_final` (view cards + block, accounts + balances, menjačnica, current kursna lista, upcoming loan installment) **are** available through existing `/api/me/*` endpoints — see the matrix.

---

## Summary

Fixed since this list was written: 1.1, 2.1, 3.1, 3.4, 4.1, 4.2, 4.3, 4.4, 7.1, 7.2, 7.3, 7.7, 7.8.

Size is the estimated work: **S** up to a day, **M** a few days, **L** more than a week.

| Priority | S | M | L |
|---|---|---|---|
| **P1** (defense / money / security) | | | 6.1 |
| **P2** | 1.2, 1.3, 2.2, 3.2, 4.8, 5.2, 5.3 | 1.4, 1.5, 1.6, 4.5, 4.7, 4.9, 5.1, 6.2, 7.5 | 3.3, 7.4 |
| **P3** | 2.3, 2.4, 2.5, 4.6, 5.4, 6.3, 6.4 | 7.6, 8.1, 8.2 | |

For the exhaustive non-`covered` list (including pure test-coverage gaps not repeated here), see [`docs/test-plan/coverage-matrix.md` → Gap list](./test-plan/coverage-matrix.md).
