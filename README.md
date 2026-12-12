# Workbench Service

Independent Go API for the shared Workbench tool catalog. Extracted from the
collection backend; it has no dependency on that repository or its credentials.
The service retains PostgreSQL data, Redis namespaces, and six Workbench routes.
Approved contributors can submit tools from their own GitHub Pages hostname or an
external hostname covered by their exact or wildcard approval.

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
HTTPS URL, and category, with strict metadata and 8 KiB body limits. An invalid URL
returns `400 invalid_input`. A valid URL on a hostname the contributor lacks
permission to use returns `403 source_not_whitelisted`. Duplicates cannot overwrite
metadata. [Backend plan and hostname policy](workbench-backend-plan.md)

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
frontend-cached copies remain until refreshed. Render metadata as text. Explain
that submissions require an own-account Pages URL or an external hostname covered
by an exact or wildcard approval for the signed-in contributor. Display the
server's hostname eligibility error for an unapproved hostname.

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

Run `go run ./cmd/migrate` (or `/app/workbench-migrate` inside the container)
explicitly with table-owner credentials after reviewing the five embedded
Workbench SQL files. The hostname approval migration adds
`workbench_source_host_approvals` with an empty initial allowlist. The wildcard
migration extends the existing hostname constraint and preserves approval rows.
Follow the release order below before granting new external hostnames or patterns.

When upgrading a deployment that still uses `workbench_github_sources`, first
review and back up those approvals. Stop the API version that uses that table
before applying the migration. The ownership migration copies published hostname
and login snapshots, disables tools previously hidden by revoked sources, and
removes the obsolete source foreign key, table, and guard. It preserves tool IDs,
URLs, timestamps, and existing attribution. Legacy source approvals require
independent verification before any new hostname grants. Reruns skip incompatible
legacy bootstrap DDL.

### Contributor approval

`workbench_contributors` governs GitHub sign-in and contributor eligibility.
Manually verify the GitHub numeric user ID and username before inserting an
active row. This example uses the account `Iotatfan`.

```sql
INSERT INTO workbench_contributors
    (github_user_id, github_login, status, verified_at, created_at, updated_at)
VALUES ('42773954', 'Iotatfan', 'active', now(), now(), now());
```

This account can sign in and submit `https://iotatfan.github.io/...` URLs
under its contributor approval. The API reserves the `.github.io` namespace for
own-account Pages submissions and rejects GitHub repository URLs.

OAuth verifies the stable numeric ID and a case-insensitive match with the
approved username. If an account is renamed, manually reverify and update its row,
then sign in again. Sessions bind that verified username; old sessions are deleted
on their next authenticated request after a username change. Pre-upgrade sessions
without this binding require a fresh login. Ownership changes at GitHub are not
polled during the eight-hour session; revoke the contributor when necessary.

Reuse PostgreSQL and the existing Redis database and `workbench:*` namespace.
No Redis flush, session copying, or tool recreation is needed.

### External hostname approval

Before granting an approval, verify that the active contributor controls the
hostname or the full subdomain scope of the wildcard and can serve tools over
HTTPS. Store a lowercase ASCII hostname, using valid ASCII IDNA labels for
internationalized names. A grant covers all paths on the hostnames it matches.

- Use `tools.example.com` for an exact approval covering only that hostname.
- Use `*.example.com` to cover subdomains at any depth, including
  `tools.example.com` and `v2.tools.example.com`. Matching follows whole DNS
  labels. The apex `example.com` needs its own exact grant.

A wildcard pattern starts with a single `*.` followed by a domain with at least
two DNS labels. Contributors submit concrete HTTPS URLs such as
`https://tools.example.com/my-tool`. GitHub Pages hostnames remain subject to the
own-account rule.

After verification, use table-owner credentials and substitute the verified
GitHub identity and approval value in this example. Use a plain hostname for an
exact grant. Rerun the statement after re-verification to refresh the same
approval or to reactivate a revoked approval.
One returned row confirms the grant. Zero rows means the active identity did
not match.

```sql
WITH verified_contributor AS (
    SELECT id
    FROM public.workbench_contributors
    WHERE github_user_id = '42773954'
      AND lower(github_login) = 'iotatfan'
      AND status = 'active'
    FOR UPDATE
)
INSERT INTO public.workbench_source_host_approvals
    (contributor_id, hostname, status, verified_at, created_at, updated_at)
SELECT id, '*.example.com', 'active', now(), now(), now()
FROM verified_contributor
ON CONFLICT (contributor_id, hostname) DO UPDATE
SET status = 'active',
    verified_at = EXCLUDED.verified_at,
    updated_at = EXCLUDED.updated_at
RETURNING contributor_id, hostname, status;
```

