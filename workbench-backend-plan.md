# Workbench — Backend implementation plan

Status: implemented as the independent `workbench-service` repository, extracted from the collection backend with approved GitHub contributors and lower read limits preserved. Production migrations, OAuth registration, real whitelist provisioning, deployment, and frontend integration remain release steps. Live PostgreSQL/Redis verification requires explicit test infrastructure.
Updated: 2026-11-10.

## 1. Scope and module boundaries

Visitors may list and use tools without signing in. Only manually approved GitHub users may establish a Workbench session and submit tools. Contributor approval and hosting-source approval are independent: an active contributor may submit from any active approved source, including organization hosts. This supersedes anonymous submissions and the earlier two-route limit.

The standalone Go module is `github.com/iotatfan/workbench-service`, with its own application, configuration, connections, migrations, middleware, tests, and Docker deployment. It imports no collection-backend packages and requires no collection JWT, admin, Cloudinary, or short-link credentials. Gin, GORM, and the existing PostgreSQL/Redis instances are reused. Workbench has separate `auth/`, `contributors/`, `sources/`, `tools/`, and `ratelimit/` packages, composed in `internal/workbench/module.go`. Auth owns OAuth, session storage and middleware; contributors owns typed principals and approval checks; sources owns deployed-URL rules and host approval; tools owns catalog validation/persistence; ratelimit owns feature-wide distributed limits and proxy-aware client identity.

Provider identity lookup, authentication storage, contributor lookup, catalog persistence, and rate limiting use narrow injectable interfaces. Tool creation accepts an explicit typed contributor principal, without depending on OAuth handlers, cookies, or GitHub access tokens. Workbench sessions and existing admin JWTs have separate authority.

Favorites, recents, and view preferences stay local to the visitor. No public whitelist, approval request, administrative mutation, deployment, moderation, or tool edit/delete endpoint is added.

## 2. Data and manual administration

### Hosting sources

`workbench_github_sources` retains UUID ID, optional numeric GitHub account ID stored as text, manually verified display login, unique lowercase approved `account.github.io` hostname, active/revoked status, and required verification/lifecycle timestamps. The exact approved hostname establishes hosting authority. Numeric IDs, contributor logins, account renames, and organization membership never move approval automatically.

Source revocation hides dependent tools on the next server read; restoration exposes still-active tools again. Referenced hostnames cannot be changed. Add a new source and explicitly review/migrate affected tools instead.

### Contributors

`workbench_contributors` contains UUID ID, unique positive numeric GitHub user ID stored as text, operator-managed display login, active/revoked status, verification timestamp, and lifecycle timestamps. Operators verify real users and maintain rows directly in PostgreSQL. No contributor is trusted by default. Organization membership grants no automatic sign-in permission.

Contributor revocation blocks login and further authenticated operations; existing published tools remain visible unless independently disabled or their hosting source is revoked. Revoked sessions are invalidated on the next authenticated request. Restoring a contributor does not restore a deleted session; sign in again.

### Tools and migrations

`workbench_tools` retains UUID ID, source FK, name, description, unique canonical full URL, category, active/disabled status, and timestamps. New `created_by_contributor_id` is a nullable contributor FK for historical compatibility. Every new API submission requires and records an authenticated contributor; existing tools retain null attribution. Attribution is not exposed publicly. Resolve public `githubLogin` from the source, not the submitter.

The additive `20261110_workbench_contributors.sql` migration follows the existing source/tool schema inside the existing migration transaction. It preserves all historical tools/sources and creates no approvals. Run migrations only against the explicitly intended database after review. Operator metadata corrections, tool disabling, revocation, and related changes remain direct SQL work. For multi-row transactions, acquire contributor locks before source locks.

## 3. API contract

All Workbench responses use `Cache-Control: no-store`. Frontend catalog caching is independent; revocation affects subsequent server reads, while an already cached frontend copy remains until refreshed.

| Method | Route | Behavior |
| --- | --- | --- |
| GET | `/api/workbench/v1/tools` | Public catalog; anonymous use remains available |
| POST | `/api/workbench/v1/tools` | Active contributor session, exact frontend Origin, and CSRF required |
| GET | `/api/workbench/v1/auth/github` | Begin GitHub OAuth login |
| GET | `/api/workbench/v1/auth/github/callback` | Validate OAuth, contributor approval, and establish session |
| GET | `/api/workbench/v1/auth/session` | Inspect current approved session |
| POST | `/api/workbench/v1/auth/logout` | Validate session/CSRF, delete session, clear cookie; 204 |

### Catalog reads

Return `200 {"tools":[...]}` with active tools joined to currently active source rows. Confirm each stored canonical URL matches its source hostname. Sort by name using PostgreSQL C collation, then ID. An empty catalog returns `{"tools":[]}`; database or Redis outages return 503, never an empty success. Pagination and server-side search remain deferred.

Public items retain this shape:

```json
{
  "id": "server-generated-uuid",
  "name": "JSON Formatter",
  "description": "Format and inspect JSON.",
  "url": "https://example-owner.github.io/json-formatter/",
  "category": "Developer",
  "githubLogin": "example-owner",
  "createdAt": "2026-11-10T03:00:00Z"
}
```

