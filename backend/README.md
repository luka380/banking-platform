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

The [main README](../README.md#run-it) starts the backend together with the web app. Run its commands,
and the ones below, in the root of the repository unless a step names another folder. To start only the
backend, name its last service:

```bash
docker compose up -d --build api-gateway seeder
```

The API is at `http://localhost:8080`. The admin email and generated password are in `.env`.

The databases use PostgreSQL 18, which cannot read volumes created by an earlier version. If you ran
this project before with PostgreSQL 17, the databases will not start until you remove the old volumes
with `docker compose down -v`. This deletes all local data.

### Two banks that trade with each other

1. Stop the main stack with `docker compose down`. It and `bank1` both use port 8080.
2. Create the settings with `scripts/init-env.sh --banks`, and build the shared images with
   `docker compose build`.
3. Run `docker compose up -d` in `backend/bank1/` and again in `backend/bank2/`. Bank 1 answers on port 8080,
   bank 2 on port 8081.
4. Register each bank with the other. Until then they reject each other's requests. Log in to each
   bank as its admin (`POST /api/v3/auth/login`, password in that bank's `.env`) and send
   `POST /api/v3/peer-banks` with the returned `access_token` as the bearer token:

| Send to | `bank_code` | `routing_number` | `base_url` |
|---|---|---|---|
| `http://localhost:8080` | `"222"` | `222` | `http://host.docker.internal:8081/api/v3/cross-bank-protocol` |
| `http://localhost:8081` | `"111"` | `111` | `http://host.docker.internal:8080/api/v3/cross-bank-protocol` |

Both requests also need `"active": true` and the same `api_token`, any random string of up to 72
characters, for example from `openssl rand -hex 32`.

## Configuration

`scripts/init-env.sh` fills in every required value with a random one. Compose refuses to start if
any of them is missing. `.env` is ignored by git; keep it that way.

| Variable | Required | Purpose |
|---|---|---|
| `POSTGRES_PASSWORD` | yes | Password for the service databases |
| `PASSWORD_PEPPER` | yes | Mixed into passwords before hashing |
| `CARD_ENCRYPTION_KEY` | yes | Encrypts the card numbers: 64 hexadecimal digits (`openssl rand -hex 32`). Card numbers cannot be read with another key |
| `INFLUX_TOKEN`, `INFLUX_ADMIN_PASSWORD` | yes | Price history database |
| `GRAFANA_ADMIN_PASSWORD` | yes | Monitoring dashboard login |
| `ADMIN_PASSWORD` | yes | First admin and seeded test users |
| `ADMIN_EMAIL` | no | First admin's email |
| `JWT_EC_PRIVATE_KEY`, `JWT_EC_KID` | in production | Signs access tokens; without it, logins end on restart |
| `SMTP_*` | for email | Outgoing mail server and account |
| `ALPHAVANTAGE_API_KEY`, `EODHD_API_KEY`, `FINNHUB_API_KEY`, `ALPACA_API_*` | for live prices | Market data providers |
| `MARKET_SIMULATOR_URL`, `MARKET_SIMULATOR_ADMIN_KEY` | for the `simulator` stock source | Address of the market simulator and its `ADMIN_API_KEY`, needed to register this bank there |
| `OWN_BANK_CODE`, `OWN_BANK_NAME`, `OWN_BANK_DISPLAY_NAME` | no | This bank's identity towards other banks |

To create a signing key:

```bash
openssl ecparam -genkey -name prime256v1 -noout | openssl pkcs8 -topk8 -nocrypt
```

The key has several lines. Put all of them in `.env` inside double quotes, and give the key any
fixed name so that existing logins stay valid after a restart:

```
JWT_EC_PRIVATE_KEY="-----BEGIN PRIVATE KEY-----
<key lines>
-----END PRIVATE KEY-----"
JWT_EC_KID=main-key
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

Built by a student team at RAF, Belgrade. Luka Savic built the backend. The original repository is
[RAF-SI-2025/EXBanka-1-Backend](https://github.com/RAF-SI-2025/EXBanka-1-Backend).
The [main README](../README.md#team) credits the whole team.
