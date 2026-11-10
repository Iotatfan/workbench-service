# Workbench Service

Independent Go API for the shared Workbench tool catalog. Extracted from the
collection backend; it has no dependency on that repository or its credentials.
The existing PostgreSQL tables, Redis keys, and six Workbench routes are retained.

## Run and configure

Use optional root `config.yml` based on `config.example.yml`, or configure entirely
through environment variables. The service never creates a configuration file.

```powershell
go run ./cmd/app
```

`PORT` takes precedence over `SERVER_PORT` or YAML `server.port`; otherwise the
port is 8080. Set PostgreSQL host/port/user/password/dbname and Redis
host/port/password/database using the existing underscore environment names,
such as `POSTGRES_HOST`, `POSTGRES_USER`, `REDIS_HOST`, and `REDIS_DATABASE`.
No admin password, JWT signing key, Cloudinary, or short-link credentials are used.

Set `WORKBENCH_FRONTEND_ORIGIN` to an exact origin without a trailing slash.
`WORKBENCH_TRUSTED_PROXIES` is a comma-separated list of verified ingress IPs/CIDRs;
empty ignores forwarding headers and groups clients behind one proxy together.
For Railway, verify the actual ingress network rather than trusting all proxies.

GitHub OAuth uses `WORKBENCH_GITHUB_CLIENT_ID`,
`WORKBENCH_GITHUB_CLIENT_SECRET`, and `WORKBENCH_GITHUB_CALLBACK_URL`. The callback
must be an exact HTTPS URL ending in `/api/workbench/v1/auth/github/callback`,
registered with your GitHub OAuth app. Frontend and API must be HTTPS under the
same parent site; local authenticated development also uses HTTPS. All three
GitHub settings empty disables login/submissions; partial settings fail startup.

The Docker image starts only `/app/workbench-service`, as a non-root user. It
accepts the same environment variables and contains a separate
`/app/workbench-migrate` executable; it does not run migrations automatically.
Docker builds require root `config.yml` in the build context and copy it to
`/app/config.yml`, owned by the runtime user with mode 0400. Environment variables
still override YAML values. Values embedded in this file become part of the image;
use environment overrides for deployment secrets. `.env` and Git history remain
excluded from the build context. Rebuild and redeploy after changing embedded YAML.

## API and frontend integration

| Method | Route | Access |
| --- | --- | --- |
| GET | `/api/workbench/v1/tools` | Public catalog |
| POST | `/api/workbench/v1/tools` | Approved contributor session and CSRF |
| GET | `/api/workbench/v1/auth/github` | Begin login |
| GET | `/api/workbench/v1/auth/github/callback` | Validate login and redirect |
| GET | `/api/workbench/v1/auth/session` | Inspect approved session |
| POST | `/api/workbench/v1/auth/logout` | Session and CSRF; 204 on success |

Catalog responses remain `{tools:[...]}` and `{tool:...}`. Errors retain
`{error:{code,message,toolId?}}`. POST accepts name, optional description, deployed
HTTPS GitHub Pages URL, and category, with strict metadata and 8 KiB body limits.
Duplicates cannot overwrite metadata. See [the complete contract](workbench-backend-plan.md).

Login uses PKCE, state, and one-use browser binding. Only manually approved stable
GitHub numeric user IDs can establish sessions; provider tokens are discarded.
The opaque `__Host-workbench_session` cookie is Secure, HttpOnly, host-only,
SameSite=Lax, and lasts eight hours without renewal. Contributor approval is
rechecked on authenticated requests and again inside the creation transaction.

The frontend must handle the fixed `/auth/callback` path, load sessions with
credentials included, and retain the returned `csrfToken` in memory. Submit tools
and logout with credentials and `X-CSRF-Token`; both also require the exact
configured frontend Origin. Tool use remains anonymous. CORS supports credentials
only for the configured frontend origin. All backend responses are no-store;
frontend-cached copies remain until refreshed. Render metadata as text.

