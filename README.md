# Banking Platform

A bank made of a Go microservice backend, a React web app and a SwiftUI iOS app. Clients manage
accounts, cards, payments, loans and investments; employees run the bank from the same web app.
Payments and transfers are approved on the phone. Several banks can run side by side and send money
to each other.

![Client home page in the web app](docs/images/web-home.png)

| Price history | Accounts on iOS | Approving a payment | Portfolio |
|---|---|---|---|
| ![Price chart of a stock](docs/images/web-stock.png) | ![Accounts in the iOS app](docs/images/ios-home.png) | ![Payment approval in the iOS app](docs/images/ios-approve.png) | ![Portfolio in the iOS app](docs/images/ios-portfolio.png) |

## Architecture

```mermaid
flowchart LR
  Web["Web app<br/>React"] --> GW
  iOS["iOS app<br/>SwiftUI"] -- "requests signed<br/>by the device" --> GW
  GW["api-gateway<br/>REST"] -- gRPC --> Core
  subgraph Core["Services"]
    direction TB
    A["auth · user · client · verification"]
    B["account · card · transaction · credit · exchange"]
    C["stock: orders, portfolios, funds, OTC, tax"]
    D["interbank"]
  end
  Core --> PG[("PostgreSQL<br/>one per service")]
  Core --> RD[("Redis")]
  C --> IF[("InfluxDB<br/>price history")]
  Core -- events --> K{{"Kafka"}} --> N["notification<br/>email and in-app"]
  D <--> Other["Other banks"]
  Core -.-> M["Metrics and logs<br/>Prometheus · Loki · Grafana"]
```

| Folder | Contents |
|---|---|
| [`backend/`](backend/README.md) | Go services, their databases and the end-to-end tests |
| [`web/`](web/README.md) | Web app for clients and employees |
| [`ios/`](ios/README.md) | iOS app for clients |
| [`deploy/`](deploy/README.md) | Helm charts and Flux configuration for Kubernetes |

## Run it

You need Docker with the Compose plugin and `openssl`. The running bank uses about 2 GB of memory. The
first build takes a while.

These ports must be free: 5173 and 8080 for the bank, and for the developer tools, which only this
computer can reach, 3001, 3100, 5432 to 5443, 6379, 8086, 9090, 9092, 9094, 9100 to 9112 and 50051 to
50062. If a program uses one of them, change the first number of that port in
[`backend/docker-compose.yml`](backend/docker-compose.yml).

```bash
scripts/init-env.sh
```

```bash
docker compose up -d --build
```

The web app is at `http://localhost:5173` and the API at `http://localhost:8080`. These users are
created during the first start, all with the password `ADMIN_PASSWORD` from `.env`. That takes about
two minutes, and until then every login fails. Wait before you try again: five failed logins within
15 minutes lock an address for 30 minutes.

| Email | Role |
|---|---|
| `admin+testadmin@admin.com` | Administrator |
| `admin+testsupervisor@admin.com` | Supervisor: approves orders, manages funds and taxes |
| `admin+testagent@admin.com` | Agent: trades for the bank within a limit |
| `admin+testclient@admin.com`, `testclient2`, `testclient3` | Clients |

Clients start without accounts. Log in as the administrator and open some under Accounts, with a
starting balance.

A payment or transfer waits for the client's approval. Approve it in the [iOS app](ios/README.md), or
type the development code `111111` in the web app. No email leaves the machine for these users: the
code that activates a phone is printed in the log of the notification service.

```bash
docker compose logs notification-service
```

`docker compose down -v` stops everything and deletes the data. Running two banks that trade with each
other is described in the [backend README](backend/README.md#two-banks-that-trade-with-each-other).

## Configuration

`scripts/init-env.sh` writes `.env` with random values for everything that is required. Git ignores the
file; keep it that way.

| Variable | Required | Purpose |
|---|---|---|
| `POSTGRES_PASSWORD`, `PASSWORD_PEPPER` | yes | Databases and password hashing |
| `CARD_ENCRYPTION_KEY` | yes | Encrypts the card numbers in the database |
| `INFLUX_TOKEN`, `INFLUX_ADMIN_PASSWORD` | yes | Price history database |
| `GRAFANA_ADMIN_PASSWORD` | yes | Monitoring at `http://localhost:3001` |
| `ADMIN_PASSWORD` | yes | The users above |
| `JWT_EC_PRIVATE_KEY`, `JWT_EC_KID` | in production | Signs access tokens; without them, logins end on restart |
| `SMTP_*` | for email | Outgoing mail |
| Market data keys | for live prices | Without them, prices are generated |

The [backend README](backend/README.md#configuration) lists every variable, and the
[web README](web/README.md#configuration) the ones for the web build.

## Tests

| Where | Command | What it checks |
|---|---|---|
| `backend/` | `make ci-test` | Unit tests of every service |
| `backend/` | `make test-integration` | Workflows against the running bank |
| `backend/` | `make test-integration-destructive` | Switch of the stock source; deletes orders and holdings |
| `web/` | `npm test` | Components and API adapters |
| `web/` | `npm run cy:run` | Pages in a browser, with a faked backend |

The integration tests need `ADMIN_PASSWORD` from `.env` in the environment, and they log in far more
often than a person. Start the bank with a higher limit first:

```bash
RATE_LIMIT_LOGIN_PER_5MIN=100000 RATE_LIMIT_GLOBAL_PER_MIN=1000000 RATE_LIMIT_RESET_PER_5MIN=100000 docker compose up -d
```

GitHub Actions runs the unit and integration tests, the web checks and the chart checks on every push.
It does not build the iOS app.

## Limits

- This is a university project, not a certified bank. `scripts/init-env.sh` prepares it for local use:
  it sets `VERIFICATION_DEV_CODE`, a fixed code that approves every payment. Leave that variable empty
  anywhere else.
- Behind a proxy, set `TRUSTED_PROXIES` to its address or network. The login limit counts per client, and the
  gateway takes `X-Forwarded-For` from no one else.
- The iOS app has no tests.
- A payment to another bank stays in one currency, and only the bank of the sender charges a fee: the
  protocol between the banks has no field for a rate or a fee of the receiving bank.
- [Known gaps](backend/docs/MISSING_FEATURES.md) lists what the specification asks for and the project
  does not have yet.

## Team

Built by a student team at RAF, Belgrade:

| Part | Built by | Original repository |
|---|---|---|
| Backend | Luka Savic | [EXBanka-1-Backend](https://github.com/RAF-SI-2025/EXBanka-1-Backend) |
| Web frontend | Mihajlo Matic, Nevena Toroman, Marija Simic | [EXBanka-1-Frontend](https://github.com/RAF-SI-2025/EXBanka-1-Frontend) |
| iOS app | Luka Savic, Marija Simic | [EXBanka-1-Mobile](https://github.com/RAF-SI-2025/EXBanka-1-Mobile) |
| CI/CD and deployment | Luka Savic, Vasilije Lupsic | [EXBanka-1-Infrastructure](https://github.com/RAF-SI-2025/EXBanka-1-Infrastructure) |
