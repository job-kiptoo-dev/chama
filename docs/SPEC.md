# Chama Treasurer v1 — Approved Spec

Approved by the user on 2026-12-11. Approved choices: a Refresh button
instead of pull-to-refresh, CSV saved through the system file dialog, and
login with a single bearer token.

## Problem
The treasurer scrolls through M-Pesa SMS to work out who paid. Instead,
Safaricom Daraja C2B callbacks on the chama's Buy Goods till will be stored
in Supabase Postgres, and a Fyne Android app will show the payments and
totals. A static landing page lets people download the APK.

## Architecture
```
Customer pays Till -> Daraja --POST--> https://<domain>/hooks/c2b/<TOKEN>/confirmation
                                        (root main.go Go server on Vercel; pkg/server mux)
                                              | validate token, payload, shortcode
                                              v
                                       Supabase Postgres (payments, PK trans_id, RLS on, no policies)
                                              ^
Fyne app --GET /api/payments?from&to  (Bearer APP_API_TOKEN)  (Go read API; aggregation in Go)
Landing page public/index.html (embedded) -> /chama.apk (committed, embedded via //go:embed public)
Local CLI cmd/darajactl: OAuth -> RegisterURL (v2, v1 fallback flag), sandbox Simulate
```

## Constraints
- Go. Server module `chama` at the repo root; its only dependency is
  `github.com/jackc/pgx/v5`. Keep the `go` directive at the lowest version
  the code needs, not 1.27, because Vercel may not support 1.27. The
  current `go 1.25.0` directive is accepted by Vercel.
- The app is a SEPARATE module `chama/app` under `app/`, built with
  `fyne.io/fyne/v2` (latest v2.x, pinned). Keep its logic in packages
  that don't import Fyne.
- Vercel layout (Go preset, see T18): the root `main.go` (`package main`)
  is the only entrypoint Vercel builds. It stays thin: it embeds `public/`,
  reads `$PORT` and calls `pkg/server`. All routing, the APK handler and
  graceful shutdown live in `pkg/server`, which `cmd/devserver` also uses.
  There is no `api/` directory. Shared code lives in `pkg/`, not
  `internal/`.
- Secrets come only from env vars, validated through an injectable lookup
  `func(string) string`. Error messages name the variable and never
  include its value. Write `.env.example` with placeholders only.
- Tests are colocated `_test.go` files. They must make no network calls
  and never touch a real database; use fakes and `httptest`. Any
  Postgres test goes behind `//go:build integration` and reads
  `TEST_DATABASE_URL`.
- Handle every error explicitly; no silent catches.
- Verify: `gofmt -l .` prints nothing, `go vet ./...` is clean and
  `go test ./...` passes. Run all three at the root and again in `app/`.

## Env vars
| Var | Rule | Used by |
|---|---|---|
| DATABASE_URL | required (Supabase pooler :6543) | server, devserver |
| CALLBACK_PATH_TOKEN | `^[0-9a-f]{64}$` | callbacks, darajactl |
| APP_API_TOKEN | len >= 32 | read API |
| DARAJA_SHORTCODE | digits | darajactl, callbacks, registry API (chama short code) |
| DARAJA_CALLBACK_SHORTCODES | optional comma list of digits; default = DARAJA_SHORTCODE | callbacks, registry API (first entry if DARAJA_SHORTCODE unset) |
| DARAJA_ENV | `sandbox`/`production`, default sandbox | darajactl |
| DARAJA_CONSUMER_KEY / DARAJA_CONSUMER_SECRET | required for darajactl only | darajactl |
| PUBLIC_BASE_URL | must be https:// | darajactl |

## Daraja facts (from memory; keep these configurable)
- OAuth: `GET {base}/oauth/v1/generate?grant_type=client_credentials` with
  Basic auth (key:secret). Returns `{access_token, expires_in}`.
- Base URLs: sandbox `https://sandbox.safaricom.co.ke`, production
  `https://api.safaricom.co.ke`.
- RegisterURL: `POST {base}/mpesa/c2b/v2/registerurl` (v1:
  `/mpesa/c2b/v1/registerurl`). Body:
  `{ShortCode, ResponseType:"Completed", ConfirmationURL, ValidationURL}`.
