# Personal access tokens v0

Owner: Beste. Scope: WBS-3.2, Requirements Specification FR-03, FR-14, FR-17, FR-18, FR-27, NFR-03. The wire shapes are in [`contracts/auth-svc/openapi.yaml`](../../contracts/auth-svc/openapi.yaml). SSH keys (FR-19), the other half of WBS-3.2, come in their own PR. Reviewers: Ceyda (gateway), Bilge (dash-api, the Dash token page).

## What a token is

- A random secret: `git2_pat_` followed by 40 base62 characters (about 238 bits). The fixed prefix lets secret scanners (GitHub's, gitleaks) find a leaked token, and lets git2 tell a PAT from a JWT without a lookup.
- **Shown once.** `POST /api/auth/tokens` returns it in the `X-Personal-Access-Token` response header, like every other token (NFR-03: no token in a response body). Only its SHA-256 is stored. A token has enough entropy that a slow hash such as bcrypt adds nothing, and a fast hash allows the lookup by hash on every request.
- **Name** (1 to 100 characters, unique per user), **scopes**, optional **expiry**, and the first characters (`git2_pat_AbCd`) so the user can recognise it in the list. The list also shows when the token was created and last used.

## Scopes

| Scope | Allows |
|---|---|
| `read` | `GET` and `HEAD` on the API; Git clone and fetch |
| `write` | also every other method on the API; Git push. `write` includes `read` |

The method rule is applied in one place, the token check: a `read` token gets `GET` and `HEAD` only, and anything else, `OPTIONS` included, answers 403. So a read-only token never writes, whatever the route (FR-17). The scopes stay a list in the API and the database, so finer scopes can be added later without a new shape.

A token adds nothing to its owner's permissions. It can only do what the user could do, minus what its scopes leave out. **Scopes also cap the repository level** (repo-access v0, "Decided" 3): `dashapi.CapByScopes` lowers a `write` token to `write` and a `read` token to `read`. So `maintain` actions need a session, whatever the user's own level: deleting a repository now, visibility, grants and CI secrets later. dash-api applies it to every repository route, and the gateway's Git route will call the same function (#71).

**New `GET` routes that return secrets must need a session.** The method rule lets a `read` token `GET` everything its owner can read. A route that returns something more sensitive than repository content (for example CI secret values, if one ever does) must refuse PATs, or require `maintain`, which no token reaches.

## Where a token works

| Route | Session (JWT) | PAT |
|---|---|---|
| dash-api (`/api/repos/…` and the rest of Dash) | yes | yes, by scope |
| `GET /api/auth/me` | yes | yes (the CLI checks its token with it, FR-83) |
| Git over HTTPS | no | yes: username + token as the password (FR-27) |
| admin-api (`/api/admin/*`) | yes | **no**: 403 |
| `/api/auth/tokens` (create, list, revoke) | yes | **no**: 403 |

A leaked token cannot make more tokens or use the admin plane. A refused PAT answers **403, not 401**: the token is valid, it is only used on the wrong route, and a client (the CLI, git2-mcp) must not drop it.

**Git** accepts only a PAT now. The account password worked until PATs arrived (Requirements Specification, "Git sign-in before PATs"). A password or a wrong token answers 401 with the challenge, and the message says to use a token. The username must be the token owner's (ignoring case), so `git` stores one credential per account. Clone and fetch need `read`. Push (`git-receive-pack`, also its `info/refs` advertisement) needs `write`, otherwise 403.

## When a token stops working

Each request looks the token up in PostgreSQL. It is refused (401) when it was revoked (deleted), has expired, its user is disabled (FR-14), or it was made before the user was last disabled (`users.tokens_valid_after`). The last rule means that re-enabling an account does not bring back its old tokens, the same as sessions.

Revoking deletes the row, so the next request fails (FR-18). There is no cache, so a Redis fault changes nothing for PATs. A database fault answers 503, never 401.

`last_used_at` is written at most once a minute per token, so a busy CI job does not write on every request. The check skips the write when the lookup that just ran shows a use within the minute, so a token in steady use costs one query per request, not two.

**Made-up tokens.** A token cannot be guessed, but each well-formed one costs a database query. After 30 unknown, expired or revoked tokens from one client IP in a minute, the token check answers 429 until the minute ends. Sessions are not affected, and the limit fails open on a Redis fault, like the other rate limits.

## API

| Method | Path | |
|---|---|---|
| `GET` | `/api/auth/tokens` | the caller's tokens, newest first |
| `POST` | `/api/auth/tokens` | `{name, scopes, expires_at?}` → `201` token; the value in `X-Personal-Access-Token` |
| `DELETE` | `/api/auth/tokens/{token_id}` | `204`; another user's token is a `404` |

`expires_at` is optional and must be in the future. `scopes` must not be empty; `["write"]` is stored as `["read", "write"]`. A user holds at most 100 tokens (409 for one more), so a script that creates tokens in a loop cannot fill the table.

There is no maximum lifetime in v0. A token without `expires_at` works until it is revoked, its user is disabled, or the account is re-enabled after a disable. An instance-wide maximum would belong in the instance settings (WBS-11.1), if admins ask for one.

## Storage

Migration `009_auth_personal_access_tokens.sql`: `auth_svc.personal_access_tokens` (`id`, `user_id`, `name`, `token_hash` unique, `token_prefix`, `scopes`, `expires_at`, `created_at`, `last_used_at`). Deleting a user deletes their tokens. Users are disabled, never deleted, so in practice tokens go only by revoking.

## What changes for each lane

| Lane | Change |
|---|---|
| Gateway (Ceyda) | `/api/*` accepts PATs too (FR-03), through auth-svc's `RequireAuth` with `AcceptPATs`. The Git route signs in with a PAT and checks `write` for push. `cmd/gateway` shares one pool between the two |
| Dash (Bilge) | dash-api's `RequireAuth` gets `AcceptPATs`. A "Personal access tokens" page in Dash settings, in a later PR |
| CLI, git2-mcp (Osman) | sign in with a PAT (FR-83, FR-87); a 403 on a route means "not with a token", not "token invalid" |
