# Chama Treasurer

Stores Safaricom Daraja C2B confirmation callbacks for the chama's Buy Goods
till in Supabase Postgres and exposes a read API for the Chama Android app.

See `docs/SPEC.md` for the full specification.

## Layout

- `pkg/config` – env var loading and validation (values are never logged).
- `pkg/payments` – payment model, amount/time/name parsing, summaries, date ranges.
- `pkg/daraja` – C2B callback decoding and the Daraja API client (OAuth,
  RegisterURL, sandbox Simulate).
- `pkg/store` – storage interface, Postgres (pgx) implementation and in-memory fake.
- `pkg/httpapi` – callback and read API HTTP handlers, plus lazy
  dependency wiring (`deps.go`) shared by Vercel and the dev server.
- `api/` – thin Vercel Go function entrypoints (`Confirm`, `Validate`,
  `Payments`, `Health`). No logic lives here.
- `cmd/devserver` – local HTTP server with the same routes as Vercel.
- `cmd/darajactl` – CLI to register callback URLs and simulate sandbox payments.
- `public/` – static landing page; `chama.apk` is copied in at release time.
- `migrations/` – SQL migrations (apply manually in Supabase).

## Configuration

Copy `.env.example` to `.env.local` and fill in real values. Never commit
`.env.local`.

## Development

```sh
gofmt -l .
go vet ./...
go test ./...
```

Postgres integration tests (need a disposable database):

```sh
TEST_DATABASE_URL=postgres://... go test -tags integration ./pkg/store/...
```

## Local dev server

The dev server reads the process environment only (it does not load
`.env.local` itself). Export the variables first, for example:

```sh
set -a; . ./.env.local; set +a
go run ./cmd/devserver          # listens on :8080, override with PORT=9000
```

Routes (same as production):

- `POST /hooks/c2b/{token}/confirmation` and `/validation` – Daraja callbacks
- `GET /api/payments?month=YYYY-MM` or `?from=YYYY-MM-DD&to=YYYY-MM-DD`
  with `Authorization: Bearer $APP_API_TOKEN`
- `GET /api/health` – `{"ok":true}`, no database access
- `/` – files from `./public` (run from the repo root)

Press Ctrl+C for a graceful shutdown.

## Registering callback URLs (darajactl)

```sh
go run ./cmd/darajactl register-url -dry-run            # print request, token redacted
go run ./cmd/darajactl register-url                     # RegisterURL v2
go run ./cmd/darajactl register-url -api-version v1     # fall back to v1
go run ./cmd/darajactl simulate -amount 10 -ref Test    # sandbox only
```

It targets `DARAJA_ENV` (default `sandbox`); `simulate` refuses to run
unless that is `sandbox`. The CLI never changes `DARAJA_ENV`. Callback URLs
are `$PUBLIC_BASE_URL/hooks/c2b/$CALLBACK_PATH_TOKEN/confirmation|validation`;
they must be https and must not contain `mpesa`, `safaricom`, `exe`, `exec`,
`cmd`, `sql` or `query` anywhere (including the domain).

## Android app

The treasurer app is a separate Go module in `app/` (module `chama/app`,
built with Fyne). It does not import the server module; its DTOs are copies
checked against `pkg/httpapi/testdata/payments_response.golden.json`.

Before a release, set `DefaultBaseURL` in `app/internal/ui/ui.go` to the
deployment's https URL. The treasurer enters the `APP_API_TOKEN` value in
the app's Settings tab; it is stored only in the app's preferences.

Desktop run (needs cgo plus X11/OpenGL dev libraries):

```sh
cd app && go run .
```

Checks:

```sh
cd app && gofmt -l . && go vet ./... && go test ./...
```

Android build (needs the `fyne` CLI, `go install fyne.io/tools/cmd/fyne@latest`,
and the Android NDK):

```sh
cd app
export ANDROID_NDK_HOME=/path/to/android-ndk
fyne package -os android/arm64
```

Copy the resulting `Chama.apk` to `public/chama.apk` and record its
`sha256sum` (see below).

## Deploying to Vercel

1. Apply `migrations/0001_create_payments.sql` in the Supabase SQL editor.
2. Set `DATABASE_URL`, `CALLBACK_PATH_TOKEN`, `APP_API_TOKEN`,
   `DARAJA_SHORTCODE` (and optionally `DARAJA_CALLBACK_SHORTCODES`) in the
   Vercel project settings.
3. Copy the release APK to `public/chama.apk` and replace
   `APK_SHA256_PLACEHOLDER` in `public/index.html` with its `sha256sum`.
4. Deploy. `vercel.json` rewrites `/hooks/c2b/:token/...` to the
   `api/c2b_confirm` and `api/c2b_validate` functions and serves
   `/chama.apk` as an Android package download.
5. Check `https://<domain>/api/health`, then run `darajactl register-url`
   with `PUBLIC_BASE_URL` set to the deployment's https URL.
