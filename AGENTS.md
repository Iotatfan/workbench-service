# Workbench Service

Always load `golang-how-to` for Go coding, review, debugging, or setup tasks.

## Architecture

- Independent module `github.com/iotatfan/workbench-service`; never import or replace the collection backend's module, or depend on files in another repository.
- `cmd/app` owns configuration, connections and server lifecycle; `cmd/migrate` applies only embedded Workbench SQL on explicit operator request. The API/container never migrates automatically.
- `internal/workbench/auth`, `contributors`, `sources` (pure URL rules), `tools`, and `ratelimit` own their respective behavior. `internal/workbench/module.go` composes narrow injected interfaces. Keep OAuth separate from tool services.
- `internal/router` registers routes; `internal/middleware` owns exact-origin credentialed CORS and logs that exclude authentication material; `internal/server` composes the HTTP server. Infrastructure clients live in `pkg/database` and `pkg/cache`.

## Operation and secrets

- Docker builds require root `config.yml` in the build context. The runtime image explicitly includes it at `/app/config.yml`, owned by UID/GID 65532 with mode 0400; environment overrides still apply. Do not print configuration values. Embedded YAML changes require rebuilding and redeploying.

- `go run ./cmd/app` accepts optional root `config.yml` or environment-only configuration. Never inspect/copy local configuration, `.env`, process secrets, or another repository's history. Do not print credentials, tokens, cookies, or OAuth callback queries.
- Preserve `workbench.*`, `postgres.*`, and `redis.*` keys with underscore environment bindings. `PORT` overrides `SERVER_PORT`/YAML, then defaults to 8080. No collection JWT, admin, Cloudinary, or short-link settings are required.
- GitHub OAuth requires complete `workbench.github.client_id`, `client_secret`, and `callback_url`, HTTPS frontend/callback URLs on the same parent site, and the exact callback route. All empty disables auth/submissions; partial configuration fails startup.
- Preserve tool and contributor records, external hostname approvals, and Redis namespaces. The explicit ownership migration removes the obsolete source table after backfilling tool hostname and login snapshots. Old unbound sessions require a fresh login. Stop API versions that use the obsolete source table before the ownership migration. For external hostname support, apply the migration explicitly, grant the runtime role its hostname approval privileges, update every API replica, then provision verified hostname approvals. Use a restricted Workbench runtime role and separate table-owner credentials for explicit migrations. Never run migrations or provision roles against a configured database without an explicit request.
- When upgrading an exact-host deployment, apply the explicit wildcard migration and update every API replica before provisioning wildcard grants.

## API and security invariants

- Preserve the six `/api/workbench/v1` routes, response envelopes, no-store headers, cookie names/flags, CSRF checks, OAuth PKCE/browser binding, and request budgets documented in README and the backend plan.
- Catalog reads and tool use are public. Creation requires a current active contributor, CSRF, and an eligible HTTPS hostname. Admin JWTs grant no Workbench authority.
- Operators manually manage `workbench_contributors` for sign-in and `workbench_source_host_approvals` for external hostnames. Verify the numeric GitHub ID and case-insensitive approved username during OAuth. Sessions bind that username and username edits invalidate old sessions. Derive the contributor's own Pages hostname from the approved login. External grants require verified control by the contributor. An exact grant covers one canonical ASCII hostname. A leading `*.` wildcard covers proper subdomains at any depth on DNS label boundaries. The wildcard base itself requires a separate matching grant. Submitted URLs use concrete HTTPS hostnames. Reserve `.github.io` for own-account Pages submissions. Never fetch tool URLs or automatically transfer approval after a GitHub rename.
- Creation locks and rereads the active contributor, then locks one matching active exact or wildcard approval for an external hostname, inside one context-aware transaction through commit. Validate the username binding and canonical hostname before duplicate lookup. Preserve unique canonical URLs and nullable historical attribution. Contributor revocation blocks authenticated work. Revoking one hostname grant blocks submissions that depend on it. Other matching active grants remain effective. Published tools retain their actual hostname and author snapshots and remain visible until disabled separately. Fresh and legacy migrations must be rerunnable without replaying obsolete source DDL.
- All Redis controls fail closed with 503. GET budgets are 30/client and 300/global per minute; other budgets and independent scopes remain unchanged. OPTIONS is quota-free. Only explicitly configured ingress peers may supply client forwarding headers.

## Verification and maintenance

- Run focused tests, `go test ./...`, `go vet ./...`, and builds for both commands. Run gofmt on changed Go files. Do not change generated or unrelated files.
- Live tests use only explicit disposable `WORKBENCH_TEST_POSTGRES_DSN` and a dedicated empty Redis at `WORKBENCH_TEST_REDIS_ADDR`; use `go test -tags=integration -p 1 ./internal/workbench/...`. Missing endpoints skip live cases and must be reported.
- Update this guide, README, configuration example and `workbench-backend-plan.md` when verified behavior, routes, configuration or operations change. Report both code and guide changes.
