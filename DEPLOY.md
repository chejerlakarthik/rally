# Deployment Guide

Deploy Rally to Google Cloud (free tier).

## Architecture

```
┌─────────────────┐     ┌─────────────────┐     ┌─────────────────┐
│  Firebase       │────▶│  Cloud Run      │────▶│  Neon           │
│  Hosting        │     │  (Go Backend)   │     │  (PostgreSQL)   │
│  (React SPA)    │     │                 │     │                 │
└─────────────────┘     └─────────────────┘     └─────────────────┘
```

## Production pipeline

`ci.yml` runs backend tests, frontend checks and browser tests for every pull
request and push to `main`. After all checks and the coverage report pass on
`main`, its `build-backend` job builds and publishes the backend image to Artifact
Registry with the commit SHA tag. PR runs do not publish production images or
call the production deployment workflow.

CI then calls `deploy.yml` with the build's immutable image digest. Deployment
runs the migration binary from that image before deploying the same digest to
Cloud Run. The backend deployment job does not compile source or push images.
The frontend build and Firebase deployment still run after backend deployment.

### How a release reaches production traffic

A release never asks Cloud Run for its "latest" revision. `--to-latest` routes to
whichever revision is the latest ready one when the command lands, and any other
write to the service can change that between two steps of a release. `deploy.yml`
therefore names the revision itself and routes to that name only:

1. **Name.** The revision is `rally-club-api-r<sha7>-<run id>-<run attempt>`. The
   name belongs to one job attempt, so no other writer can produce it.
2. **Deploy with `--no-traffic`.** The revision is created with
   `--revision-suffix`. Production keeps serving the previous revision.
3. **Verify.** The workflow describes that revision by name. It must belong to
   `rally-club-api`, be ready, and run the image that the build job published.
   The build publishes an image index, and Cloud Run records the digest of the
   `linux/amd64` image inside it. The workflow therefore reads the published
   index and accepts only its own digest or that image's digest. If a check
   fails, the job stops and no traffic moves.
4. **Route.** `gcloud run services update-traffic --to-revisions <revision>=100`.
   A retry after a concurrent-update conflict repeats the same command with the
   same revision name.
5. **Confirm.** The workflow reads the service back. The only traffic target with
   a share must be that revision, pinned by name, at 100%.

Do not use `--to-latest` on the production service, in a workflow or by hand. To
roll back, route to a named earlier revision:

```bash
gcloud run revisions list --service rally-club-api --region australia-southeast1
gcloud run services update-traffic rally-club-api \
  --region australia-southeast1 --to-revisions <revision>=100
```

If a deployment fails after step 2, the unrouted revision stays on the service
and serves nothing. Use **Re-run failed jobs**; the new attempt gets a new
revision name.

For a manual production run, dispatch **CI & Test Coverage** on `main`. It runs
the checks before building and deploying. Dispatches on other branches run only
the checks. `deploy.yml` has no independent push or manual trigger.

To retry a failed deployment, use **Re-run failed jobs** on the original CI run.
This keeps the successful build job and reuses its digest. **Re-run all jobs**
also reruns the build. If registry retention has removed an old image, deployment
fails instead of silently rebuilding; start a full CI run to publish it again.

### Automatic production deployment

Production environments have no required reviewers or wait timer. The existing
`main` branch restrictions remain in place. A merge to `main` runs CI, builds the
backend image, and deploys without a manual approval step. Failed checks still
prevent deployment.

## Preview environments

Every pull request gets its own Neon branch, created by `preview-deploy.yml` and
deleted by `preview-cleanup.yml` when the PR closes. The branch is copy-on-write,
so it is effectively instant and carries production-shaped data, and migrations
run against it before the preview backend is deployed — a PR that adds tables
gets them.

Each pull request also gets its own Cloud Run service, `rally-club-api-pr-<n>`,
created on the first push and updated on later ones. Previews were previously
tagged, no-traffic revisions of the production service. A preview could then
become the latest ready revision of `rally-club-api` in the middle of a release
and receive production traffic while connected to a copied database. A preview
is now never a revision of the production service. The preview service is a new
service, so it does not inherit settings from production: everything it needs is
set by the deploy step in `preview-deploy.yml`.

