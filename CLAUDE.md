# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Rally is a badminton club management app with member registration, session scheduling, RSVP tracking, and notifications. All times use **Australia/Sydney** timezone.

## Development Commands

### Local Database
```bash
docker-compose up -d   # PostgreSQL 16 on localhost:5432 (user: badminton, pass: badminton123, db: badminton_club)
```

### Backend (Go + Gin)
```bash
cd backend
cp .env.example .env        # configure environment
go mod download
go run ./cmd/migrate        # apply schema — NOT run by the server
go run ./cmd/seed -env=local # optional: test members and sessions
go run cmd/server/main.go   # starts on :8080
```

### Seeding test data

`cmd/seed` fills a **non-production** database with six members covering the states that are
tedious to reach by hand — in credit, under the low-balance threshold, in debt, a pending join
request, an unclaimed invite — plus a settled session, a session still awaiting settlement, and
an upcoming one with RSVPs. It assumes the schema exists, so run `./cmd/migrate` first.

`-env` is required and has no production option. `-env=local` refuses any database that is not
on loopback; `-env=preview` additionally requires `SEED_ALLOW_PREVIEW=true`, which only
`preview-deploy.yml` sets. Preview environments are Neon branches of production, so they already
contain every real member — the guard that matters is not "is this database empty" but "is this
production", and the seed only ever writes rows it owns (`@seed.invalid` emails, `[seed]` titles)
and never modifies one it does not.

It is idempotent, so the preview workflow re-runs it on every push. There is deliberately no
reset flag: undoing the money would mean deleting ledger entries, and the ledger is append-only.
To start over, recreate the database or delete the PR's Neon branch.

**Seeding the club's real roll.** `-from <export.csv>` reads a Splitwise export and seeds the
actual members and their closing balances instead of the invented six:

```bash
go run ./cmd/seed -env=local -from ~/Downloads/export.csv \
  -bank 40000 -court-credit 15000 -shuttle-value 8740 -shuttle-units 21
```

The export is never committed — it carries real names and financial positions — so this is a
local-only mode and previews keep the synthetic roster. `LoadRoster` refuses any file that does
not reconcile: every transaction must sum to zero across the account columns, and the computed
column sums must equal the totals the export states. A fixture that silently disagrees with the
spreadsheet would be worse than none.

Members keep their real names but get `@seed.invalid` addresses, so a fixture row can never be
mailed or confused for the real person's account. Balances are posted as one opening-balance
transaction, and no session is settled — settling would charge the players and move them off the
exported figures. Without the asset flags the whole balance is recorded as bank, which balances
but claims the club holds no court credit and no shuttles.

### Frontend (React + Vite)
```bash
cd frontend
cp .env.example .env        # configure environment
npm install
npm run dev                 # starts on :5173, proxies /api → localhost:8080
npm run build               # tsc -b && vite build
npm run lint                # eslint
```

### Docker (backend only)
```bash
cd backend
docker build -t rally-api .
# Multi-stage: golang:1.22-alpine → alpine:3.19, binaries ./server and ./migrate, port 8080
```

### Tests

```bash
cd backend
go test ./...              # database-backed tests skip without TEST_DATABASE_URL

# To actually run them, point at a scratch database:
docker run -d --name rally-test-db -p 5433:5432 \
  -e POSTGRES_USER=badminton -e POSTGRES_PASSWORD=badminton123 \
  -e POSTGRES_DB=badminton_club_test postgres:16-alpine
TEST_DATABASE_URL="postgres://badminton:badminton123@localhost:5433/badminton_club_test?sslmode=disable" \
  go test -race ./...
```

If port 5433 is already taken by another project, use any free port and match
`TEST_DATABASE_URL` to it.

`internal/services/main_test.go` owns the harness: it migrates the scratch database in
`TestMain`, and `requireDB(t)` truncates every table before each test — then reseeds the
club row and the four club accounts, which are schema-shaped configuration rather than test
data. Add any new table to `truncateAll` in `internal/testsupport/db.go` — so **never point
`TEST_DATABASE_URL` at a database you care about**. Tests skip (not fail) when it is
unset, keeping `go test ./...` green without a database. CI runs them against a
PostgreSQL service container.

