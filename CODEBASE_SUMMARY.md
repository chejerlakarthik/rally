# Rally codebase overview

Rally is a single-club badminton app. Members sign in through Auth0, RSVP for Sydney-time
sessions, record doubles scores, and inspect their balances and ledger activity. Admins
manage members, sessions, announcements, and club finances.

- [README](README.md) covers local setup, tests, and links to the running services.
- [Repository guidance](AGENTS.md) documents the service responsibilities, route access,
  and accounting and scheduling invariants.
- [Deployment guide](DEPLOY.md) covers production and preview releases, the private
  notification worker, and operator checks.
- [OpenAPI](backend/internal/handlers/openapi.yaml) describes the app-facing HTTP API.

## Runtime components

- The React frontend runs on Firebase Hosting. Auth0 supplies access tokens for the Go
  API on Cloud Run. The PWA precaches the app shell.
- `backend/cmd/server` serves the API backed by PostgreSQL. `backend/cmd/migrate` applies
  schema changes as a separate deployment step. `backend/cmd/seed` creates non-production
  fixtures, and `backend/cmd/import-splitwise` imports reviewed historical records.
- Cloud Scheduler invokes `backend/cmd/notification-worker` to queue eligible RSVP reminders
  and deliver pending pushes through FCM. SendGrid serves explicit invitations.
- The append-only ledger records payments, assets, session settlements, and shared expenses.
  The ledger groups related amendments and reversals for member review.