- Simulate (sandbox only): `POST {base}/mpesa/c2b/v1/simulate` with
  `{ShortCode, CommandID:"CustomerBuyGoodsOnline", Amount, Msisdn:"254708374149", BillRefNumber}`.
- Callback fields (all strings): TransactionType, TransID, TransTime
  (yyyyMMddHHmmss, EAT UTC+3), TransAmount ("10.00"), BusinessShortCode,
  BillRefNumber, InvoiceNumber, OrgAccountBalance, ThirdPartyTransID,
  MSISDN (masked), FirstName, MiddleName, LastName.
- Validation response: `{"ResultCode":"0","ResultDesc":"Accepted"}`.
  Confirmation response: `{"ResultCode":0,"ResultDesc":"Success"}`.
- URL paths must not contain: mpesa, safaricom, exe, exec, cmd, sql, query.

## Layout
```
go.mod  main.go  main_test.go  .env.example  .gitignore  .vercelignore  vercel.json  README.md
pkg/server (server.go: NewMux, APK handler, ListenAddr, Serve)
pkg/config  pkg/payments  pkg/daraja (callback.go, client.go, testdata/)
pkg/members (doc.go model, names.go, match.go, ledger.go; pure, no I/O)
pkg/store (store.go Store, registry.go Registry/Backend, postgres.go, postgres_registry.go,
           fake.go, fake_registry.go, postgres_integration_test.go)
pkg/httpapi (callbacks.go, read.go, registry.go, jsonio.go, auth.go, deps.go,
             testdata/{payments_response,payments_with_members,chama_response,members_response}.golden.json)
cmd/darajactl  cmd/devserver  cmd/apkmanifest (main.go, manifest.go, apk.go, testdata/)
scripts/create-release-keystore.sh  scripts/build-apk.sh
migrations/0001_create_payments.sql  migrations/0002_members.sql
public/index.html  public/chama.apk   (APK committed to git; both embedded via //go:embed public)
app/ go.mod FyneApp.toml Icon.png main.go internal/{client,csvexport,period,money,ui}
```
`.gitignore`: `.env*` except `!.env.example`, `*.keystore`, `*.jks`,
`app/*.apk`, `app/*.aab`. `public/chama.apk`
is committed (about 30 MB per new version; consider GitHub Releases later).
`.vercelignore`: `app/`, `api/`, `cmd/`, `migrations/`, `docs/`, `scripts/`, `.env*`
(except `!.env.example`), `*.keystore`, `*.jks`. It must not exclude
`main.go`, `go.mod`, `go.sum`, `pkg/` or `public/`.

## Tasks

### T1 Scaffold
- Run `git init` and `go mod init chama`.
- Create `.gitignore`, `.env.example`, `.vercelignore`, `README.md` and
  `vercel.json`.

### T2 pkg/config
- Loaders `LoadCallbacks(lookup)`, `LoadRead(lookup)` and `LoadCLI(lookup)`.
  Each returns a typed struct, or an error listing every bad var by NAME
  only.
- Table tests, including one that checks error messages never contain
  the values.

### T3 pkg/payments
- `Payment{TransID, TransactionType, AmountCents int64, TransTime time.Time, ShortCode, BillRef, FirstName, MiddleName, LastName, PayerName, PayerKey, MSISDN}`.
- `ParseAmount` uses exact decimal parsing into cents, with no floats.
  - Accept commas.
  - Reject values <= 0, more than 2 decimal places, exponent forms and
    anything non-numeric.
- `ParseTransTime` uses `ParseInLocation("20060102150405", EAT)`, where
  `EAT = time.FixedZone("EAT", 3*3600)`.
- `NormalizeName(first, middle, last)`:
  - Trim the parts, collapse whitespace and join them.
  - `PayerName` is title-cased; empty becomes "Unknown".
  - `PayerKey` is upper-cased.
- `ValidateTransID`: `^[A-Z0-9]{8,20}$`.
- `Summarize(list)` returns `{TotalCents, Count, ByPayer []{Name, TotalCents, Count}}`:
  - Group by PayerKey.
  - Sort by total descending, then name ascending.