Coverage includes the RSVP capacity and waitlist rules
(`internal/services/rsvp_service_test.go`), the ledger and its invariant
(`ledger_service_test.go`), settlement costing (`settlement_service_test.go`), and the
database-free money arithmetic (`internal/services/money`). Two concurrency tests assert
that row locks hold: one that the session lock prevents oversubscription, one that eight
simultaneous settle attempts produce exactly one settlement.

## Architecture

### Backend (`backend/`)

**Module:** `github.com/weekday-masters/backend` (Go 1.22, Gin framework, GORM ORM)

**Entry points:**
- `cmd/server/main.go` — initializes config, DB, services, router, and graceful shutdown.
- `cmd/migrate/main.go` — applies the schema (`AutoMigrate` + club seed) and exits. Migrations are deliberately **not** run by the server: doing so races across Cloud Run revisions. CI runs this as an explicit step before deploying, and `docker-compose` runs it as a one-shot service.

**Middleware chain (applied in order):**
1. `middleware.CORS` — global, allows frontend origin
2. `middleware.AuthMiddleware` — validates Auth0 JWT against JWKS (cached 1h)
3. `middleware.RequireApproved()` — checks `membership_status = approved`
4. `middleware.RequireAdmin()` — checks `role = admin`

**Route group nesting:**
```
/api                        → public (club info, OpenAPI docs)
/api [+RequireValidToken]   → registration (auth/callback) — valid JWT, user row may not exist yet
/api [+AuthMiddleware]      → authenticated (user profile, notifications, push tokens)
/api [+RequireApproved]     → approved members (sessions, RSVPs, member list)
/api/admin [+RequireAdmin]  → admin (join requests, member CRUD, session CRUD, announcements,
                              club settings)
```

Register approved-only routes on the `approved` group, not `protected` — Gin binds the
handler chain at registration time, so using the wrong group silently skips the middleware.

**Service layer pattern:** Handlers → Services → GORM/DB. Services contain business logic; handlers do request parsing and response formatting. The global `database.DB` is used directly by services (no DI).

**Key business rules in services:**
- `RSVPService`: enforces 3-day deadline, prevents IN→OUT after deadline (unless admin), tracks `is_late_rsvp` and `added_by_admin` flags. Enforces session capacity inside a transaction that locks the session row (`SELECT ... FOR UPDATE`): an "in" request for a full session is stored as `waitlisted` instead, and freeing a confirmed spot auto-promotes the longest-waiting player and notifies them. Admins bypass the cap.
- `SessionService`: calculates `max_players` from courts (1→6, 2→10, 3→16), generates recurring sessions, sets RSVP deadline at sessionDate - 3 days 23:59:59 Sydney time
- `UserService`: auto-promotes user matching `ADMIN_EMAIL` env var on first login — only when
  the email is **verified and sourced from Auth0**, never from the request body. Also owns admin
  member management: an invited member is a real, chargeable row created before their first
  sign-in, carrying `auth0_id = "invite:<uuid>"` in place of a subject; `RegisterUser` adopts that
  row when a verified email matches, so the invite is claimed rather than duplicated. Removal is a
  status change to `removed`, never a delete — the ledger is append-only and RSVPs and settlements
  reference the row — and is refused while the member has a non-zero balance, is the only admin, or
  is the caller. It cancels their upcoming RSVPs first, promoting from the waitlist
