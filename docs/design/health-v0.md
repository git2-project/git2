# Health v0 (FR-07, FR-69, WBS-11.2)

What git2 reports about itself and the services next to it, and how Admin shows it.

## `/healthz` on git2 core

- Unauthenticated, outside `/api`. It has the same shape as ci-svc's (git2#93):

  ```json
  {"status": "unhealthy", "checks": {"postgres": "up", "redis": "down"}, "checked_at": "2026-12-12T10:00:00Z"}
  ```

  The status code is 200 when every check is `up`, and 503 otherwise.
- **Checks run in the background,** every 10 s, each bounded by 3 s (`internal/health.Checker`). A request only reads the last result. So `/healthz` cannot be used to make git2 ping its database, and it answers at once while a dependency hangs.
- **The answer says only up or down.** No error text and no host names. The log records each change (`health: dependency down`, `health: dependency up again`) with the error.
- **Liveness is `/livez`, not `/healthz`.** `/livez` answers 200 while the process serves; use it for liveness probes. A restart does not bring a database back, so a liveness probe on `/healthz` would restart git2 for nothing while Postgres is down. `/healthz` is for readiness.
- **The gateway's `/readyz` reads this endpoint.** While Postgres or Redis is down, git2 is therefore not ready there either. The gateway's own `/healthz` stays a plain liveness check.

## Admin → Health

- `GET /api/admin/health` (admin read) lists git2 first, then the other services:
  - **git-svc:** `GIT_SVC_HTTP_URL` + `/healthz`, the variable the gateway reads.
  - **ci-svc:** `CI_SVC_HEALTH_URL`, its metrics port, for example `http://ci-svc:9092/healthz`.
- **Each service is read on every request,** with a 3 s timeout. Its status is one of:
  - `ok`: 200.
  - `unhealthy`: 503, or a check that is down.
  - `down`: anything else, a refused connection, or a timeout.
  - `not_configured`: no URL.
- **Only well-formed checks are kept,** because these are other processes' words: names matching `[a-z0-9_-]{1,40}` with the value `up` or `down`, at most 20 of them.
- **The page reads again every 15 s** while the tab is visible. It keeps the last result when a read fails, and flags a result older than a minute.
- **This route needs Postgres to check the caller's role.** While git2's database is down it answers 503, and the page says that only `/healthz` can tell.

## Not yet

- The gateway is not on the dashboard: git2 core has no address for it.
- backup-svc (#99) and other services join with their own `/healthz` in the same shape, as one more `Remote`.
- No history and no alerts. Those belong to metrics (Platform).