- Range helpers:
  - Parse `from`/`to` `YYYY-MM-DD` (inclusive, EAT) or `month=YYYY-MM`.
  - The default is the current EAT month.
  - The span is at most 366 days, and `from` must not be after `to`.
  - Return the half-open range [from, to+1day).

### T4 pkg/daraja/callback.go
- `C2BCallback` with JSON tags.
- `Decode(r, maxBytes)` allows unknown fields.
- `ToPayment(allowed []string)` returns typed `ErrInvalidPayload` or
  `ErrShortcodeNotAllowed`.
- Fixtures in `testdata/`: a valid v2 payload, FirstName only, missing
  TransID, bad amount, wrong shortcode and extra fields.
- Implemented: `StorageSafeJSON(raw)` (`sanitize.go`) makes the raw body
  storable as jsonb so a valid payment is never lost to a jsonb error.
  Bodies with `\u0000`, lone UTF-16 surrogate escapes or invalid UTF-8 are
  decoded and re-encoded (bad text becomes U+FFFD, NULs are removed,
  numbers keep their text). If cleaning makes two keys of one object
  collide, or there is trailing data, the body is rejected with
  `ErrInvalidPayload` instead of letting one value win.

### T5 migrations/0001_create_payments.sql
- Columns: `trans_id text pk`, `transaction_type`,
  `amount_cents bigint not null check > 0`, `trans_time timestamptz not null`,
  `business_short_code text not null`, `bill_ref_number`, `first_name`,
  `middle_name`, `last_name`, `payer_name not null`, `payer_key not null`,
  `msisdn`, `raw jsonb not null`, `received_at timestamptz default now()`.
- Index on `(trans_time desc, trans_id desc)`.
- Enable RLS with no policies.
- Idempotent: use `if not exists`.

### T6 pkg/store
- Interface:
  - `InsertIfAbsent(ctx, p, raw []byte) (inserted bool, err error)`
  - `ListRange(ctx, from, to time.Time, limit int) ([]payments.Payment, error)`
- Postgres implementation:
  - `pgxpool` with `QueryExecModeSimpleProtocol` and MaxConns 2.
  - Inserts use `ON CONFLICT (trans_id) DO NOTHING`.
  - Lists are ordered by `trans_time desc, trans_id desc`.
- An in-memory fake with the same semantics, plus tests.

### T7 pkg/httpapi/callbacks.go
- Checks, in order:
  - POST only; otherwise 405.
  - The `token` query param is compared in constant time; a mismatch
    returns 404.
  - `MaxBytesReader` at 64KB.
- Confirm handler responses:
  - Invalid payload: 400. Log the reason, not the payload.
  - Disallowed shortcode: 200 with Success, not stored, logged as a warning.
  - Duplicate: 200.
  - Store error: 500.
  - Success: 200 `{"ResultCode":0,"ResultDesc":"Success"}`.
- Validate handler: same checks, returns Accepted, never stores.
- Implemented: Confirm stores the `StorageSafeJSON` output (logging a
  warning when it was sanitised; an unstorable body is a 400), and each
  store call runs under an 8s timeout (`storeTimeout`); a timeout gives
  the normal 500 internal-error response.
- Use `log/slog`.
- Tests cover every branch, including that a repeated callback leaves
  exactly one row.

### T8 pkg/httpapi/read.go, auth.go
- Bearer auth: compare SHA-256 digests with `subtle.ConstantTimeCompare`.
  A failure returns 401 with a `WWW-Authenticate: Bearer` header.
- `GET /api/payments`:
  - Bad range: 400.
  - Fetch with limit cap+1 (cap 5000). If more than the cap come back,
    return 422 `{"error":"range too large; narrow the filter"}`.
  - Set `Cache-Control: no-store`.
- JSON contract, kept as a golden file:
```json
{"from":"2026-12-01","to":"2026-12-31","total_cents":0,"count":0,
 "by_payer":[{"name":"","total_cents":0,"count":0}],
 "payments":[{"trans_id":"","name":"","amount_cents":0,"trans_time":"2026-12-01T09:00:00+03:00","short_code":""}]}
```

### T9 Vercel wrappers (superseded by T18)
- `pkg/httpapi/deps.go` builds the config, store and handlers lazily
  with `sync.Once`. If init fails, respond 500 with a generic body.
