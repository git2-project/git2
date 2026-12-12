# Deploying git2 core, identity lane: the manual for Deploy

**Audience:** Deploy (Ceyda) and her coding agent, for git2's install and admin guide (git2-deploy#41), Compose, `git2ctl` and the Helm chart.

**Scope:** what the Admin & Identity lane needs from an install:
- **auth-svc:** accounts, sign-in, sessions, OIDC, LDAP, PATs, SSH keys;
- **admin-api;**
- **Admin** (the web app under `/admin/`).

They run inside the **git2 core** binary (`cmd/git2`), next to dash-api. dash-api's own needs (git-svc, repositories) belong to its lane (Bilge) and are only named here.

**State:** as on git2 `dev/main` on 12 Dec 2026, plus the open PRs named in each place: #100–#102, #107, #111.

The variable reference stays in [`env.example`](../../env.example) and the design notes in [`docs/design/`](../design/). This page gives the order, the values to use and the reasons. Each section ends with what is **open** for Deploy; section 12 collects them.

---

## 1. At a glance

| | git2 core |
|---|---|
| What it is | The control-plane API under `/api`: auth-svc (`/api/auth`, `/api/setup`), admin-api (`/api/admin`), dash-api (`/api/dash`) |
| Image | `ghcr.io/git2-project/git2`; migrations in `ghcr.io/git2-project/git2-migrate` (built in git2-deploy) |
| Port | **8080**, HTTP, instance network only. Never published: clients come through the gateway |
| State | none on disk. Durable data is in PostgreSQL (`auth_svc`, `dash_api` schemas); sessions and rate limits are in Redis |
| Needs | PostgreSQL; Redis (**single node**); the gateway in front; git-svc for Dash |
| Health | `/healthz` (readiness: Postgres and Redis), `/livez` (liveness), both after #111 |
| Web | Admin is static files that the gateway serves under `/admin/`, Dash under `/` |

**Who may reach what:**