Previews previously pointed straight at the production `DATABASE_URL` with no
migration step, which meant a schema-changing PR deployed a backend querying
columns that did not exist, and every preview wrote to real data.

### What closing a PR tears down

`preview-cleanup.yml` deletes the Neon branch, deletes the PR's Cloud Run
service, and deletes the Firebase Hosting preview channel. For a PR whose
preview was deployed before previews had their own services, it also removes the
old `pr-N` tag from the production service, and only when that tag is present.
It deletes the PR's private notification scheduler jobs and worker when they
exist. Its last step then verifies that the branch, the service, the legacy tag,
and the channel are gone, and that the private worker cleanup did not fail. A
failed lookup fails verification: only a positive "not found" counts as gone.
Every step before the last tolerates "already gone", so without that check the
job would report success whether or not anything was actually removed. The
manual sweep defaults to a dry run and selects Hosting channels and per-PR
Cloud Run services only after confirming that their PRs are closed or merged.

Two things outlive it, and are handled by `infra-retention.yml` rather than at
PR-close time:

- **Artifact Registry images.** Every production build and preview deploy pushes a
  commit-tagged image. An Artifact Registry cleanup policy, defined in
  `.github/artifact-registry-cleanup-policy.json` and applied by that workflow,
  retains the existing preview behavior: `pr-`-tagged images become eligible
  after 7 days while the policy keeps the 20 most recent versions whatever their
  age. A separate sweep identifies production images by their plain commit-SHA
  tags and keeps only the five newest production builds; preview-only images do
  not count toward that five. Cloud Run imports an image when it creates an
  immutable revision, so deleting the registry copy does not interrupt a deployed
  revision; an older commit can be rebuilt if it ever needs to be redeployed.
- **Cloud Run revisions of the production service.** Every release leaves the
  revision it replaced behind, serving no traffic, and previews deployed before
  each PR had its own service left untagged revisions there too. The same
  workflow prunes them, keeping the 20 newest and only ever considering a
  revision that serves no traffic **and** carries no tag — the live revision, the
  rollback target and any remaining tagged preview each fail at least one of
  those. Revisions of a per-PR service are deleted with the service.

`infra-retention.yml` runs weekly and can be dispatched manually; a manual run
defaults to a dry run, a scheduled one acts. It ends by checking the production
backend still answers on `/health`, which is the thing that would matter if one
of those guards were ever wrong.

Run `preview-cleanup.yml` manually (`workflow_dispatch`) to sweep up preview
channels and per-PR Cloud Run services for PRs that are already closed. It
defaults to a dry run; set `dry_run` to false to actually delete. A service is
deleted only when GitHub reports its PR as closed or merged.

Closing a PR also cancels a preview deploy that is still running for it: both
workflows share one concurrency group per PR, so a late deploy cannot recreate
what the teardown removed.

Required repository configuration:

| Name | Kind | Notes |
|------|------|-------|
| `NEON_API_KEY` | secret | Neon account or org API key |
| `NEON_PROJECT_ID` | variable | from the Neon console URL; an identifier, not a credential |
| `NEON_DB_ROLE` | variable | optional; defaults to `neondb_owner` |
| `NEON_DB_NAME` | variable | optional; defaults to `neondb` |

Set the two variables only if your Neon role and database are not the defaults —
check the production `DATABASE_URL`: it reads
`postgres://<role>@<host>/<database>`.


## Prerequisites

