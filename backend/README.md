# Banking Platform Backend

Microservice backend for a bank: accounts, cards, payments, loans, currency exchange, securities
and OTC trading, and transfers between independent banks. Written in Go as a university team project.

## Architecture

Clients talk to one REST gateway. Behind it, services call each other over gRPC, publish events to
Kafka, and each keep their own PostgreSQL database.

```mermaid
flowchart LR
  Client["Web and iOS apps"] --> GW["api-gateway (REST)"]
  GW -- gRPC --> S["auth · user · client · account · card<br/>transaction · credit · exchange<br/>stock · verification · interbank"]
  S --> PG[("PostgreSQL per service")]
  S --> R[("Redis")]
  S -- events --> K{{"Kafka"}}
  K --> N["notification-service"]
  ST["stock-service"] --> I[("InfluxDB")]
  IB["interbank-service"] <--> Other["Other banks"]
```

| Service | Responsibility |
|---|---|
| `api-gateway` | REST API, authentication, permissions, rate limits |
| `auth-service` | Login, ES256 access tokens, sessions, mobile devices |
| `user-service`, `client-service` | Employees and their roles, bank clients |
| `account-service` | Accounts, balances, ledger |
| `transaction-service` | Payments, transfers, fees |
| `card-service`, `credit-service` | Cards, loans and installments |
| `exchange-service` | Currency exchange rates |
| `stock-service` | Securities, orders, portfolios, funds, OTC trading, tax |
| `interbank-service` | Protocol for transactions between banks |
| `verification-service`, `notification-service` | Transaction approval, email and in-app messages |

## Run it

You need Docker with the Compose plugin, and `openssl`.

```bash
scripts/init-env.sh
```

```bash
docker compose up -d --build
```

The API is at `http://localhost:8080`. The admin email and generated password are in `.env`.

To run two banks that trade with each other, use `scripts/init-env.sh --banks`, build the images
once with `docker compose build`, then run `docker compose up -d` in both `bank1/` and `bank2/`.

## Configuration

`scripts/init-env.sh` fills in every required value with a random one. Compose refuses to start if
any of them is missing. `.env` is ignored by git; keep it that way.

| Variable | Required | Purpose |
|---|---|---|
| `POSTGRES_PASSWORD` | yes | Password for the service databases |
| `PASSWORD_PEPPER` | yes | Mixed into passwords before hashing |
| `INFLUX_TOKEN`, `INFLUX_ADMIN_PASSWORD` | yes | Price history database |
| `GRAFANA_ADMIN_PASSWORD` | yes | Monitoring dashboard login |
| `ADMIN_PASSWORD` | yes | First admin and seeded test users |
| `ADMIN_EMAIL` | no | First admin's email |
| `JWT_EC_PRIVATE_KEY`, `JWT_EC_KID` | in production | Signs access tokens; without it, logins end on restart |
| `SMTP_*` | for email | Outgoing mail server and account |
| `ALPHAVANTAGE_API_KEY`, `EODHD_API_KEY`, `FINNHUB_API_KEY`, `ALPACA_API_*` | for live prices | Market data providers |
| `OWN_BANK_CODE`, `OWN_BANK_NAME`, `OWN_BANK_DISPLAY_NAME` | no | This bank's identity towards other banks |

To create a signing key:

```bash
openssl ecparam -genkey -name prime256v1 -noout | openssl pkcs8 -topk8 -nocrypt
```

## Tests

```bash
make test
```

`make test-integration` runs the end-to-end workflows against a running stack. Export
`ADMIN_PASSWORD` from its `.env` first.

## Documentation

- [REST API](docs/api/REST_API_v3.md)
- [System specification](docs/Specification.md)
- [Known gaps](docs/MISSING_FEATURES.md)

## Team

Built by a student team at RAF, Belgrade. The original repository is
[RAF-SI-2025/EXBanka-1-Backend](https://github.com/RAF-SI-2025/EXBanka-1-Backend). I wrote most of
the backend, across all services.
