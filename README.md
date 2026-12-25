<div align="center">

# 🏸 Rally

### Badminton Club Management, Simplified

[![Live App](https://img.shields.io/badge/🌐_Live_App-rally--club--app.web.app-06b6d4?style=for-the-badge)](https://rally-club-app.web.app)
[![API](https://img.shields.io/badge/🔗_API-Cloud_Run-4285F4?style=for-the-badge)](https://rally-club-api-ef7go5yk7q-ts.a.run.app)

[![deploy](https://img.shields.io/github/actions/workflow/status/chejerlakarthik/rally/deploy.yml?branch=main&style=flat-square&label=deploy&logo=googlecloud&logoColor=white)](https://github.com/chejerlakarthik/rally/actions/workflows/deploy.yml?query=branch%3Amain)
[![CI](https://img.shields.io/github/actions/workflow/status/chejerlakarthik/rally/ci.yml?branch=main&style=flat-square&label=tests&logo=githubactions&logoColor=white)](https://github.com/chejerlakarthik/rally/actions/workflows/ci.yml?query=branch%3Amain)
[![Backend statement coverage](https://raw.githubusercontent.com/chejerlakarthik/rally/coverage-badges/backend.svg)](https://github.com/chejerlakarthik/rally/actions/workflows/ci.yml?query=branch%3Amain)
[![Frontend line coverage](https://raw.githubusercontent.com/chejerlakarthik/rally/coverage-badges/frontend.svg)](https://github.com/chejerlakarthik/rally/actions/workflows/ci.yml?query=branch%3Amain)

[![Go](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev)
[![React](https://img.shields.io/badge/React-18-61DAFB?style=flat-square&logo=react&logoColor=black)](https://react.dev)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.6-3178C6?style=flat-square&logo=typescript&logoColor=white)](https://typescriptlang.org)
[![Tailwind](https://img.shields.io/badge/Tailwind_CSS-3.4-06B6D4?style=flat-square&logo=tailwindcss&logoColor=white)](https://tailwindcss.com)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=white)](https://postgresql.org)

---

**Rally** is a full-stack web app for managing badminton clubs — handle member sign-ups,
schedule game days, track RSVPs, and send notifications, all from one place.

[Getting Started](#-getting-started) · [Features](#-features) · [Architecture](#-architecture) · [Deployment](#-deployment) · [API Reference](#-api-reference)

</div>

---

## ✨ Features

| | Feature | Description |
|---|---------|-------------|
| 🔐 | **Auth & Approval** | Google OAuth via Auth0 with admin approval workflow for new members |
| 📅 | **Session Scheduling** | Create one-off or recurring game days with court-based player limits |
| ✋ | **Smart RSVPs** | Configurable deadlines in hours, per-session edits, admin overrides |
| ⏳ | **Waitlist** | Once a session is full, further RSVPs queue up and are auto-promoted when a spot frees |
| 🏟️ | **Court Calculator** | Auto max players: 1 court → 6, 2 courts → 10, 3 courts → 16 |
| 🔔 | **Notifications** | FCM push for member alerts and SendGrid email for explicit invitations |
| 📱 | **PWA Ready** | Installable progressive web app with an offline app shell |
| 🛡️ | **Role-Based Access** | Admin and Player roles with layered middleware |
| 🕐 | **Sydney Timezone** | All scheduling uses `Australia/Sydney` — no timezone confusion |

---

## 🏗️ Architecture

```
┌──────────────────┐     ┌──────────────────┐     ┌──────────────────┐
│                  │     │                  │     │                  │
│  Firebase        │────▶│  Cloud Run       │────▶│  Neon            │
│  Hosting         │     │  (Go + Gin)      │     │  (PostgreSQL)    │
│  React SPA       │     │  REST API        │     │                  │
│                  │     │                  │     │                  │
└──────────────────┘     └──────────────────┘     └──────────────────┘
        │                        │
        │                        ├── Auth0 (JWT validation)
        │                        ├── FCM (push notifications)
        │                        └── SendGrid (email)
        │
        └── Auth0 (Google OAuth / PKCE)
```

<details>
<summary><b>Backend Stack</b></summary>

- **Framework:** [Gin](https://gin-gonic.com) — high-performance HTTP router
- **ORM:** [GORM](https://gorm.io) — with PostgreSQL driver
- **Auth:** Auth0 JWT with JWKS (cached 1h)
- **Scheduling:** Cloud Scheduler invokes the private notification worker. RSVP reminder windows open 96 and 60 elapsed hours before sessions. See the [worker schedule](DEPLOY.md#private-notification-worker).
- **Notifications:** Firebase Cloud Messaging via a private worker, plus SendGrid for explicit invitations
- **Patterns:** Handler → Service → DB (no dependency injection, global `database.DB`)

</details>

<details>
<summary><b>Frontend Stack</b></summary>

- **Framework:** [React 18](https://react.dev) + [TypeScript](https://typescriptlang.org)
- **Build:** [Vite](https://vitejs.dev) with PWA plugin
- **Styling:** [Tailwind CSS](https://tailwindcss.com) (cyan primary / amber secondary)
- **Icons:** [Lucide React](https://lucide.dev)
- **Routing:** React Router v6 with protected routes
- **Auth:** `@auth0/auth0-react` (PKCE flow)
- **API:** Axios with Bearer token interceptor

</details>

---

## 🚀 Getting Started

### Prerequisites

- [Go 1.22+](https://go.dev/dl/)
- [Node.js 22.22.2 or later in the 22.x line](https://nodejs.org)
- [Docker](https://docker.com) (for local database)
- [Auth0 account](https://auth0.com) with Google OAuth configured

### 1. Clone & set up the database

```bash
git clone https://github.com/chejerlakarthik/rally.git
cd rally
docker-compose up -d   # PostgreSQL 16 on localhost:5432
```

### 2. Configure environment

```bash
cp backend/.env.example backend/.env       # edit with your Auth0 + DB settings
cp frontend/.env.example frontend/.env     # edit with your Auth0 + API settings
```

### 3. Start the backend

```bash
cd backend
go mod download
go run ./cmd/migrate        # apply the database schema (run after every schema change)
go run cmd/server/main.go   # → http://localhost:8080
```

> The server no longer migrates on startup — run `./cmd/migrate` explicitly.
> `docker-compose up` does this for you via the one-shot `migrate` service.

### 4. Start the frontend

```bash
cd frontend
npm ci
npm run dev                 # → http://localhost:5173
```

> **Tip:** The Vite dev server proxies `/api` requests to `localhost:8080` automatically.

### 5. Run the tests (optional)

```bash
cd backend
go test ./...   # database-backed tests skip unless TEST_DATABASE_URL is set

# Run them for real against a scratch database:
docker run -d --name rally-test-db -p 5433:5432 \
  -e POSTGRES_USER=badminton -e POSTGRES_PASSWORD=badminton123 \
  -e POSTGRES_DB=badminton_club_test postgres:16-alpine
TEST_DATABASE_URL="postgres://badminton:badminton123@localhost:5433/badminton_club_test?sslmode=disable" \
  go test -race ./...
```

```bash
cd frontend
npm test              # unit tests
npm run test:coverage # unit tests + coverage, enforces the coverage floor
npm run test:e2e      # Playwright (needs `npx playwright install` once)
```

> ⚠️ Every test truncates the schema — never point `TEST_DATABASE_URL` at a real database.

Each Go package runs against its own PostgreSQL schema, so `go test ./...` stays
safe to run with packages in parallel.

---

## ✅ CI and merge gates

Every pull request runs `.github/workflows/ci.yml`, with these jobs:

| Check | What it does |
|---|---|
| `Backend Tests & Coverage` | `go test -race` against a PostgreSQL service container, then enforces a coverage floor |
| `Frontend Tests & Coverage` | lint, build, and Vitest with coverage thresholds |
| `Browser Tests (desktop and mobile)` | Playwright with isolated API fixtures |
| `Aggregate Coverage & Decorate PR` | posts a sticky coverage comment and fails if either suite failed |

It runs on every pull request with no paths filter. Anything required by branch
protection has to, since a path-filtered workflow creates no check runs on a PR
that misses its paths, and a required check that never reports leaves the PR
pending forever rather than failing it.

The workflow enforces the Go statement coverage floor. The frontend coverage
configuration sets the Vitest statement, branch, function, and line floors and
uses `include` to count source files that no test imports. See the
[CI workflow](.github/workflows/ci.yml) and [frontend test config](frontend/vite.config.ts)
for the current values.

### Enabling branch protection and auto-merge

Requires **admin** on the repository:

```bash
.github/scripts/setup-branch-protection.sh
```

It requires the three checks above on `main`, enables auto-merge, and turns on
squash merges with branch cleanup. Then a PR can be queued to land on green:

```bash
gh pr merge <number> --squash --auto
```

---

## ⚙️ Environment Variables

<details>
<summary><b>Backend</b> (<code>backend/.env</code>)</summary>

| Variable | Description | Example |
|----------|-------------|---------|
| `PORT` | Server port | `8080` |
| `DATABASE_URL` | PostgreSQL connection string | `postgres://badminton:badminton123@localhost:5432/badminton_club` |
| `AUTH0_DOMAIN` | Auth0 tenant domain | `your-tenant.auth0.com` |
| `AUTH0_AUDIENCE` | Auth0 API identifier | `https://your-api` |
| `ADMIN_EMAIL` | Auto-promoted admin email | `admin@example.com` |
| `FRONTEND_URL` | Frontend URL for CORS | `http://localhost:5173` |
| `SENDGRID_API_KEY` | *(optional)* SendGrid key | `SG.xxx` |
| `FIREBASE_PROJECT_ID` | *(optional)* For push notifications | `rally-club-app` |

</details>

<details>
<summary><b>Frontend</b> (<code>frontend/.env</code>)</summary>

| Variable | Description |
|----------|-------------|
| `VITE_API_URL` | Backend API URL (e.g. `http://localhost:8080/api`) |
| `VITE_AUTH0_DOMAIN` | Auth0 tenant domain |
| `VITE_AUTH0_CLIENT_ID` | Auth0 SPA client ID |
| `VITE_AUTH0_AUDIENCE` | Auth0 API identifier |
| `VITE_FIREBASE_*` | *(optional)* Firebase config for push notifications |

</details>

---

## 📡 API Reference

The API serves interactive [OpenAPI documentation](https://rally-club-api-ef7go5yk7q-ts.a.run.app/api/openapi).
For local development, open `/api/openapi` on the backend. The
[published specification](backend/internal/handlers/openapi.yaml) lists authentication
requirements and response contracts. See [money operator workflows](docs/money-operator-workflows.md)
for withdrawals and opening balances.

---

## 🏸 RSVP Rules

- The club default closes RSVPs 50 elapsed hours before a session starts. Admins can set a
  per-session deadline, which is displayed in Sydney time.
- After the deadline, confirmed players need an admin to release their spot. Eligible late
  joins are marked as late.
- When a full session gets another IN response, the member joins the waitlist. A freed spot
  goes to the longest-waiting eligible member. Admins can override capacity.

---

## 🚢 Deployment

CI/CD is fully automated via **GitHub Actions** — push to `main` and everything deploys.

| Component | Platform | Region | URL |
|-----------|----------|--------|-----|
| **Frontend** | Firebase Hosting | Global CDN | [rally-club-app.web.app](https://rally-club-app.web.app) |
| **Backend** | Cloud Run | `australia-southeast1` | [rally-club-api-ef7go5yk7q-ts.a.run.app](https://rally-club-api-ef7go5yk7q-ts.a.run.app) |
| **Database** | Neon PostgreSQL | — | Managed |

```
git push origin main
    │
    ├──▶ Backend: Docker build → Artifact Registry → Cloud Run
    │
    └──▶ Frontend: npm build (with Cloud Run URL) → Firebase Hosting
```

### Checking deployment status

The badges at the top show the latest **`main`** run of each workflow. Click one to open
its filtered run history.

```bash
# Recent production deploys
gh run list --workflow=deploy.yml --branch main --limit 5

# Follow the in-flight one
gh run watch "$(gh run list --workflow=deploy.yml --branch main --limit 1 --json databaseId --jq '.[0].databaseId')"

# Only the steps that failed
gh run view <run-id> --log-failed
```

Each production deploy is also recorded as a GitHub **Deployment**, so the repo home
page shows an Environments panel (`production-api`, `production-web`) with the live URL
and which commit is on it, and every commit and PR carries its deploy status.

A green badge means the pipeline succeeded, **not** that a given revision is serving
traffic. For that, ask the platforms directly:

```bash
# Which Cloud Run revision has traffic
gcloud run services describe rally-club-api \
  --project <project-id> --region australia-southeast1 \
  --format='value(status.traffic)'

# Backend liveness
curl -s https://rally-club-api-ef7go5yk7q-ts.a.run.app/health

# Current Firebase Hosting release
firebase hosting:releases:list --project <project-id>
```

> See **[DEPLOY.md](DEPLOY.md)** for manual deployment and first-time setup instructions.

---

## 📁 Project Structure

```
rally/
├── backend/
│   ├── cmd/server/main.go          # Entry point + graceful shutdown
│   └── internal/
│       ├── config/                  # Env var loading
│       ├── database/                # GORM connection
│       ├── handlers/                # HTTP request handlers
│       ├── middleware/              # Auth, CORS, role checks
│       ├── models/                  # GORM models (UUID PKs)
│       └── services/                # Business logic layer
├── frontend/
│   └── src/
│       ├── components/              # Reusable UI components
│       ├── context/                 # AuthContext (user state)
│       ├── hooks/                   # Component request and timing hooks
│       ├── pages/                   # Route-level pages
│       ├── services/                # Axios API client
│       └── types/                   # TypeScript interfaces
├── infrastructure/                  # IaC (Terraform)
├── .github/workflows/deploy.yml    # CI/CD pipeline
├── docker-compose.yml              # Local PostgreSQL
└── DEPLOY.md                       # Deployment guide
```

---

<div align="center">

**Built with** ☕ **and** 🏸

[Go](https://go.dev) · [React](https://react.dev) · [Tailwind CSS](https://tailwindcss.com) · [Auth0](https://auth0.com) · [Google Cloud](https://cloud.google.com) · [Firebase](https://firebase.google.com) · [Neon](https://neon.tech)

</div>

## Browser tests

See [the browser test strategy](specs/009-browser-testing/strategy.md) for scenarios,
coverage boundaries and setup. Run `npm run test:e2e` from `frontend` after
`npm ci` and `npx playwright install chromium`. The suite runs desktop and mobile
Chromium with isolated API fixtures. It needs no backend or sign-in credentials.

### Coverage badges

Go measures backend statement coverage. Vitest measures frontend line, statement,
branch and function coverage. The README badges show backend statements and
frontend lines from the latest successful CI run on `main`. Browser scenarios
are reported separately and do not contribute to these percentages.

CI publishes SVG badges and the source commit/run in
[`coverage.json`](https://github.com/chejerlakarthik/rally/blob/coverage-badges/coverage.json)
on the `coverage-badges` branch. No external coverage service or extra secret is
needed. Pull requests cannot publish badges, and failed runs leave the last
successful measurement in place. The badges appear after the first successful
main run with this workflow.