- `api/*.go` are thin wrappers. `Health` returns `{"ok":true}` without
  touching the DB.
- `vercel.json` rewrites:
  - `/hooks/c2b/:token/confirmation` -> `/api/c2b_confirm?token=:token`
  - `/hooks/c2b/:token/validation` -> `/api/c2b_validate?token=:token`
- Headers for `/chama.apk`: Content-Type
  `application/vnd.android.package-archive`, and an attachment
  Content-Disposition.

### T10 cmd/devserver (superseded by T18)
- A local `net/http` mux on `:8080` that wires the same handlers.
- It includes the `/hooks/c2b/{token}/...` routes.

### T11 pkg/daraja/client.go + cmd/darajactl
- Client methods `Token`, `RegisterURL(version v2|v1)` and `Simulate`.
  - 15s timeouts.
  - On a non-2xx response, the error includes Safaricom's `errorMessage`.
- `darajactl register-url [-api-version] [-dry-run]`. Dry-run redacts the
  token to its first 4 chars.
- `darajactl simulate` refuses unless `DARAJA_ENV=sandbox`. The CLI never
  writes `DARAJA_ENV`.
- Tests use an `httptest` fake Daraja.

### T12 public/index.html
- A static, mobile-friendly page with:
  - the app name and a description
  - a "Download for Android" button linking to `/chama.apk`
  - a SHA-256 placeholder
  - sideload steps
  - a note that a treasurer token is needed

### T13–T16 Fyne app (`app/`)
- **FyneApp.toml:** ID `ke.chama.treasurer`, Name `Chama`, Version `1.2.0`
  (Build 4 since T20; 1.1.0 Build 3 in T19, 1.0.0 before).
- **`internal/client`:** `Fetch(ctx, from, to)` returns a `Report`.
  - Errors: `ErrUnauthorized` (401), `ErrRangeTooLarge` (422).
  - The base URL must be https, except localhost/127.0.0.1.
  - Contract test against the server's golden file.
- **`internal/period`:** presets for this month, last month, a custom month
  and a custom range.
- **`internal/money`:** `FormatKES(cents)` returns "KES 1,234.50".
- **`internal/csvexport`:**
  - Header `trans_id,date,name,amount_kes,short_code`, then a blank line,
    then per-payer totals.
  - Guard against formula injection: prefix `'` when a cell starts with
    `= + - @`.
  - Filename `chama-payments-<from>_<to>.csv`.
- **`internal/ui`:**
  - Settings: base URL (pre-filled with `DefaultBaseURL`, see T19), a
    password entry for the token stored in Preferences, and a Test
    connection button.
  - Payments tab: period selector, Refresh, Export, a total header and a
    list.
  - Totals tab.
  - Behaviour:
    - Auto-fetch on open and whenever the filter changes.
    - Network calls run in goroutines, with UI updates through `fyne.Do`.
    - A 401 sends the user to Settings.
    - Export uses `dialog.ShowFileSave`.

### T17 Android build (orchestrator, superseded by T19)
- Build with `fyne package -os android/arm64`.
- Check that the INTERNET permission is present.
- Copy the APK to `public/chama.apk` and record its sha256.

### T18 Vercel Go server (2026-12-11)
- Why: the Vercel project uses the "go" framework preset, which runs one
  long-running server from the root `main.go` on `$PORT`. The legacy
  `api/*.go` functions with `framework: null` produced an empty build.
- `pkg/server`:
  - `Handlers{Confirm, Validate, Payments, Health}`; `FromDeps(d)` wires
    them to `httpapi.Deps` (Health is `httpapi.Health`).
  - `NewMux(h, static fs.FS)` routes:
    - `POST /hooks/c2b/{token}/confirmation` and `/validation`; the path
      token is copied into the `token` query param, overriding any
      client-supplied `?token=`.
    - `GET /api/payments`, `GET /api/health` (HEAD also reaches it).
    - `GET /chama.apk`: missing -> plain 404 without APK headers; other
      stat errors -> 500 (logged); present -> Content-Type
      `application/vnd.android.package-archive`, Content-Disposition
      `attachment; filename="chama.apk"`, served with `http.ServeFileFS`
      (HEAD and Range supported).
    - `GET /` -> static files (`index.html` at `/`). `POST /` is 405 and a
      GET on a hook path is 404.
    - The old `/api/c2b_confirm?token=` and `/api/c2b_validate` routes and
      the `vercel.json` rewrites are gone.
  - `ListenAddr(lookup, defaultPort)` returns `":$PORT"`.
  - `Serve(ctx, srv, ln, shutdownTimeout)` shuts down gracefully when ctx
    is cancelled and returns nil.