Revoke the grant when the contributor loses control of its scope or when the
approval is withdrawn. Use the same literal hostname or wildcard value in the
revocation as in the grant. Rerunning this update leaves an already revoked
grant unchanged.

```sql
UPDATE public.workbench_source_host_approvals AS approval
SET status = 'revoked', updated_at = now()
FROM public.workbench_contributors AS contributor
WHERE approval.contributor_id = contributor.id
  AND contributor.github_user_id = '42773954'
  AND approval.hostname = '*.example.com'
  AND approval.status = 'active'
RETURNING approval.contributor_id, approval.hostname, approval.status;
```

Revocation blocks new submissions that depend on the revoked grant. A separate
active grant for the same contributor can still authorize a matching hostname.
Contributor revocation blocks all authenticated activity for the contributor.
Published tools stay visible and retain their actual hostname and author
snapshots. Disable a published tool separately through `workbench_tools.status`.
Historical unattributed tools retain null contributor attribution.

### Runtime role

Provision a separate runtime login through operator-controlled administration,
with no ownership, superuser, role-creation, or database-creation privileges. Use
the existing table-owner login only for migrations and manual administration.
After migration, grant the runtime role the privileges below. Exact and wildcard
approvals use the same runtime privileges.

```sql
GRANT USAGE ON SCHEMA public TO workbench_runtime;
GRANT SELECT ON TABLE public.workbench_contributors TO workbench_runtime;
GRANT UPDATE (updated_at) ON public.workbench_contributors TO workbench_runtime;
GRANT SELECT, INSERT ON TABLE public.workbench_tools TO workbench_runtime;
GRANT SELECT (contributor_id, hostname, status)
    ON TABLE public.workbench_source_host_approvals TO workbench_runtime;
GRANT UPDATE (updated_at)
    ON TABLE public.workbench_source_host_approvals TO workbench_runtime;
```

PostgreSQL requires an UPDATE privilege on at least one column for each table
locked through `SELECT ... FOR UPDATE` or `SELECT ... FOR SHARE`. Tool creation
locks the contributor first and then the matching external hostname approval
through commit. The runtime role can update only the timestamp on each approval
table. [PostgreSQL SELECT privileges](https://www.postgresql.org/docs/17/sql-select.html)
Audit inherited and PUBLIC privileges so this login cannot access collection
tables, create schema objects, or become a table owner. Do not apply broad shared
schema privilege changes that would disrupt the collection backend. Role creation,
password provisioning, grants, and ownership changes are operator steps and are
not performed by this repository's migrations.

The contributor and hostname checks run before duplicate lookup. Catalog reads
validate the published hostname snapshot. The API performs URL validation locally.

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

### Upgrade a deployment with exact hostname approvals

1. Apply the wildcard migration with `go run ./cmd/migrate` or
   `/app/workbench-migrate` as the table owner.
2. Update every API replica and verify an existing exact grant still works.
3. Add the first verified wildcard grant. Verify a submission for a matching
   subdomain and check the public catalog for its URL.

During a mixed-version rollout or rollback, an exact-only replica can list tools
already published under wildcard grants. New submissions to that replica still
require an exact external approval or the contributor's own GitHub Pages hostname.

### Upgrade an own-account Pages deployment

1. Apply the explicit Workbench migration as the table owner.
2. Apply the runtime grants for `workbench_source_host_approvals`.
3. Update all API replicas and verify existing Pages submissions and catalog reads.
4. Grant the first verified external hostname. Verify an approved submission and
   its appearance in the public catalog.

Older Pages-only replicas omit published external tools from catalog responses,
so mixed versions or a rollback to Pages-only code can hide those entries while
their rows remain in PostgreSQL.

Deploy and verify this service against existing resources before deploying the
collection-backend cleanup. Update frontend API routing and GitHub's registered
callback. If the API hostname changes, users must sign in again because cookies
are host-only, even though Redis session records remain. Only this service should
own Workbench migration execution after cutover. Keep application and ingress
logs free of OAuth code/state queries, cookies, tokens, and credentials.

No remote repository, production infrastructure, data, or deployment is created
by local extraction. Moderation, pagination, and authentication redesign remain
outside its scope.
