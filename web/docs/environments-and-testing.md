# Environments & How to Test

How the frontend chooses its backend, and how to run, build and test it.

## How the backend is chosen

1. The user can pick a backend on the login screen or in the sidebar: localhost, one of the hosted
   instances, or a custom URL. The choice is kept in the browser's `localStorage`, and it always wins.
2. Until the user picks one, the app uses the build-time default from `VITE_API_HOST`. Without that
   variable the default is `http://localhost:8080`.

The presets are in `src/lib/api/backendHost.ts`. `VITE_API_HOST` must be one of their addresses. Any
other value is ignored and the app uses localhost, so enter such an address as a custom URL instead,
or add a preset.

Requests go to `<host>/api/<version>`, where the version comes from `VITE_API_VERSION` (default `v3`).

## Commands

| Goal | Command |
|---|---|
| Develop | `npm run dev`, opens `http://localhost:5173` |
| Develop with another default backend | `VITE_API_HOST=<preset address> npm run dev` |
| Production build | `npm run build` |
| Preview the production build | `npm run build && npm run preview` |

## Change the default

No env files are committed except `.env.example`. To set your own values, copy it to `.env.local`,
which git ignores:

```sh
cp .env.example .env.local
```

A variable set on the command line takes precedence over `.env.local`. Vite reads these values when
it starts or builds, so restart the dev server after a change. They end up in the public JavaScript
bundle, so never put a password or key there.

## Tests

`npm test` runs the unit and component tests. They need neither a backend nor the dev server.

Cypress opens the app at `http://localhost:5173`, so the dev server must be running first:

```sh
npm run dev      # in one terminal
npm run cy:run   # in another, or npm run cy:open for the interactive runner
```

The tests intercept requests with the pattern `**/api/v3/...` and fake the responses. They need no
backend and work with any host.

## Check which backend is in use

Open DevTools → Network and look at the address of any `/api/v3/...` request. If it is not the one
you expect, check the backend selector: a saved choice overrides `VITE_API_HOST`.