- Root `main.go`: `//go:embed public`, `fs.Sub`, `ReadHeaderTimeout` 10s,
  default port 3000, SIGINT/SIGTERM with a 10s shutdown, logs the address
  only. It builds with or without `public/chama.apk` present.
- `cmd/devserver` uses the same mux with `os.DirFS("public")`, default
  port 8080.
- `api/` is deleted. `vercel.json` keeps only `$schema` and the
  `/chama.apk` headers. `.vercelignore` adds `api/`.
- `public/chama.apk` is committed to git, so Git-triggered deploys include
  it and the build embeds it via `//go:embed public`. Each new APK version
  grows the repository by about 30 MB; consider GitHub Releases later.

### T19 APK release build (2026-12-12)
- Why: the 1.0.0 APK targeted SDK 29, was debuggable, pointed at a
  placeholder server and was signed with the gomobile debug key.
- App: `DefaultBaseURL = "https://chama-alpha.vercel.app"`.
  `settingsConfigured(baseURL, token)` (Fyne-free `internal/ui/settings.go`)
  trims both; empty URL or token, or the 1.0.0 placeholder
  `https://YOUR-VERCEL-DOMAIN.vercel.app` (case-insensitive, trailing `/`
  ignored), is not configured. Saving with only a token keeps the
  pre-filled default. FyneApp.toml Version 1.1.0, Build 3.
- Post-build patch, `cmd/apkmanifest` (root module, stdlib only), because
  fyne tools v1.7.5 cannot produce a release APK directly:
  - `mobile/build.go:58-61,122-125`: `fyne package` targets SDK 29 (36 only
    for `fyne release` distribution builds, which emit an `.aab`).
  - The manifest template sets `android:debuggable="{{.Debug}}"`, true for
    `fyne package` (`--release` only adds `-w` and `-trimpath`).
  - `binres.go:247-248` rejects a hand-written `<uses-sdk>`.
  - binres encodes targetSdkVersion as TYPE_INT_DEC (0x10) and debuggable
    as TYPE_INT_BOOLEAN (0x12), fixed width, so both are patched in place.
  - `commands/package.go:150-155` bumps Build in FyneApp.toml after each
    package; the build script restores the file.
  - `mobile/writer.go` stores every entry uncompressed and fyne signs v1
    only, with the gomobile debug key.
- `PatchManifest(axml, Want) ([]byte, Report, error)`: validates the file
  header and every chunk bound, requires the resource map, and matches
  attributes by resource ID. targetSdkVersion (0x01010270) exactly once,
  type 0x10, set to 35. minSdkVersion (0x0101020c) exactly once, type 0x10,
  must already be 21. debuggable (0x0101000f) at most once, type 0x12, set
  to 0. Same length; idempotent; never panics on bad input.
- `Rewrite(zip, out, manifest)`: drops `META-INF/`, writes the manifest
  stored, copies other entries raw. Errors on duplicate names, not exactly
  one `AndroidManifest.xml`, missing `classes.dex`, or a compressed
  `resources.arsc`. The CLI writes `out.tmp`, then renames.
- Target 35, not 36: targetSdk 36 turns on predictive back by default,
  which the Fyne NativeActivity does not handle.
- Release signing: `scripts/create-release-keystore.sh` creates, once,
  `~/.config/chama/release.keystore` (PKCS12, RSA 4096, alias `chama`,
  validity 10000 days) and a random password file. The directory is 700
  and the files 600; `CHAMA_KEY_DIR` overrides the location. It never
  overwrites a key and never prints the password. Back up both files
  offline; never commit them.