1. [Google Cloud account](https://console.cloud.google.com/) with billing enabled
2. [Firebase CLI](https://firebase.google.com/docs/cli): `npm install -g firebase-tools`
3. [gcloud CLI](https://cloud.google.com/sdk/docs/install)
4. [Neon account](https://neon.tech/) (you already have this)

---

## Terraform bootstrap

The [Terraform configuration](infrastructure/) and [example inputs](infrastructure/terraform.tfvars.example)
bootstrap a fresh environment. The example matches the Rally repository and deploy workflow names.
Set the project and site IDs for the environment you are provisioning. For an existing environment,
use the deployment workflows and verify the state and resource identities before applying Terraform.

## Step 1: Create Google Cloud Project

```bash
# Login to gcloud
gcloud auth login

# Create a new project (or use existing)
gcloud projects create rally --name="Rally"

# Set as default project
gcloud config set project rally

# Enable required APIs
gcloud services enable cloudbuild.googleapis.com
gcloud services enable run.googleapis.com
gcloud services enable artifactregistry.googleapis.com
```

---

## Step 2: Deploy Backend to Cloud Run

### 2.1 Build and Deploy

```bash
cd backend

# Deploy to Cloud Run (builds container automatically)
gcloud run deploy rally-api \
  --source . \
  --region australia-southeast1 \
  --cpu-throttling \
  --min 0 \
  --min-instances 0 \
  --allow-unauthenticated \
  --update-env-vars "GIN_MODE=release" \
  --update-env-vars "OTEL_ENABLED=false" \
  --remove-env-vars "OTEL_SERVICE_NAME,OTEL_RESOURCE_ATTRIBUTES,OTEL_EXPORTER_OTLP_ENDPOINT,OTEL_EXPORTER_OTLP_TIMEOUT,OTEL_METRIC_EXPORT_INTERVAL" \
  --remove-secrets "OTEL_EXPORTER_OTLP_HEADERS"
```

### 2.2 Set Environment Variables

After initial deployment, set secrets:

```bash
# Set environment variables (replace with your values)
gcloud run services update rally-api \
  --region australia-southeast1 \
  --cpu-throttling \
  --min 0 \
  --min-instances 0 \
  --update-env-vars "DATABASE_URL=postgresql://user:pass@ep-xxx.neon.tech/dbname?sslmode=require" \
  --update-env-vars "AUTH0_DOMAIN=your-tenant.auth0.com" \
  --update-env-vars "AUTH0_AUDIENCE=https://your-api-identifier" \
  --update-env-vars "ADMIN_EMAIL=admin@example.com" \
  --update-env-vars "FRONTEND_URL=https://your-project.web.app" \
  --update-env-vars "OTEL_ENABLED=false" \
  --remove-env-vars "OTEL_SERVICE_NAME,OTEL_RESOURCE_ATTRIBUTES,OTEL_EXPORTER_OTLP_ENDPOINT,OTEL_EXPORTER_OTLP_TIMEOUT,OTEL_METRIC_EXPORT_INTERVAL" \
  --remove-secrets "OTEL_EXPORTER_OTLP_HEADERS"
```

### 2.3 Get Backend URL

```bash
gcloud run services describe rally-api \
  --region australia-southeast1 \
  --format 'value(status.url)'
```

Save this URL – you'll need it for the frontend.

---

## Step 3: Deploy Frontend to Firebase Hosting

### 3.1 Set up Firebase

```bash
# Login to Firebase
firebase login

# Create a new Firebase project (or link to existing GCP project)
firebase projects:create rally --display-name "Rally"

# Or use existing GCP project
firebase projects:addfirebase rally
```

### 3.2 Update Firebase Config

Edit `frontend/.firebaserc`:

```json
{
  "projects": {
    "default": "rally"
  }
}
```

### 3.3 Create Production Environment

```bash
cd frontend

# Create .env.production with your values
cat > .env.production << EOF
VITE_API_URL=https://rally-api-xxxxx-ts.a.run.app/api
VITE_AUTH0_DOMAIN=your-tenant.auth0.com
VITE_AUTH0_CLIENT_ID=your-production-client-id
VITE_AUTH0_AUDIENCE=https://your-api-identifier
EOF
```

### 3.4 Build and Deploy

```bash
# Install dependencies
npm install

# Build for production
npm run build

# Deploy to Firebase
firebase deploy --only hosting
```

Your app will be live at: `https://rally.web.app`

---

## Step 4: Update Auth0 Configuration

Add these URLs to your Auth0 application settings:

**Allowed Callback URLs:**
```
https://rally.web.app/callback
```

**Allowed Logout URLs:**
```
https://rally.web.app
```

**Allowed Web Origins:**
```
https://rally.web.app
```

---

## Step 5: Update Backend CORS

Update the `FRONTEND_URL` environment variable in Cloud Run:

```bash
gcloud run services update rally-api \
  --region australia-southeast1 \
  --update-env-vars "FRONTEND_URL=https://rally.web.app"
```

---

## Quick Deploy Scripts

### Deploy Backend

```bash
#!/bin/bash
cd backend
gcloud run deploy rally-api \
  --source . \
  --region australia-southeast1 \
  --allow-unauthenticated
```

### Deploy Frontend

```bash
#!/bin/bash
cd frontend
npm run build
firebase deploy --only hosting
```

---

## Estimated Free Tier Usage

| Service          | Your App (estimated) | Free Tier Limit   |
|------------------|----------------------|-------------------|
| Cloud Run        | ~10K requests/month  | 2M requests/month |
| Firebase Hosting | ~1GB transfer/month  | 10GB/month        |
| Neon PostgreSQL  | ~100MB storage       | 500MB storage     |

You should stay well within free tier limits for a small club app.

---

## Troubleshooting

### Cold Starts
Cloud Run scales to zero. The first request after idle may take 1–2 seconds.

### CORS Errors
Ensure `FRONTEND_URL` env var in Cloud Run matches your Firebase Hosting URL exactly.

### Database Connection
Ensure your Neon database allows connections from Cloud Run (it should by default).

### Recover a club with no admin

The API refuses any role change or removal that would leave no approved admin
(`role = 'admin'` and `membership_status = 'approved'`). If a club still ends
up with nobody who can open the admin tools, for example after a manual
database edit or a restore, an operator must repair it directly.

`ADMIN_EMAIL` does not help here. It promotes that address only on its first
sign-in or when it claims an invite. It never changes a member who has already
signed in.

1. Confirm the state with `psql "$DATABASE_URL"`. An invited admin who has
   never signed in still has an `invite:` placeholder in `auth0_id`. The API
   counts that row as an admin, but nobody can use it yet:

   ```sql
   SELECT count(*) FILTER (WHERE auth0_id NOT LIKE 'invite:%') AS signed_in_admins,
          count(*) FILTER (WHERE auth0_id LIKE 'invite:%')     AS invited_admins
   FROM users
   WHERE role = 'admin' AND membership_status = 'approved';
   ```

   - `signed_in_admins` is 1 or more: the club has a working admin. Stop.
   - Both are 0: continue with step 2.
   - `signed_in_admins` is 0 and `invited_admins` is 1 or more: first ask an
     invited admin to sign in with the invited Google address. That claims
     the row and no database write is needed. If none of them can sign in,
     continue with step 2.

2. Choose an approved member who has signed in and whom the club trusts.
   Promote that one row. The advisory lock is the same one the API takes for
   role changes, so the repair cannot race a live request:

   ```sql
   BEGIN;
   SELECT pg_advisory_xact_lock(724359682);
   UPDATE users SET role = 'admin', updated_at = now()
   WHERE lower(email) = lower('member@example.com')
     AND membership_status = 'approved'
   RETURNING id, email, auth0_id, role, membership_status;
   ```

   Read the result before you end the transaction. `psql` prints `UPDATE n`.

   - `UPDATE 1`, and the row is the member you chose: run `COMMIT;`.
   - Any other count: run `ROLLBACK;`. `UPDATE 0` means the address is wrong
     or the member is not approved. `UPDATE 2` or more means old rows differ
     only in letter case: find the right one with
     `SELECT id, email, auth0_id FROM users WHERE lower(email) = lower('member@example.com');`
     and repeat the `UPDATE` with `WHERE id = '<that id>'` in place of the
     email match.

   Do not promote a pending, rejected or removed member: the API ignores an
   admin role without approved membership.

3. Ask that member to reload the app and open `/admin/members`. They can then
   promote other admins in the normal way. No deploy or restart is needed.

Record who was promoted and why. This is the only supported manual write to
`users`.

### Build Failures
```bash
# View Cloud Build logs
gcloud builds list --limit=5
gcloud builds log BUILD_ID
```
## Push notifications

When `FIREBASE_PROJECT_ID` is configured, FCM uses Application Default Credentials
from the Cloud Run runtime account. Local development can supply a JSON credentials
override through `FIREBASE_CREDENTIALS`.

Before deployment, verify that the Firebase project's `fcm.googleapis.com` API is
enabled and the **runtime** service account has `cloudmessaging.messages.create`
(for example through `roles.firebasecloudmessaging.admin`). The GitHub deployer
identity is not the runtime identity. Preview deploys set
`NOTIFICATIONS_DISABLED=true` for the API and worker. To verify a device as an
approved admin, open **Profile → Push notifications**, enable the current device,
and select **Send test notification**. The diagnostic sends only to the signed-in
admin's enrolled devices, bypassing the deployment and club stops. Automatic
events remain suppressed. The response reports provider acceptance. Check the
device itself to confirm receipt.

Frontend builds embed only the public Firebase web configuration in
`firebase-messaging-sw.js`. The worker initializes on every start, including when
no page is open. It has a separate scope from the PWA worker, and `getToken` uses
that exact registration. The worker is served with `Cache-Control: no-cache`.
FCM displays notification payloads once; the worker handles clicks and data-only
messages. Signed-in members with existing permission refresh their device token.
The profile page can retry registration when permission exists but registration
failed. Foreground messages appear as a link in the app.

Automatic email alerts and their preference controls are removed. Historical
email delivery fields and old preference columns are retained. Explicit admin
invitation emails use their separate service and existing sending controls.

After deployment, verify startup reports FCM initialization, then use a test
member/device to check foreground, background, and closed-page delivery. Open a
session notification and confirm it navigates to that session. Browser permission
alone does not prove a token is registered or a notification reached the device.
`push_sent` means FCM accepted at least one device delivery; it remains false when
there are no tokens or all devices fail. No live notifications were sent during
local verification.

## Production logging and metrics

Production and preview deployments keep the OTLP exporter disabled, use
request-based Cloud Run billing, and scale to zero. Use Google Cloud Logs
Explorer and Cloud Run / Cloud Monitoring for operational visibility. See
[OBSERVABILITY.md](OBSERVABILITY.md) for queries, cost notes, rollout checks and
rollback guidance. Background reminder timing is an accepted interim tradeoff
under request-based billing and is tracked in issue #99.

## Private notification worker

The private notification worker runs from the same backend image as the API. Set repository variable `NOTIFICATION_WORKER_ENABLED=true` only after configuring `NOTIFICATION_WORKER_RUNTIME_EMAIL` (existing runtime account with FCM permission) and `NOTIFICATION_SCHEDULER_EMAIL` (dedicated existing scheduler identity). Enable Cloud Scheduler API and give the deploying identity permission to deploy the private service, set that service's invocation IAM and manage scheduler jobs; authorize it to act as the two configured accounts. The scheduler service agent needs the normal OIDC token-minting permission. Do not grant project-wide invocation access.

The deployment script creates `rally-notifications` and updates its existing drain and health jobs in place. Both run every twelve hours on UTC time. The drain starts at 00:00 and 12:00 UTC and the health check follows two minutes after each drain starts. This limits scheduled database access to two windows per day so the Neon free compute quota lasts the month. Push delivery and retries wait for the next drain. The second RSVP reminder is only valid between 60 hours before start and the RSVP deadline (default 50 hours), so a reminder whose window falls between runs is skipped. PRs use independent `rally-notifications-pr-N` services, jobs, audiences and Neon databases, with automatic delivery paused. PR close deletes its scheduler before its worker. Worker deployments never mutate the public API service. Secret environment values go through a mode-600 temporary env file which is removed on exit. The worker does not migrate or expose member/admin/money routes.

The worker verifies Google's signed OIDC token, exact audience and verified scheduler email in addition to private Cloud Run IAM. An unauthenticated or member token cannot invoke it. Custom audiences permit the first deployment to start with a known audience before Cloud Run generates its URL: [Google Cloud custom audience documentation](https://docs.cloud.google.com/run/docs/configuring/custom-audiences).

The API and production deployment require a provisioned worker when delivery is enabled.
For initial setup, deploy with `NOTIFICATIONS_DISABLED=true`, configure the worker and Scheduler
identities and IAM, then set `NOTIFICATION_WORKER_ENABLED=true`. Verify the worker and both jobs
before enabling delivery. Only the private worker scans scheduled reminder stages. The explicit
migration sets the rollout cutoff and retains it on repeated runs.

The health job returns 503 when durable work is more than five minutes overdue, including
when FCM initialization fails. Terminal failed, partial, and uncertain delivery outcomes emit
aggregate error logs even when the drain succeeds. Configure operator alert routing for the
Scheduler job logs before activating production delivery.
