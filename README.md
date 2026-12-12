# git2

> **Your company's Git server, on your own machines.**
> Open source · Self-hosted · One command to install · One bucket to back up and restore everything.

**Repos:** [git2](https://github.com/git2-project/git2) · [git2-codeplane](https://github.com/git2-project/git2-codeplane) · [git2-runner](https://github.com/git2-project/git2-runner) · [git2-deploy](https://github.com/git2-project/git2-deploy)

This is the core repo: the shared contracts and every control-plane service except the Git engine and the CI runner.

## What lives here

| Path | What it is |
| :--- | :--- |
| `contracts/` | OpenAPI specs for public APIs and gRPC protos shared between services |
| `web/` | React apps for both planes, **Dash** for developers and **Admin** for IT, with a shared UI kit. See [`web/README.md`](web/README.md) |
| `dash-api/` | Repos, code browsing, merge requests, review, issues, search |
| `admin-api/` | Users, teams, instance settings, runner management, audit log |
| `auth-svc/` | Sign-in for both planes, tokens, SSO and LDAP |
| `ci-svc/` | `.git2-ci.yml` spec, pipeline scheduling, job queue, logs, artifacts |
| `gateway/` | TLS termination, routing, static web assets |
| `backup-svc/` | Encrypted (`age`) snapshots of the database, repos, `git2.yaml` and secrets into one bucket, plus full restore |
| `cmd/git2/` | Single binary entrypoint that runs the services above |
| `internal/` | Go packages shared by the services: config, Postgres, Redis, JWT, passwords, HTTP helpers, rate limiting |
| `migrations/` | SQL migrations, applied in filename order by `make migrate`. One schema per service (`auth_svc`, …) |

The Git engine (`git-svc`) lives in [git2-codeplane](https://github.com/git2-project/git2-codeplane), the CI job executor in [git2-runner](https://github.com/git2-project/git2-runner), and install/upgrade tooling in [git2-deploy](https://github.com/git2-project/git2-deploy).

## Architecture

```
            browser / git client
                    │
                ┌───▼────┐
                │gateway │  TLS, routing, static UI
                └───┬────┘
      ┌────────┬────┴────┬─────────┬──────────┐
  dash-api admin-api  auth-svc   ci-svc   backup-svc
      └────────┴────┬────┴─────────┴──────────┘
                    │ gRPC
        ┌───────────┼──────────────┐
   PostgreSQL   git-svc         runners
  (data + outbox) (codeplane)  (git2-runner)
```

- **Services:** Go, talking gRPC internally; OpenAPI for public APIs.
- **State and events:** PostgreSQL holds all data, and a transactional outbox carries events such as `repo.pushed` and `pipeline.finished`. Redis holds sessions, rate limits and caches. No Kafka or NATS.
- **Object storage:** `gocloud.dev/blob`: S3, GCS, Azure Blob, R2, SeaweedFS, Garage, Ceph or local disk.
- **Telemetry:** OpenTelemetry.

## Status

Early development, on the 9-week plan in the [org README](https://github.com/git2-project). `auth-svc` runs today; the other services are still to come.

## Development

Open the repo in the devcontainer (VS Code → *Reopen in Container*). It has Go 1.26, `psql` and a Redis service. The database is the team's Supabase project (dev only), reached through `POSTGRES_DSN`.

```bash
cp env.example .env    # fill in POSTGRES_DSN and JWT_SECRET (openssl rand -hex 32)
make migrate           # apply migrations/ to POSTGRES_DSN (make show-migrations lists them)
make run               # Go API on :8080, Ctrl-C stops it
make tests             # go test ./...
```

For the web apps, run `cd web && pnpm install && pnpm dev` next to `make run` and open http://localhost:5173 (details in [`web/README.md`](web/README.md)).

CI (`.github/workflows/`) runs on every pull request: `ci` (gofmt, vet, build, migrations applied to a throwaway Postgres, `go test -race`), `web` (typecheck, lint, test, build), `migrations-check` (`helpers/ci/check-migrations.sh`: names, numbering, first-line comments, no edits to existing files) and `changelog` (the PR touches `CHANGELOG.md`, or carries the `no-changelog` label).

Outside the devcontainer, `make deps` starts Redis from `docker-compose.dev.yml` first. Set `TEST_POSTGRES_DSN` to a throwaway database to include the Postgres integration test in `make tests`.

### auth-svc API

| Method | Path | |
| :--- | :--- | :--- |
| `POST` | `/api/auth/register` | `{email, username, password}` → `201` user. **Development only** (FR-20): not mounted when `ENVIRONMENT=prod` (404) |
| `POST` | `/api/auth/login` | `{email, password}` → user; tokens in `X-Access-Token` / `X-Refresh-Token` headers |
| `POST` | `/api/auth/refresh` | `{refresh_token}` → new token pair in the same headers; a replayed old token ends the session |
| `POST` | `/api/auth/logout` | bearer access token + optional `{refresh_token}`; revokes both, always `200` |
| `GET` | `/api/auth/me` | bearer access token or PAT → current user |
| `GET` | `/api/auth/tokens` | bearer access token → the caller's personal access tokens (never their values) |
| `POST` | `/api/auth/tokens` | `{name, scopes, expires_at?}` → `201` token; the value, shown once, in `X-Personal-Access-Token`. Scopes `read` (GET/HEAD, clone, fetch) and `write` (also push and every other method) |
| `DELETE` | `/api/auth/tokens/{token_id}` | revokes the token; it is refused from the next request on |
| `GET` | `/api/auth/ssh-keys` | bearer access token → the caller's SSH keys with their SHA256 fingerprints |
| `POST` | `/api/auth/ssh-keys` | `{key, title?}` → `201` key; a key already on any account → `409` |
| `DELETE` | `/api/auth/ssh-keys/{key_id}` | deletes the key; it can be added again |
| `GET` | `/api/auth/ldap` | `{enabled}`: whether the sign-in page shows the LDAP form |
| `POST` | `/api/auth/ldap/login` | `{username, password}` with directory credentials → as `/login`; the first sign-in links or creates the account, every sign-in syncs teams from LDAP groups |
| `GET` | `/api/setup/status` | `{needs_setup}`: true while no active admin exists |
| `POST` | `/api/setup/admin` | `{setup_token, email, username, password}` → `201` first admin. The token is printed once in the log at startup (or set with `GIT2_SETUP_TOKEN`), works for one hour and only once; `409` after setup |

## Contributing

- Work stays inside this repo's scope. Changes to shared contracts go through a PR approved by every affected owner.
- Every PR ships with tests and needs one human review before merge.