Independent Redis fixed windows across replicas apply per minute:

| Operation | Per client | Global |
| --- | ---: | ---: |
| Catalog GET | 30 | 300 |
| Tool POST | 10 | 100 |
| Session GET | 60 | 600 |
| Login, callback, logout (each) | 10 | 100 |

Submissions additionally allow ten per contributor per minute. OPTIONS consumes
no quota. Exhaustion returns 429 with `Retry-After: 60`; unavailable Redis returns
503 before protected work or catalog queries. Database failures also fail closed.

## Database ownership and manual approvals

Run `go run ./cmd/migrate` explicitly with the existing Workbench table owner's
credentials only after reviewing both embedded SQL files. They remain unchanged
from the extraction and operate solely on `workbench_github_sources`,
`workbench_tools`, `workbench_contributors`, their indexes, and the source-hostname
guard. The migration command does not run collection AutoMigrate. Do not point
live tests or accidental startup commands at a production migration target.

Reuse the existing database, table names, Redis instance, Redis database number,
and `workbench:*` namespace. No table copying, recreation, or session reset is
required. Operators manually verify and insert sources and contributors; neither
is approved by default. Source approval authorizes one exact `account.github.io`
host, while contributor approval authorizes a verified human numeric GitHub ID.
An active contributor may submit tools from any active hosting source.

Provision a separate runtime login through operator-controlled administration,
with no ownership, superuser, role-creation, or database-creation privileges. Use
the existing table-owner login only for migrations and manual administration.
After creating a fresh runtime role, an owner may grant the following privileges
in the shared database (example role name only; do not embed a password):

```sql
GRANT USAGE ON SCHEMA public TO workbench_runtime;
GRANT SELECT ON TABLE public.workbench_github_sources,
    public.workbench_contributors TO workbench_runtime;
GRANT UPDATE (updated_at) ON public.workbench_github_sources TO workbench_runtime;
GRANT UPDATE (updated_at) ON public.workbench_contributors TO workbench_runtime;
GRANT SELECT, INSERT ON TABLE public.workbench_tools TO workbench_runtime;
```

The narrow UPDATE grants support `SELECT ... FOR UPDATE` on approval rows,
without granting updates to approval status or identity columns; see
[PostgreSQL privileges](https://www.postgresql.org/docs/17/ddl-priv.html).
Audit inherited and PUBLIC privileges so this login cannot access collection
tables, create schema objects, or become a table owner. Do not apply broad shared
schema privilege changes that would disrupt the collection backend. Role creation,
password provisioning, grants, and ownership changes are operator steps and are
not performed by this repository's migrations.

Revoke a contributor to block future authenticated activity while preserving
published tools. Revoke a hosting source to hide its tools on the next server
read, or set a tool to disabled. Use transactions, locking contributor rows before
source rows for related changes. Historical tools retain null contributor
attribution. Approval does not establish tool-content or redirect safety.

## Verify and release

```powershell
go test ./...
go vet ./...
go build ./cmd/app
go build ./cmd/migrate
go test -tags=integration -p 1 ./internal/workbench/...
```

Live tests require explicit disposable PostgreSQL through keyword-format
`WORKBENCH_TEST_POSTGRES_DSN`, and a dedicated empty Redis through
`WORKBENCH_TEST_REDIS_ADDR`. PostgreSQL tests create/drop isolated schemas; Redis
packages run sequentially to avoid interfering budgets. Tests never read another
service's configuration. Missing endpoints skip live cases and must be reported.

Deploy and verify this service against existing resources before deploying the
collection-backend cleanup. Update frontend API routing and GitHub's registered
callback. If the API hostname changes, users must sign in again because cookies
are host-only, even though Redis session records remain. Only this service should
own Workbench migration execution after cutover. Keep application and ingress
logs free of OAuth code/state queries, cookies, tokens, and credentials.

No remote repository, production infrastructure, data, or deployment is created
by local extraction. Moderation, pagination, and authentication redesign remain
outside its scope.