- `scripts/build-apk.sh`: preflight (tools, android-35 platform, key file
  modes, fyne v1.7.5), app gofmt/vet/test and `cmd/apkmanifest` tests,
  `fyne package --os android/arm64 --release`, patch, `zipalign -p 4`,
  `apksigner` with v4 off. It verifies badging (package, versionCode,
  versionName, sdk 21, target 35, INTERNET, not debuggable), v2 signature,
  no gomobile signer, signer SHA-256 equal to the keystore's, and a 16 KB
  alignment check: every `LOAD` segment of `lib/arm64-v8a/*.so` must have
  Align >= 0x4000. Then it copies the APK to `public/chama.apk`.
  apksigner gets `--ks-pass file:` only: it reads both passwords from one
  file line by line, so `--key-pass` with the same file fails.
- Upgrading: 1.0.0 (debug key) cannot be updated in place by 1.1.0
  (release key). Users uninstall 1.0.0 first and re-enter their token; the
  landing page says so and shows the signing certificate SHA-256.

### T20 Chama setup, members and matching (2026-12-12) — server and app
- Why: the treasurer wants contributions per member, not per M-Pesa
  payer name. The app part is a later phase.
- Matching happens at READ time (`GET /api/payments`), never in the
  callback, so editing members re-matches every payment. Rules
  (`pkg/members`, pure):
  - `Tokens(s)`: upper-case; any rune that is not a letter or digit
    separates words; words under 2 runes dropped; deduped; sorted.
    `MatchKey` = tokens joined by spaces.
  - Payer tokens come from FirstName+MiddleName+LastName, never
    PayerName ("Unknown" matches nobody).
  - Candidate: P == M (P non-empty), or P ⊂ M with |P| >= 2, or M ⊂ P with
    |M| >= 2. Eligible: not archived, or the payment is before
    `archived_at`.
  - Empty P or 0 candidates -> `unmatched`; 1 -> `auto`; >= 2 ->
    `ambiguous` (no tie-break).
  - A manual link wins: link to a member -> `linked` (archived members
    allowed); link with null member -> `excluded`.
  - `NormalizeName`: whitespace collapsed, valid UTF-8, no control runes,
    1..80 runes, non-empty MatchKey. Errors never echo the input.
- Ledger (`BuildLedger`): `by_member` lists members active at some point
  after the range start (archived_at null or after Start) plus any member
  with a linked/auto payment in range, sorted by lower-cased name then id.
  `expected_cents`/`balance_cents` are set only when the range is exactly
  one EAT calendar month (`Range.IsCalendarMonth`), the chama has a monthly
  contribution and the member was not archived before the range end.
  `unmatched_*` counts ambiguous + unmatched (not excluded).
- `migrations/0002_members.sql`: `chamas` (singleton row; name 1..80,
  digit short_code unique, contribution null or 1..1e10 cents),
  `members` (chama_id fk restrict, name 1..80, non-empty name_key,
  archived_at; index (chama_id, name_key), names not unique),
  `payment_links` (trans_id pk fk payments cascade, member_id null fk
  members restrict). Named constraints, RLS on, no policies, idempotent.
- `pkg/store`: `Store` unchanged. New `Registry` (GetChama, UpsertChama,
  ListMembers, GetMember, CreateMember, UpdateMember, SetLink, DeleteLink,
  ListLinksRange) and `Backend{Store; Registry}`; Postgres maps FK
  violations by constraint name to `ErrPaymentNotFound` /
  `ErrMemberNotFound` / `ErrChamaNotFound`. Shared contract test runs on
  the Fake and (integration tag) Postgres; the latter skips when a real
  chama exists.
- `pkg/config`: `Read.ChamaShortcode` = DARAJA_SHORTCODE, else the first
  DARAJA_CALLBACK_SHORTCODES entry, else "" (not an error; invalid values
  are config errors).
- `GET /api/payments`: additive fields only (existing keys unchanged):
  top-level `unmatched_total_cents`, `unmatched_count`, `by_member[]
  {member_id, name, archived, total_cents, count, expected_cents|null,
  balance_cents|null}`; per payment `member_id|null`, `member_name` (""
  if none), `match`. No chama -> all unmatched, `by_member: []`. Registry
  errors -> 500 with the existing internal body.
