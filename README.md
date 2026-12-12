# Chama Treasurer

Stores Safaricom Daraja C2B confirmation callbacks for the chama's Buy Goods
till in Supabase Postgres and exposes a read API for the Chama Android app.

See `docs/SPEC.md` for the full specification.

## Layout

- `pkg/config` – env var loading and validation (values are never logged).
- `pkg/payments` – payment model, amount/time/name parsing, summaries, date ranges.
- `pkg/members` – chama/member model, name normalization, payment-to-member
  matching and the per-member ledger (pure, no I/O).
- `pkg/daraja` – C2B callback decoding and the Daraja API client (OAuth,
  RegisterURL, sandbox Simulate).
- `pkg/store` – storage interfaces (payments `Store`, chama/member/link
  `Registry`), Postgres (pgx) implementation and in-memory fake.
- `pkg/httpapi` – callback, read and registry API HTTP handlers, plus lazy
  dependency wiring (`deps.go`) shared by both servers.
- `pkg/server` – the routes (`NewMux`), the APK download handler, `$PORT`
  handling and graceful shutdown, shared by both servers.
- `main.go` – the production server Vercel runs (Go preset). It embeds
  `public/` and listens on `$PORT` (default 3000). Keep it thin.
- `cmd/devserver` – local HTTP server with the same routes, serving
  `./public` from disk on `$PORT` (default 8080).
- `cmd/darajactl` – CLI to register callback URLs and simulate sandbox payments.
- `cmd/apkmanifest` – release-build helper that patches the APK's binary
  `AndroidManifest.xml` (stdlib only, see "Release build").
- `scripts/` – `create-release-keystore.sh` and `build-apk.sh` for the
  Android release build (excluded from Vercel uploads).
- `public/` – static landing page and the release `chama.apk` (committed to
  git), both embedded into the root server binary via `//go:embed public`.
- `migrations/` – SQL migrations (apply manually in Supabase).

## Configuration

Copy `.env.example` to `.env` and fill in real values. Never commit `.env`
(it is gitignored and excluded from Vercel uploads by `.env*`).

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
`.env` itself). Export the variables first, for example:

```sh
set -a; . ./.env; set +a
go run ./cmd/devserver          # listens on :8080, override with PORT=9000
```

Routes (same as production):

- `POST /hooks/c2b/{token}/confirmation` and `/validation` – Daraja callbacks
- `GET /api/payments?month=YYYY-MM` or `?from=YYYY-MM-DD&to=YYYY-MM-DD`
  with `Authorization: Bearer $APP_API_TOKEN` (payments matched to members)
- `GET`/`PUT /api/chama`, `GET`/`POST /api/members`,
  `PATCH /api/members/{id}`, `PUT`/`DELETE /api/payments/{trans_id}/link`
  – chama setup, members and manual links (same bearer token; see
  `docs/SPEC.md` T20)
- `GET /api/health` – `{"ok":true}`, no database access
- `GET /chama.apk` – the APK as an Android package download (404 if absent)
- `GET /` – files from `./public` (run from the repo root)

Press Ctrl+C for a graceful shutdown.

## Local server (Vercel parity)

The root `main.go` is exactly what Vercel runs: `public/` is embedded at
build time and it listens on `$PORT`. Like the dev server it only reads the
process environment:

```sh
set -a; . ./.env; set +a; PORT=3000 go run .
```

`/api/health` and the landing page work without any env vars; the callback
and read routes return a generic 500 until their variables are set.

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

The server address defaults to `https://chama-alpha.vercel.app`
(`DefaultBaseURL` in `app/internal/ui/ui.go`) and is pre-filled on first
run. The treasurer enters the `APP_API_TOKEN` value in the app's Settings
tab; it is stored only in the app's preferences. The 1.0.0 placeholder
address (`https://YOUR-VERCEL-DOMAIN.vercel.app`) counts as not configured.

### Members and matching

Payments are matched to chama members by name each time they are loaded,
so changes to the member list apply to past payments too.

1. Open the **Members** tab and tap **Set up chama**: enter the chama
   name and, optionally, the monthly contribution in KES.
2. Tap **Add member** for each member, using the name as M-Pesa shows it
   (word order, case and initials do not matter). Adding a second member
   with the same name asks for confirmation.
3. In **Payments** each row shows how it matched: "→ Name" (automatic),
   "✓ Name" (linked by hand), "Unmatched", "Ambiguous: link manually" or
   "Not a member". Choose **Needs attention** to see only the payments
   that need a decision, and tap a payment to pick its member, mark it as
   not a member, or go back to automatic matching.
4. **Totals** shows **By member** (with expected and behind/ahead amounts
   for a whole month when a contribution is set) or **By payer name**.
5. Members who leave can be archived (tap the member): their past
   payments stay theirs, later ones no longer match them. Tick **Show
   archived** to see and unarchive them.