Identities above are illustrative, not approved accounts.

### Authenticated creation

Accept only `name`, optional `description`, `url`, and `category`. Trim metadata and enforce Unicode-code-point limits: name 1–100, description 0–1,000, category 1–50, input URL 1–2,048. Omitted description is empty. Reject malformed JSON, null or duplicate fields, undocumented fields, invalid UTF-8, and metadata NULs. Treat text as plain text. Limit the request body to 8 KiB, including streamed bodies.

Enforce client/global limits, enabled authentication, active session, exact frontend Origin/CSRF, and contributor quota before creation. Canonicalize the URL, then in one database transaction lock the active contributor followed by the active source. Validate both before duplicate detection; insert the canonical URL and contributor attribution; commit before returning `201 {"tool":{...}}`. A database unique constraint handles concurrent duplicates without updating existing metadata. Row locks serialize creation against contributor/source revocation.

### Sessions and errors

The session endpoint returns `{"user":{"id":"...","githubUserId":"...","githubLogin":"..."},"csrfToken":"..."}`. User ID is the local contributor UUID; GitHub numeric ID is a string, and display login remains operator-managed. Do not return provider or session tokens.

Errors use `{"error":{"code":"...","message":"...","toolId":"..."}}`, with `toolId` only on duplicates.

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `invalid_input` | Malformed metadata or deployed URL |
| 400 | `invalid_oauth_state` | Missing, mismatched, expired, or replayed OAuth state/browser binding |
| 401 | `authentication_required` | Missing/expired/invalid Workbench session |
| 403 | `contributor_not_whitelisted` | Contributor approval missing/revoked |
| 403 | `invalid_csrf` | Missing/mismatched frontend Origin or session CSRF token |
| 403 | `source_not_whitelisted` | Hosting source missing/revoked |
| 409 | `tool_already_exists` | Canonical URL already exists; includes existing toolId |
| 413 | `payload_too_large` | Body exceeds 8 KiB |
| 429 | `rate_limited` | Request or contributor budget exhausted |
| 503 | `service_unavailable` | Required service unavailable or GitHub auth disabled |

OAuth callbacks redirect to the fixed configured frontend `/auth/callback` with no credentials in the URL. Failures use only the fixed query error codes `oauth_failed`, `contributor_not_whitelisted`, or `service_unavailable`. Invalid OAuth state instead returns the structured 400 error. Client-supplied return URLs are ignored.

## 4. Authentication and browser security

Use GitHub OAuth authorization-code flow with PKCE S256, unpredictable state, and a separate unpredictable browser-binding cookie. Request no repository, email, or organization scopes; identity comes from authenticated `GET https://api.github.com/user` after server-side code exchange. Preserve numeric identity exactly and require a user account. Provider requests have bounded duration/response size, fixed endpoints, and no redirect following. Discard GitHub access tokens after lookup; never persist or return them.

OAuth records expire after ten minutes. Redis atomically validates the hashed browser binding and consumes the record once; invalid binding does not consume another browser's transaction. The browser-bound OAuth cookie is Secure, HttpOnly, SameSite=Lax, host-only, and Path=/; starting another login replaces that browser's binding cookie.

Session tokens are opaque random 256-bit values, stored only under hashed Redis keys. Session records contain local contributor ID, stable GitHub ID, session-bound CSRF token, and eight-hour absolute expiration, without sliding renewal. The `__Host-workbench_session` cookie is Secure, HttpOnly, SameSite=Lax, Path=/, with no Domain. Successful login rotates the existing session; logout removes the server record and clears the cookie.

Session inspection and protected operations recheck contributor approval against PostgreSQL. No GitHub API call occurs during catalog GET or POST. Creation revalidates approval inside its transaction to prevent a middleware-to-insert race. Missing OAuth configuration never restores anonymous submissions.

Mutating authenticated requests require both exact configured frontend Origin and the session token's `X-CSRF-Token`. CORS allows only that exact origin with credentials and the Content-Type/CSRF headers. Admin JWTs cannot authorize Workbench operations and Workbench sessions cannot authorize admin/collection operations.

Application Workbench logs omit URL queries, cookies, authorization headers, provider bodies, and panic values. Configure external ingress/access logs to redact OAuth code/state queries too. Never render metadata as HTML. Approval does not verify site contents, reachability, redirects, or continued account ownership.

## 5. URL eligibility

Accept only deployed HTTPS single-label `account.github.io` URLs matching an exact active source. Reject credentials, IP hosts, nested subdomains, HTTP, non-default ports, malformed hosts, repository links, custom domains, literal backslashes, and unencoded whitespace/control characters.

Normalize scheme/host case, default HTTPS ports, root slash, and browser dot segments including encoded dots. Preserve path case, repeated and meaningful trailing slashes, query order, fragments, and empty query/fragment delimiters. Distinct query/fragment variants remain distinct tools. Never fetch submitted URLs, infer approval from contributors, scrape metadata, or deploy repositories. Shared fixtures live in `internal/workbench/sources/testdata/url_rules.json`.