- `SchedulerService`: hourly cron sends 24h/12h session reminders and 6h deadline alerts
- `NotificationService`: FCM push + SendGrid email, both optional and independently initialized
- `LedgerService`: **the only writer of ledger entries.** Posts a transaction and its entries inside one DB transaction, locking the accounts it touches `FOR UPDATE` in `id` order, then asserts the club-position identity and rolls back if it does not come to zero. Balances are derived by aggregating entries — there is no cached balance column, so drift is impossible. Corrections are reversing transactions; nothing updates or deletes an entry. A reversal is dated at the original's `occurred_at` (reversals posted before spec 018 keep their recorded date) and stores its reason in `correction_reason`.
- `SettlementService`: costs a played session into two bands (standard hours, optional extension), splits each band equally among only its own participants, and hands the resulting movements to `LedgerService`. Locks the session row like the RSVP capacity check. Refuses to drive shuttle stock negative, and refuses to settle a session twice. Session reversal locks the session and atomically posts the exact ledger inverse with reversal metadata; it requires a reason. `settleWithin` and `reverseSettlementWithin` run inside a caller's transaction so an amend can reverse and re-settle atomically. Generic transaction reversal delegates session charges to this same path; reversal transactions cannot themselves be reversed
- `TransactionCorrector` (spec `specs/018-transaction-amend`): one set of routes, `/admin/transactions/:id/amend[/preview]` and `/admin/transactions/:id/reverse`, with a handler per kind. Only `session_settlement` and `shared_expense` have one; every other kind (and any reversal) is refused with `not_correctable`. An amend reverses the current version and posts a replacement (`corrects_transaction_id`, `correction_reason`, the original's date) in one transaction through `runMoneyOperation` (action `amend_transaction`, steps 0 and 1). Preview runs the same code in a transaction it always rolls back, so the fingerprint confirm requires covers exactly what will post. A settlement amend opens from the recorded snapshot and keeps the recorded shuttle value for unchanged usage (`amendShuttleValuer`); a shared expense amend opens from the inputs its money operation stored. A removed member may stay on an amend only if they were on the original. Each member whose amount changed gets one `transaction_amended` notice; an amend sends no reversal or charge notices. The ledger activity shows each chain (original, replacements, reversals) as one `game` or `expense` row with a `history[]`
- `SharedExpenseService`: records a non-session bill (a meal, a coffee) as one `shared_expense` transaction, with no new table. The payer is a member — credited the total less their own share, in a **single** net entry — or the club bank. Splits are equal, exact or weighted, and the arithmetic lives in `internal/services/money`. Preview returns a fingerprint that confirm requires. Confirm also requires a client `request_id` and runs through `runMoneyOperation`, so a retry returns the original transaction instead of charging twice, the members are SHARE-locked against removal, and the plan is rebuilt inside the posting transaction. Reversing one suppresses its unsent notifications. A smaller cut of the shared expenses in `specs/014-member-transaction-corrections`; the differences are listed in `specs/016-shared-expense/spec.md`. Admin only, approved members only, no guests. Corrections are amends or reversals through `TransactionCorrector`. The ledger icon comes from the `category` that the history query derives from the description

**Display names**: `User.DisplayName()` — the nickname a member chose, else their **first name**
— is what should reach a screen; the full `Name` is for identifying them. Members set their own
nickname on `/profile` and admins can correct it. Three places implement the same rule and must
stay in step: `models.User.DisplayName`, the SQL
`COALESCE(NULLIF(nickname, ''), split_part(name, ' ', 1))` used for balances and ordering, and the
frontend's `utils/members.displayName`. The ledger names player accounts by it (kept in sync by
`syncAccountName` on every edit), so one person cannot appear under two names at once.

**Models use GORM hooks** (`BeforeCreate`) for UUID generation. All PKs are UUIDs. `Session`
also has a `BeforeSave` hook that derives `starts_at`/`ends_at` from the date plus the
`HH:MM` strings, so create, update and recurring generation cannot diverge.

### Money

Read `.specify/memory/constitution.md` principles V–VII before touching any of this.

- **Integer cents everywhere.** No floats for currency, in models, services, JSON or the
  database. The frontend divides by 100 only in `formatCents`.