| From | To | Port | Why |
|---|---|---|---|
| gateway | git2 core | 8080 | every `/api` request, after its own token check |
| git2 core | PostgreSQL, Redis | 5432, 6379 | accounts, sessions, rate limits |
| git2 core | git-svc | 9090 (gRPC), 9080 (`/healthz`) | Dash's repositories; the health page |
| git2 core | ci-svc | 9092 (`/healthz`) | the health page (#111) |
| git2 core | OIDC providers | 443 | discovery, token exchange, keys (only if OIDC is used) |
| git2 core | the LDAP server | 636, or 389 with StartTLS | directory sign-in (only if LDAP is used) |
| anyone else | git2 core | — | nothing |

---

## 2. Before installing

1. **Migrations.** The `migrate` service applies them before git2 core starts. git2 core does **not** check the schema at start: a missing table shows up as a 500 on the pages that use it. Run `migrate` first, every time.

   | File | What | State on 12 Dec |
   |---|---|---|
   | `001_auth_users.sql` | `auth_svc` schema, users | on `dev/main` |
   | `004_auth_roles_teams.sql` | instance roles, teams | on `dev/main` |
   | `005_auth_setup_token.sql` | the one-time setup token | on `dev/main` |
   | `008_auth_oidc.sql` | OIDC providers and identity links | on `dev/main` |
   | `009_auth_personal_access_tokens.sql` | PATs | on `dev/main` |
   | `010_auth_ssh_keys.sql` | SSH keys | on `dev/main` |
   | `011_auth_ldap.sql` | LDAP settings, links, group mappings | on `dev/main` |
   | `015_auth_audit_log.sql` | the audit log, **append-only** (section 7) | in review, git2#100 (waits for 012–014) |
   | `016_auth_instance_settings.sql` | the instance name | in review, git2#102 |

   dash-api's are 012 and 014 (Bilge).
2. **Secrets.** Generate them once per instance and keep them in `git2.yaml` and the backup (section 7):

   | Secret | How | Lost |
   |---|---|---|
   | `JWT_SECRET` | `openssl rand -hex 32` (at least 32 characters) | every session ends; nothing else |
   | `GIT2_SECRET_KEY` | `openssl rand -base64 32` (32 bytes) | OIDC client secrets and the LDAP bind password can't be read: an admin enters them again |

3. **The address users type** (`GIT2_EXTERNAL_URL`). Decide it before the first admin adds an OIDC provider: the redirect URIs that providers register are built from it.

---

## 3. git2 core settings

| Variable | Compose | Helm | Notes |
|---|---|---|---|
| `ENVIRONMENT` | `prod` | `prod` | **Must be `prod` on every install.** Anything else allows plain `ldap://` to any host and, before #107, keeps `POST /api/auth/register` (self-registration) open |
| `SERVER_PORT` | `8080` | `8080` | |
| `POSTGRES_DSN` | the shared `*postgres-dsn` | Secret | the Supabase pooler (6543) works too |
| `POSTGRES_MAX_CONNS` | unset (10) | value | per replica, 1–1000 |
| `REDIS_ADDR`, `REDIS_PASSWORD` | `redis:6379` | the Redis Service; Secret | **single node only**: Redis Cluster does not work (section 6) |
| `JWT_SECRET` | from `.env` | Secret | **the same value on the gateway**, which checks access tokens with it |
| `JWT_EXPIRY`, `REFRESH_TOKEN_EXPIRY` | unset (`15m`, `720h`) | unset | access and refresh token lifetimes |
| `GIT2_EXTERNAL_URL` | the URL users type | `externalURL` | `http(s)://host[:port]`, no path. **Required in prod.** Clone URLs, OIDC redirect URIs and the setup wizard's address come from it |
| `TRUSTED_PROXY_CIDRS` | `${GIT2_SUBNET}` | `podCIDR` | whose `X-Real-IP` is believed: the gateway's network. Wrong or empty: every client shares the gateway's rate-limit bucket |
| `GIT2_SECRET_KEY` | from `.env` | Secret | 32 bytes in base64. **Empty: OIDC and LDAP are off** (the log says so; Admin explains it to the admin) |
| `GIT2_SETUP_TOKEN` | unset | unset | optional, at least 32 characters. Unset: git2 makes one and logs it (section 4) |
| `GIT_SVC_GRPC_ADDR` | `git-svc:9090` | set | dash-api's; the default `localhost:9090` is wrong in a container |
| `GIT_SVC_HTTP_URL` | `http://git-svc:9080` | git-svc's HTTP Service | #111: git-svc's `/healthz` for the health page. The gateway reads the same variable |
| `CI_SVC_HEALTH_URL` | `http://ci-svc:9092/healthz` with `--profile ci` | ci-svc's metrics Service | #111. Unset: the health page lists ci-svc as "not configured" |

**git2 core exits at start** with one line naming the variable when:
- `POSTGRES_DSN` is empty, or the database or Redis can't be reached;
- `JWT_SECRET` is shorter than 32 characters;
- `GIT2_EXTERNAL_URL` is missing in prod or malformed;
- a URL, CIDR or duration is invalid;
- `GIT2_SECRET_KEY` is not 32 bytes of base64;
- `GIT2_SETUP_TOKEN` is shorter than 32 characters.

It never logs the DSN, passwords, `JWT_SECRET` or `GIT2_SECRET_KEY`.

**Open:**
- Compose's `git2` service doesn't pass `GIT2_SECRET_KEY`, so OIDC and LDAP are off on every Compose install.
- It doesn't pass `GIT_SVC_GRPC_ADDR` either, so Dash can't reach git-svc.
- `git2.yaml` has no `secret_key` under `secrets` yet. `git2ctl install` should generate it like `ci_secrets_key`.

---

## 4. The first admin (WBS-11.1, FR-64)

A fresh install has no admin. Accounts are made only by admins, by the setup wizard, by OIDC and by LDAP. There is no self-registration in releases (#107).

**Steps:**
1. At start, git2 core logs one line, at WARN, with the one-time token. The text below is from #98; before it, the message names `POST /api/setup/admin` instead of the wizard:
   ```json
   {"level":"WARN","msg":"no admin yet: open the setup wizard and paste this one-time setup token to create the first admin",
    "setup_wizard":"https://git.example.com/admin/setup","setup_token":"…","expires_at":"…"}
   ```
2. The operator opens **`<GIT2_EXTERNAL_URL>/admin/setup`** (the wizard, #98). Before #98: `POST /api/setup/admin` with `{setup_token, email, username, password}`.
3. They paste the token and choose the admin's email, username and password (at least 8 characters).

**The token:**
- works for **one hour** and **once**; only its hash is stored;
- `git2ctl install` should print where to find it: `docker compose logs git2 | grep setup_token`.

**If the token expired, or the log is gone:**
- while a token from an earlier start is still valid, the log says so and shows no token;
- restart git2 core after `expires_at` for a new one;
- or set `GIT2_SETUP_TOKEN`, then the log names that variable instead of printing it.

**After setup:**
- the endpoint answers 409 for good;
- `GET /api/setup/status` says `{"needs_setup": false}`;
- more admins are made on Admin → Users.

---

## 5. Sign-in besides passwords

Both are set up by an admin in **Admin → Authentication**, not in `git2.yaml`. Both need `GIT2_SECRET_KEY` (section 3). Without it, saving answers 503, and Admin shows "the operator has to set GIT2_SECRET_KEY".

### OIDC (FR-21, `docs/design/oidc-v0.md`)
- **Redirect URI** at the provider: `<GIT2_EXTERNAL_URL>/api/auth/oidc/<short name>/callback`. Admin shows it, ready to copy.
  - **Changing `GIT2_EXTERNAL_URL` changes every redirect URI:** register them again at each provider.
- **Issuers must be https.** Plain http is accepted only while `GIT2_EXTERNAL_URL` itself is http (a lab install).
- **Only providers that verify email addresses.** A first sign-in links an existing account only by a verified email, and never one that has a password.
- git2 core needs outbound 443 to each issuer.

### LDAP (FR-22–FR-24, `docs/design/ldap-v0.md`)
- **`ldaps://`, or `ldap://` with StartTLS.** In prod, plain `ldap://` is accepted only to localhost.
- **The bind account needs read access** to the user and group base DNs, nothing more. Its password is stored sealed with `GIT2_SECRET_KEY`.
- **Before saving,** git2 binds and runs a sample search, and shows the failing step.
- **Five wrong passwords for one username in 15 minutes** give 429 without a bind, so strangers can't lock a person out at the directory.
- **Nested groups are not followed.**
- **For trying it out:** [`helpers/dev/ldap/`](../../helpers/dev/ldap/) has an OpenLDAP seed (people, groups, the service account).

**Open:** the install guide's "sign-in options" page can link to these two subsections. No deploy change is needed beyond `GIT2_SECRET_KEY`.

---

## 6. Redis

- **Single node** (`redis.NewClient`). Several commands span keys, so **Redis Cluster does not work**; Sentinel or a managed single-primary Redis does.
- **It holds nothing a restore needs** (persistence off is fine):
  - refresh sessions (`sess:*`, `user-sess:*`);
  - revoked access tokens (`revoked:*`);
  - disabled-user markers (`disabled:*`);
  - rate limits (`rl:*`);
  - OIDC flow state (`oidc-state:*`, 10 minutes).
- **Losing it:**
  - everyone is signed out;
  - rate limits reset;
  - an access token revoked or disabled in the last `JWT_EXPIRY` (15 min) works until it expires. A disabled user can't refresh: Postgres keeps `tokens_valid_after`.
- **While Redis is down:**
  - signing in and refreshing answer 503, because sessions live in Redis;
  - requests with a valid access token keep working, because the revocation check fails open;
  - rate limits fail open too (a warning is logged);
  - `/healthz` says `redis: down`.

---

## 7. Backup and restore (FR-70)

| What | Where it must be | If it is missing |
|---|---|---|
| `auth_svc` schema | the database dump | no accounts at all |
| `GIT2_SECRET_KEY` | `git2.yaml` and the encrypted snapshot, **never** in the database | OIDC client secrets and the LDAP bind password can't be read. git2 starts, and an admin enters each secret again in Admin → Authentication. A sealed secret doesn't record its key: the log says `the client secret cannot be opened with GIT2_SECRET_KEY`, and saving LDAP without the password says `the stored bind_password cannot be read; send it again` |
| `JWT_SECRET` | `git2.yaml` | a new one only signs everyone out |
| Redis | nothing | — |

- **The audit log (`auth_svc.audit_log`, after #100) is append-only.** A trigger refuses UPDATE, DELETE and **TRUNCATE**:
  - **Restoring into a fresh database works** (`pg_restore` inserts rows; `--clean` drops the table, which is allowed).
  - **A restore that empties tables with TRUNCATE fails on it.**
  - **No retention job may delete rows.** Removing old rows needs a superuser to disable the trigger on purpose.
- **Rotating `GIT2_SECRET_KEY`:**
  1. Set the new key and restart git2 core.
  2. An admin enters every OIDC client secret and the LDAP bind password again.
  3. Take a new snapshot.

  There is no automatic re-encryption.
- **After a restore:**
  - sessions from before it are gone (Redis is empty), so people sign in again;
  - PATs and SSH keys work, since they live in Postgres.

---

## 8. Images, versions, upgrades

- **Upgrade order:**
  1. `migrate`. Migrations are forward-only; a downgrade needs a database from before the upgrade.
  2. git2 core and the gateway, in either order. They share `JWT_SECRET`.
- **git2 core is stateless:** run 2+ replicas behind the gateway freely. Every replica must have the same `JWT_SECRET` and `GIT2_SECRET_KEY`, the same Redis and the same database.
- **The setup token:** with several replicas and no `GIT2_SETUP_TOKEN`, only the first replica to start makes and logs one. The others log "still valid".

---

## 9. Health, logs, monitoring

- **`/healthz`** (#111): readiness. Use it for Compose `healthcheck` and Kubernetes `readinessProbe`.
  - Shape: `{"status":"ok"|"unhealthy","checks":{"postgres":"up"|"down","redis":"up"|"down"},"checked_at":…}`, 200 or 503.
  - Checked every 10 s in the background; a request never pings the database.
  - The gateway's `/readyz` reads it.
- **`/livez`** (#111): **liveness**. It answers 200 while the process serves.
  - **Don't use `/healthz` for liveness:** a restart doesn't bring a database back.
- **Admin → Health** (#111, FR-69): git2, git-svc and ci-svc with each dependency, refreshed every 15 s.
  - It needs Postgres for the admin check, so while the database is down only `/healthz` tells.
- **Logs:** JSON on stdout. Lines to look for at start:
  - `no admin yet: …` (section 4);
  - `OIDC single sign-on is off: set GIT2_SECRET_KEY …` and `LDAP sign-in is off: …`;
  - `git2 listening` (with `port` and `env`: check `env` is `prod`).

  While running:
  - `health: dependency down` / `health: dependency up again` (with the error);
  - `first admin created; setup token burned`.
- **Admin → Audit log** (#100/#101): every admin action, who, when, from which IP. It's for people; the server log is for operators.

---

## 10. Checking an install

1. `curl -s http://git2:8080/healthz` (from the instance network) gives `{"status":"ok",…}` with postgres and redis `up`. Through the gateway, `/readyz` is 200.
2. The start log shows `"env":"prod"` and a `setup_token` line.
3. `<GIT2_EXTERNAL_URL>/admin/` opens. The sign-in page sends to `/admin/setup` while no admin exists. Create the admin; the token then answers 409.
4. Sign in to Admin, create a user on Admin → Users, sign in as them on Dash, and disable them in Admin: their next request is refused (401).
5. `POST /api/auth/register` answers **404** (after #107; before it, check that `ENVIRONMENT=prod`).
6. Admin → Authentication with `GIT2_SECRET_KEY` set: adding an OIDC provider shows its redirect URI. Without the key it says the operator must set it.
7. Admin → Health lists git2 `ok`, and git-svc and ci-svc as they are.
8. Faults:
   - stop Redis: `/healthz` is 503 with `redis: down`, and a signed-in page keeps working;
   - start Redis: the log says `dependency up again`;
   - stop Postgres: `/healthz` is 503, `/livez` stays 200, and the pod isn't restarted.

---

## 11. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| git2 core exits at once | its last log line names the variable (section 3) |
| Everyone is signed out after a restart | Redis was emptied or `JWT_SECRET` changed. Expected; nothing is lost |
| **401** on every API call | the gateway and git2 core have different `JWT_SECRET`s, or the clock is off by more than the token lifetime |
| **403** in Admin | the account doesn't have the admin role (any more). Another admin can grant it on Admin → Users |
| **429** on sign-in | per-IP limits per minute (LDAP also: 5 failures per username per 15 min). Many clients at once: `TRUSTED_PROXY_CIDRS` is wrong, so everyone shares the gateway's IP |
| **503** on sign-in or refresh | Redis or Postgres is down (`/healthz` says which). Clients keep their tokens on 503, never on 401 |
| Admin: "Single sign-on is off" / "LDAP sign-in is off" | `GIT2_SECRET_KEY` is not set (section 3) |
| OIDC: "redirect_uri mismatch" at the provider | `GIT2_EXTERNAL_URL` differs from when the provider was registered |
| OIDC: the sign-in page says the provider is unavailable, and the log has `the client secret cannot be opened with GIT2_SECRET_KEY` | the database was restored without its `GIT2_SECRET_KEY`, or the key changed. Enter the client secret again (section 7) |
| LDAP: "LDAP check failed: …" when saving | the step and reason are in the message: TLS (certificate, wrong port), bind (DN or password) or search (base DN, filter) |
| LDAP: plain `ldap://` refused | in prod only localhost may skip TLS; use `ldaps://` or StartTLS |
| Admin → Audit log or Settings: "Something went wrong on the server" | migration 015 or 016 is missing: run `migrate` |
| No setup token in the log | an earlier start's token is still valid (section 4) |

---

## 12. Security checklist for the guide

- [ ] `ENVIRONMENT=prod` on every install (no self-registration, TLS to LDAP).
- [ ] git2 core's 8080 is never published; only the gateway reaches it.
- [ ] `TRUSTED_PROXY_CIDRS` is the gateway's network and nothing wider.
- [ ] `JWT_SECRET` and `GIT2_SECRET_KEY` live only in `git2.yaml`/`.env` (0600), Kubernetes Secrets and the encrypted snapshot; never in images, logs or the database.
- [ ] `GIT2_EXTERNAL_URL` is https outside a lab.
- [ ] The first admin is created right after install. The setup token is only in the log, for one hour.
- [ ] The audit log's database role can't disable triggers (the git2 role isn't a superuser).

---

## 13. Open items for Deploy (checklist)

| Item | Where |
|---|---|
| Compose `git2`: pass `GIT2_SECRET_KEY` (from `git2.yaml` `secrets.secret_key`, generated by `git2ctl install` like `ci_secrets_key`) | section 3 |
| Compose `git2`: `GIT_SVC_GRPC_ADDR: git-svc:9090` (Dash) | section 3 |
| Compose `git2`: `GIT_SVC_HTTP_URL`, and `CI_SVC_HEALTH_URL` with `--profile ci` | #111 |
| Compose `git2`: `healthcheck` on `/healthz` (the image needs `wget` or a `git2 health` subcommand; tell us which you prefer) | #111 |
| Helm `git2.yaml`: `livenessProbe` → `/livez`, `readinessProbe` stays `/healthz` | #111 (**before** it merges, or pods restart during a database outage) |
| Helm: `GIT2_SECRET_KEY` Secret; `GIT_SVC_HTTP_URL`, `CI_SVC_HEALTH_URL` | section 3 |
| `git2ctl install`: print how to find the setup token and the wizard's address | section 4 |
| `ENVIRONMENT` fixed to `prod` (`GIT2_ENVIRONMENT` only for development stacks) | section 3, #107 |
| Restore: no TRUNCATE of `auth_svc.audit_log`; key rotation steps in the guide | section 7 |

## Canonical references

- [`env.example`](../../env.example): every variable of git2 core and the gateway.
- [`README.md`](../../README.md): the auth API (`/api/auth`, `/api/setup`).
- [`contracts/admin-api/openapi.yaml`](../../contracts/admin-api/openapi.yaml): admin-api.
- [`docs/design/`](../design/): `identity-v0.md`, `oidc-v0.md`, `ldap-v0.md`, `pat-v0.md`, `ssh-keys-v0.md`; `health-v0.md` (#111), `audit-log-v0.md` (#100), `instance-settings-v0.md` (#102).