- Registry API (same bearer token, `Cache-Control: no-store`, bodies max
  4 KB, unknown fields and trailing data rejected, errors
  `{"error","code"}`):
  - `GET /api/chama` -> 200 / 404 `chama_not_found`.
  - `PUT /api/chama {"name","monthly_contribution_cents"|null}` (both
    required) -> 201 created / 200 updated; the short code comes from
    config, 503 `not_configured` when empty.
  - `GET /api/members?include_archived=true` -> `{"members":[...]}`
    sorted by lower(name), id; no chama -> `[]`. Any other value of
    include_archived means false.
  - `POST /api/members {"name","allow_duplicate_name"}` -> 201; 409
    `chama_not_found`; 409 `duplicate_name` (same name_key as an ACTIVE
    member unless allowed); 422 `member_limit` (1000 incl. archived).
  - `PATCH /api/members/{id} {"name"?,"archived"?,"allow_duplicate_name"?}`
    -> 200; archiving keeps an existing archived_at; rename dup-check
    excludes self; 404 `member_not_found`; 400 `invalid_id`.
  - `PUT /api/payments/{trans_id}/link {"member_id": int|null}` -> 200
    `{"trans_id","member_id","match":"linked"|"excluded"}`; 409
    `chama_not_found`; 422 `invalid_member`; 404 `payment_not_found`.
    `DELETE` same path -> 204 whether or not a link existed.
  - 400 codes: `invalid_json`, `invalid_name`, `invalid_amount`
    (non-integer, <= 0, > 1e10), `invalid_id` (also a bad member_id),
    `invalid_trans_id`. 500 `internal` (logged; logs hold ids and counts,
    never names).
- Deploy order: apply `migrations/0002_members.sql` in Supabase BEFORE
  deploying this server, otherwise `GET /api/payments` returns 500.
- App (1.2.0, Build 4):
  - `internal/client`: `Report` gains `UnmatchedTotalCents`,
    `UnmatchedCount`, `ByMember []MemberTotal`; `Payment` gains
    `MemberID *int64`, `MemberName`, `Match`. New `Chama`, `Member`,
    `LinkResult`; `registry.go` methods `GetChama`, `PutChama` (always
    sends `monthly_contribution_cents`, null when nil), `ListMembers`,
    `CreateMember`, `UpdateMember`, `SetLink`, `ClearLink` share one
    `do` helper (Bearer, JSON body, same size limits; 401 ->
    `ErrUnauthorized`, other non-2xx -> `*APIError{Status, Code, Message}`;
    `ErrChamaNotFound` matches code `chama_not_found` on 404/409;
    trans_id path-escaped). Strict contract tests decode all four server
    goldens and check they round-trip.
  - `internal/ui`: `Backend` interface (Fetch + registry methods)
    replaces `Fetcher`; `NewClientFetcher` returns `*client.Client`.
    Tabs: Payments, Totals, Members, Settings.
  - Payments: row detail `matchLabel · TransID` ("→ Name" auto, "✓ Name"
    linked, "Unmatched", "Ambiguous: link manually", "Not a member"); a
    filter "All payments" / "Needs attention" (ambiguous + unmatched);
    the summary adds "· Unmatched KES X (n)". Tapping a payment opens a
    member picker (shared names shown as "Name (#id)", plus "Not a
    member", plus "Use automatic matching" for linked/excluded payments)
    that calls SetLink/ClearLink and refreshes.
  - Members: no chama -> "No chama set up yet" + "Set up chama" form
    (name, monthly contribution in KES parsed by `parseKES` with the
    server's amount rules, empty = none). With a chama: header "Name · KES
    2,000.00 / month", Edit, Add member, Show archived, and per member
    Rename / Archive / Unarchive. A `duplicate_name` rejection asks
    "Another member is called X. Add anyway?" and retries with
    `allow_duplicate_name`. Every change reloads members and payments; a
    401 opens Settings; `chama_not_found` anywhere opens Members.
  - Totals: "By member" (default when the report has `by_member`
    entries; an "Unmatched" first row; "Expected KES … · Behind/Ahead KES
    …" or "· Paid" when an expectation applies) or "By payer name".
- Release order: apply 0002 in Supabase, deploy the server, then build
  and publish APK 1.2.0 (an older server rejects the registry calls).

## Out of scope (v1)
- pull-to-refresh
- Android share intent
- IP allowlist
- reconciliation against the M-Pesa statement
- pagination
