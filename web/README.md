# Banking Platform Web

Web client for a bank: accounts, cards, payments, loans, currency exchange, securities and OTC
trading, for both clients and employees. Built as a university team project on top of
the banking platform backend.

**Stack:** React 19, TypeScript, Vite, Redux Toolkit, TanStack Query, Tailwind CSS, Jest, Cypress.

## Run it

`docker compose up` in the root of the repository already serves the built app at
`http://localhost:5173` ([main README](../README.md#run-it)). To work on it, stop that container with
`docker compose stop web`. You need Node 24.

```bash
npm ci
```

```bash
npm run dev
```

The app opens at `http://localhost:5173`. Log in with the admin email and password from the
`.env` file in the root of the repository.

## Configuration

No secrets are needed. Everything prefixed `VITE_` ends up in the public JavaScript bundle, so never
put a password or key there.

| Variable | Default | Purpose |
|---|---|---|
| `VITE_API_HOST` | `http://localhost:8080` | Backend used until the user picks another one. Must be a preset from `src/lib/api/backendHost.ts` |
| `VITE_API_VERSION` | `v3` | REST API version |

Set them in `.env.local`, which git ignores, or as environment variables at build time. See
`.env.example`.

## Checks

| Command | What it does |
|---|---|
| `npm test` | Unit and component tests |
| `npm run lint` | ESLint |
| `npm run build` | Type check and production build |
| `npm run cy:run` | Cypress end-to-end tests |

Cypress opens the app at `http://localhost:5173`, so keep `npm run dev` running in another terminal
while it runs. The tests fake the backend responses, so stop a backend on port 8080 first: it would
reject the fake logins.

## Team

Built by a student team at RAF, Belgrade. Mihajlo Matic, Nevena Toroman and Marija Simic built the web
frontend. The original repository is [RAF-SI-2025/EXBanka-1-Frontend](https://github.com/RAF-SI-2025/EXBanka-1-Frontend).
The [main README](../README.md#team) credits the whole team.