Desktop run (needs cgo plus X11/OpenGL dev libraries):

```sh
cd app && go run .
```

Checks:

```sh
cd app && gofmt -l . && go vet ./... && go test ./...
```

### Release build

Needs the `fyne` CLI v1.7.5 (`go install fyne.io/tools/cmd/fyne@v1.7.5`),
the Android SDK with `build-tools/35.0.0` and `platforms/android-35`, NDK
`30.0.16248370`, and a JDK (`keytool`). Paths default to `~/Android/Sdk`
and `~/go/bin/fyne`; override with `ANDROID_HOME`, `ANDROID_NDK_HOME` and
`FYNE`.

Once, create the release signing key:

```sh
scripts/create-release-keystore.sh
```

It writes `~/.config/chama/release.keystore` and
`~/.config/chama/release.keystore.pass` (directory 700, files 600; override
the directory with `CHAMA_KEY_DIR`) and prints the certificate SHA-256. It
refuses to overwrite an existing key. Back up both files offline right away:
without them no update can be signed and every user would have to uninstall
and reinstall. Never commit them (`*.keystore` and `*.jks` are gitignored).

Each release, bump `Version` and `Build` in `app/FyneApp.toml`, then:

```sh
scripts/build-apk.sh
```

The script checks the tools, key file permissions and fyne version, runs the
app checks and the `cmd/apkmanifest` tests, then runs `fyne package`,
patches the manifest, runs `zipalign` and signs with `apksigner` (v1, v2,
v3). It fails unless `aapt dump badging` shows the expected package,
version code and name, `minSdkVersion` 21, `targetSdkVersion` 35, the
INTERNET permission and no `application-debuggable`; `apksigner verify`
passes with v2, the signer is not the gomobile debug key and its SHA-256
matches the keystore; and every `LOAD` segment of the native library is
aligned to at least 16 KB. It copies the result to `public/chama.apk` and
prints its sha256 and the certificate SHA-256. `fyne package` increments
`Build` in `FyneApp.toml`; the script restores the file afterwards.

Why the patch step: `fyne package` (tools v1.7.5) always writes
`targetSdkVersion` 29 and `android:debuggable="true"`, and rejects a
hand-written `<uses-sdk>`. `cmd/apkmanifest` changes those two fixed-width
values in the binary manifest in place (target 35, debuggable false),
checks `minSdkVersion` is 21, and drops the gomobile debug signature so the
APK can be signed with the release key.

Release order for 1.2.0 (members and matching): 1) apply
`migrations/0002_members.sql` in Supabase, 2) deploy the server, 3) build
and publish APK 1.2.0 with `scripts/build-apk.sh` and update the sha256 in
`public/index.html`. The 1.2.0 app needs the new server endpoints; 1.1.0
keeps working against the new server.

Upgrading from 1.0.0: version 1.0.0 was signed with the gomobile debug key
and 1.1.0 with the release key, so Android refuses to update over it.
Treasurers must uninstall 1.0.0 first and enter their token again.

## Deploying to Vercel

The Vercel project uses the **Go** framework preset: Vercel builds the root
`main.go` into one long-running server and routes every request to it on
`$PORT`. There are no `api/` functions, rewrites, build command or output
directory; `vercel.json` only sets the `/chama.apk` download headers (the
server sets the same headers itself). The `go 1.25.0` directive in `go.mod`
is accepted by Vercel.

1. Apply `migrations/0001_create_payments.sql` in the Supabase SQL editor,
   then apply `migrations/0002_members.sql` after 0001, before deploying
   (a server without these tables answers `GET /api/payments` with 500).
2. In the Vercel project settings, set the framework preset to **Go** and
   leave the build command, output directory and install command empty.
3. Set `DATABASE_URL`, `CALLBACK_PATH_TOKEN`, `APP_API_TOKEN`,
   `DARAJA_SHORTCODE` (and optionally `DARAJA_CALLBACK_SHORTCODES`) in the
   Vercel project settings.
4. Turn **Deployment Protection** (Vercel Authentication) off for the
   environment Daraja calls. Safaricom cannot log in to Vercel, so protected
   deployments answer its callbacks with 401 and payments are never stored.
5. Build the release APK with `scripts/build-apk.sh` (it writes
   `public/chama.apk`) and put the printed sha256 (and, if the key changed,
   the certificate SHA-256) in the "Verify the download" section of
   `public/index.html`. Commit `public/chama.apk`: it is tracked in git, so Git-triggered
   deploys include it, and the build embeds it into the server binary via
   `//go:embed public`. Each new APK version grows the repository by about
   30 MB; consider publishing APKs as GitHub Releases later.
6. Deploy, then check `https://<domain>/api/health` and run
   `darajactl register-url` with `PUBLIC_BASE_URL` set to the deployment's
   https URL.