## 6. Distributed limits and configuration

Fixed 60-second budgets are independent by operation and shared across replicas:

| Operation | Per client | Global |
| --- | ---: | ---: |
| Catalog GET | 30 | 300 |
| Tool POST | 10 | 100 |
| Session GET | 60 | 600 |
| Login start | 10 | 100 |
| OAuth callback | 10 | 100 |
| Logout | 10 | 100 |

Submissions additionally allow ten per authenticated contributor per minute. Named constants, atomic Redis scripts, hashed client identifiers, and expiring keys enforce limits. Global budgets bound client-key creation; denied requests do not create client keys. OPTIONS consumes no quota. Return 429 with `Retry-After: 60`, or 503 when Redis cannot enforce controls, before database work. Redis operations have a two-second deadline. Only registered protected Workbench routes bypass the legacy limiter.

Settings:

Configuration accepts optional `config.yml` or explicit environment-only settings without creating a file. `PORT` overrides `SERVER_PORT`/`server.port`, then defaults to 8080. Existing `postgres.*` and `redis.*` keys keep their underscore environment names. Use the same Redis database number as before to retain key visibility. Runtime PostgreSQL access uses a dedicated restricted Workbench role; migrations use separate table-owner credentials and never run during API/container startup.

| YAML key | Environment override |
| --- | --- |
| `workbench.frontend_origin` | `WORKBENCH_FRONTEND_ORIGIN` |
| `workbench.trusted_proxies` | `WORKBENCH_TRUSTED_PROXIES` (comma-separated IPs/CIDRs) |
| `workbench.github.client_id` | `WORKBENCH_GITHUB_CLIENT_ID` |
| `workbench.github.client_secret` | `WORKBENCH_GITHUB_CLIENT_SECRET` |
| `workbench.github.callback_url` | `WORKBENCH_GITHUB_CALLBACK_URL` |

All three GitHub settings empty disables authentication/submissions, retaining public reads. Partial settings fail startup validation. Enabled authentication requires an exact HTTPS frontend origin without a trailing slash, and an exact HTTPS callback path `/api/workbench/v1/auth/github/callback` on the same parent site. Separate IP hosts are rejected. Local authenticated development also uses HTTPS. Empty frontend origin disables cross-origin access.

Trust only verified ingress peer IPs/CIDRs; empty trusted proxies ignores forwarding headers and groups visitors behind one proxy into the same client budget. Verify Railway ingress configuration before relying on per-client limits. No secrets belong in documentation or source control.

## 7. Frontend integration, verification, and release

Frontend work remains separate: use login/logout controls, navigate to backend login initiation, handle the fixed `/auth/callback`, load session state with credentials included, retain the CSRF token in memory, attach credentials/Origin/CSRF to submissions and logout, and show submission controls only to approved signed-in users. Browser catalog caches reduce normal reads but must handle manual refresh, 429 Retry-After, and stale catalog data after revocation. Tool use stays anonymous; metadata must render as text.

Verification covers approved/unapproved/renamed identities, state expiry/replay/browser binding, provider errors, numeric-ID precision, session rotation/expiry/logout, CSRF, revoked contributor invalidation, admin-token isolation, CORS/cookies/fixed redirects, and log redaction. Persistence cases cover legacy unattributed tools, attribution on new tools, current source filtering, deterministic ordering, duplicate races, and contributor/source revocation ordering. Redis integration cases cover atomic one-use state, independent client/global/contributor budgets, expiration, concurrent thresholds, and required-service outages.

Run focused checks, `go test ./...`, and `go vet ./...`. Live tests: `go test -tags=integration -p 1 ./internal/workbench/...`, with explicit keyword-format `WORKBENCH_TEST_POSTGRES_DSN` for disposable PostgreSQL and a dedicated empty Redis at `WORKBENCH_TEST_REDIS_ADDR`. PostgreSQL tests create/drop isolated schemas; tests never read application credentials. Missing endpoints skip live cases and must be reported rather than treated as verified behavior.

Release requires registering the GitHub OAuth app with its exact callback, configuring secrets/HTTPS/proxies, applying reviewed additive migrations when needed, provisioning verified source and contributor rows, deploying the standalone API against existing resources, verifying login/logout/revocation and anonymous reads, then switching frontend API routing/callback and deploying the collection-backend cleanup. Existing tables, rows, SQL migration contents, Redis keys and session records are retained; no data copying or reset is required. If the API hostname changes, users must sign in again because cookies are host-only. Only the standalone service owns Workbench migration execution after cutover. Do not run production migrations implicitly. Keep AGENTS.md, README, and configuration examples synchronized.

## 8. Deferred decisions

Content moderation, source quotas, restrictions on URL query/fragment variants, pagination, public approval/whitelist administration, custom-domain support, automated metadata/reachability checks, cloud favorites, per-user installations, and repository deployment remain separate decisions. Restricted sign-in adds accountability and prevents anonymous catalog pollution; it does not establish content safety or eliminate abuse by an approved contributor.