- **Sign convention:** amounts are stored the way the account itself reads — a player in
  credit is positive, an asset held is positive. This is deliberately *not* textbook
  double-entry (which would store liabilities negative so a naive `SUM` came to zero). The
  balancing rule is instead the identity `(bank + court credit + shuttle stock) − Σ player
  balances − surplus = 0`, evaluated with a `CASE` over `accounts.kind`.
- **`internal/services/money`** holds the arithmetic and touches no database, so the rules
  most worth testing exhaustively run without infrastructure: largest-remainder splitting
  (charges sum to the total exactly, at every headcount) and shuttle stock carried as a
  (value, units) pair so a $50 tube of twelve stays exact at 416.66… cents each. A per-unit
  price is never stored.
- **Money terms** — "expense" has two meanings, so use these words consistently in code, UI
  copy and specs:
  - **Session expense**: the court and shuttle cost of a played session (`ExpenseService`,
    `/admin/sessions/:id/expense`).
  - **Shared expense**: a non-session bill, such as a meal or coffee, split between members
    (`SharedExpenseService`, `/admin/expenses/new`).
  - **Charge**: what one player owes for a session.
  - **Share**: what one participant owes for a shared expense.
  - **Payer**: the member or the club bank that paid a shared expense.
- **Club settings** (`base_hours`, rates, `shuttles_per_hour`, `low_balance_threshold_cents`)
  live on `Club` and are defaults only. Every settlement snapshots what it used, so changing
  a rate never rewrites a settled session.

### Frontend (`frontend/`)

**Stack:** React 18, TypeScript, Vite, Tailwind CSS (cyan primary / amber secondary palette), PWA-enabled.

**Auth flow:** Auth0 with Google OAuth (PKCE). `AuthContext` wraps the app — on Auth0 authentication, calls `POST /api/auth/callback` to sync user with backend, stores JWT for API calls. That endpoint requires a valid access token; the backend reads the subject from the token and, for first-time registrations, fetches the authoritative email from Auth0's `/userinfo`. Only display fields (`name`, `profile_picture`) are read from the request body.

**Admin screens:** `/admin` is the dashboard (join requests, club settings, announcements) and
`/admin/members` manages the roll — add, edit, remove and reinstate. The two are deliberately
separate: the dashboard handles people asking to join, the members page handles people who are (or
were) in the club.

**Money screens:** `/money` has Balances, My ledger and (admin) Club assets tabs; `/sessions`
splits Upcoming from History; `/admin/sessions/:id/settle` is the settlement form, which
re-previews on every change so the figures on screen are the figures that will be posted.
`/admin/expenses/new` records a shared expense and is reached from the Balances tab. The ledger shows
a session settlement or a shared expense as one grouped row per chain (original, reversal,
replacements) with its shares and correction history. An admin can **amend** or **reverse** either
kind, with a required reason, from that row or from the session's settlement page;
`/admin/transactions/:id/amend` opens the matching form in amend mode (spec 018). No other kind has
those actions. A balance chip sits in the header on every screen.

**Routing pattern:** `App.tsx` defines routes wrapped in `ProtectedRoute` which checks `isAuthenticated`, `isApproved`, and `isAdmin` from `AuthContext`. Unapproved users are redirected to `/pending`.

**API client:** `services/api.ts` — singleton Axios instance with Bearer token interceptor. All backend calls go through this.

**State management:** No global store. Uses `AuthContext` for user state and `useApi`/`useApiMutation` hooks for per-component data fetching.

**Vite dev proxy:** `/api` requests forward to `http://localhost:8080` in development.

## Deployment

CI/CD via GitHub Actions (`.github/workflows/deploy.yml`) on push to `main`:
1. Backend: Docker build → GCP Artifact Registry → **run `./cmd/migrate` against `DATABASE_URL`** → Cloud Run (australia-southeast1)
2. Frontend: npm build (with Cloud Run URL injected as `VITE_API_URL`) → Firebase Hosting

All secrets are in GitHub repository secrets. See `DEPLOY.md` for manual deployment steps.
