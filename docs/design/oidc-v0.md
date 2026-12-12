# OIDC single sign-on v0

Owner: Beste. Scope: WBS-4.1, Requirements Specification FR-20, FR-21, FR-22, UC-05 and UC-06. The wire shapes are in [`contracts/auth-svc/openapi.yaml`](../../contracts/auth-svc/openapi.yaml) (sign-in) and [`contracts/admin-api/openapi.yaml`](../../contracts/admin-api/openapi.yaml) (provider settings). LDAP (WBS-4.2) comes next week and reuses the account linking below.

## What the admin configures (FR-21)

An admin adds a provider in the Admin plane: a short **slug** (used in URLs), a **display name** for the sign-in button, the **issuer URL**, the **client ID** and the **client secret**.

- **The issuer must be https.** The client secret and the codes travel to it, and OIDC Discovery §3 and Core §2 require https. The only exception is a dev instance whose own `GIT2_EXTERNAL_URL` is http (a local Keycloak); then an http issuer is accepted too.
- Before saving, git2 fetches `<issuer>/.well-known/openid-configuration` and checks that it answers, that its `issuer` is exactly the one entered, and that it lists an authorization and a token endpoint, under the same https rule. Otherwise nothing is saved (400).
- The 400 says which check failed in a fixed sentence ("the issuer did not answer", "the issuer in the discovery document does not match", …). It never repeats what the fetched host answered or the network error; those go to the server log for the admin.
- The provider's answer shows the **redirect URI** to register at the provider: `GIT2_EXTERNAL_URL/api/auth/oidc/<slug>/callback`.
- The client secret is **write-only**: it is never returned, only whether one is set.
- **The issuer and the client ID cannot change while accounts are linked to the provider** (409). Identities are keyed by (provider, `sub`), and `sub` is unique only per issuer, and per client at providers with pairwise subjects. A changed issuer could let a different person's `sub` match an old link and sign in to that account. To move to another issuer or client, the admin adds a new provider. A provider without identities can still be corrected freely.
- A provider can be **disabled** (UC-05 A2): it disappears from the sign-in page and its sign-ins are refused; accounts created through it stay.
- Deleting a provider deletes its identity links, never the accounts.
- **Every provider an admin adds must really verify email addresses.** git2 trusts its `email_verified` claim to create and link accounts (below). Some providers let users set any address, or make verification optional (GitLab, for example, per instance). Do not add one that does not verify.

The client secret is stored encrypted with AES-256-GCM. The key comes from `GIT2_SECRET_KEY` (32 bytes, base64), never from the database, so a database dump or backup alone does not reveal it. Without the key git2 refuses to save a provider (503) and OIDC sign-in is off. A sealed secret does not record which key sealed it, so to rotate the key: set the new `GIT2_SECRET_KEY`, restart, then enter every provider's client secret again.

## How a user signs in (FR-22)

```
browser            git2 (auth-svc)                     provider
   │ GET /api/auth/oidc/<slug>/start?return_to=/x │
   │──────────────────────────▶│ binding cookie (new, or the one the browser has)
   │                           │ state, nonce, PKCE verifier, return_to,
   │                           │ hash of the cookie → Redis (10 min)
   │◀── 302 to provider, Set-Cookie: git2_oidc=… ─│
   │────────────────────────────────────────────────────▶│ user signs in
   │◀──────────────── 302 /api/auth/oidc/<slug>/callback?code&state
   │── (cookie) ──────────────▶│ state from Redis (used once), cookie must match
   │                           │ code + verifier ─────────▶│
   │                           │◀──────────── ID token ────│
   │                           │ check signature, issuer, audience, expiry, nonce
   │                           │ find, link or create the account
   │                           │ handoff code, with return_to and the cookie hash → Redis (60 s)
   │◀── 303 /sign-in/callback?code=<handoff> (or /admin/sign-in/callback)
   │ POST /api/auth/oidc/exchange {code}  (cookie)
   │──────────────────────────▶│ handoff code used once, cookie must match
   │◀── 200 {user, return_to}, tokens in X-Access-Token / X-Refresh-Token
```

**The redirect URI** is always `GIT2_EXTERNAL_URL/api/auth/oidc/<slug>/callback`, on the authorize request and on the token exchange alike. It is never built from `Host`, `X-Forwarded-*` or any other request header. That keeps it identical to the registered one behind the TLS-terminating gateway, and lets no request choose it.

**Why the handoff code.** Tokens travel only in response headers. A browser redirect cannot give headers to the web app, and putting tokens in a URL would leak them into history and logs. So the callback redirects with a one-time code that lives 60 seconds, and the web app trades it for tokens with a normal API call, exactly like a password sign-in.

**Bound to the browser (login CSRF).** State and the handoff code live in Redis, so on their own nothing would check that the browser coming back is the one that started. Someone could start a sign-in with their own provider account, stop before the callback, and send the callback link (or the `/sign-in/callback?code=…` link) to a victim. The victim would then work inside the sender's account. RFC 6749 §10.12 and RFC 9700 §4.7.1 require state to be bound to the user agent; PKCE does not do it here, because the verifier stays on the server. So:

- `/start` sets the cookie `git2_oidc`: 32 random bytes, `HttpOnly; SameSite=Lax; Path=/api/auth/oidc; Max-Age=600`, and `Secure` when `GIT2_EXTERNAL_URL` is https (decided from that setting, never from `X-Forwarded-Proto`). If the browser already has a well-formed `git2_oidc` cookie, from a sign-in still running in another tab, `/start` reuses its value. It always sends `Set-Cookie`, so the 10 minutes start again with every sign-in.
- Redis keeps only the cookie's SHA-256, with the state and then with the handoff code.
- The callback refuses a state whose cookie hash does not match, with `sso_error=expired`. `/exchange` refuses a handoff code whose cookie hash does not match (401).
- `/exchange` does not clear the cookie, so a sign-in in a second tab still finishes. The cookie is worthless on its own once its states and handoff codes are used, and it expires after 10 minutes.
- `SameSite=Lax` still sends the cookie on the provider's top-level redirect back to the callback; the exchange is a same-origin request.

**Talking to the provider.**
- **Discovery is cached for 5 minutes** per issuer, together with the signing keys go-oidc keeps with it, so a sign-in does not fetch it twice. A failed fetch is not cached. One consequence: a provider that goes down inside those minutes still gets the browser at `/start`, and the user sees the browser's connection error rather than `provider_unavailable`.
- Every discovery document git2 fetches, when saving and at sign-in, must give https URLs for the authorization, token and JWKS (`jwks_uri`) endpoints, under the same dev exception as the issuer. A document that changes after the provider was saved cannot move the code, the client secret or the signing keys to http.
- The calls to the provider in one request (discovery, token, JWKS) share one deadline of 20 seconds, inside the gateway's 30 s limit. Past it, the user gets `provider_unavailable`, not a gateway error.

**`return_to`** is kept with the state, and only a path on this instance is accepted (it starts with one `/`), so a sign-in link cannot send users to another site. It picks the plane: a path under `/admin/` comes back through `/admin/sign-in/callback`, anything else through Dash's `/sign-in/callback`. Without it the user lands on `/`. It never travels in the callback URL: the callback stores it with the handoff code, and `/exchange` returns it in its body. The web app therefore never navigates to a place it read from its own URL.

**Errors** come back to the sign-in page as `?sso_error=<reason>`, never as a provider's raw message:

- `cancelled`: the user cancelled at the provider.
- `provider_unavailable`: UC-06 E2.
- `account_disabled`: UC-06 E3.
- `email_in_use`: see below.
- `email_unverified`: see below.
- `expired`: the state is unknown, used or older than 10 minutes, or the sign-in was started in another browser.
- `failed`: anything else, logged on the server.

Password sign-in keeps working when a provider is down.

## Which account the identity belongs to

An identity is the pair (provider, `sub` claim). In order:

1. **Known identity** → its account.
2. **Verified email that matches an account with the `user` role and no password** (`email_verified` is true and the address, trimmed and lowercased as the users table stores it, equals the account's email) → that identity is linked to the account, and the user is signed in (FR-22).
3. **Verified email, no account with it** → a new account is created with the `user` role and no password (it signs in only through the provider). FR-20 allows this as one of the ways an account comes to exist.
4. **Otherwise refused, nothing is created or linked:**
   - **An admin account has that email** → `email_in_use`. In v0 an admin account is never linked automatically, so one provider that marks an address verified without checking cannot open an admin account. The admin keeps signing in with a password. An identity linked before the account became admin (rule 1) keeps working.
   - **An account with a password has that email** → `email_in_use` (#96). Whoever set that password would keep signing in with it, inside the account the provider's user then works in. In development, where `POST /api/auth/register` exists, that could be someone who registered the address before its owner's first sign-in; in a release, an admin who typed the wrong address. A real owner of such an account keeps signing in with the password; linking it by hand is not in v0. LDAP follows the same rule (#65).
   - **An account has that email, but the provider does not say it is verified** → `email_in_use`. Linking on an unverified address would let anyone who can set that address at the provider take the account over.
   - **The account is already linked to another identity at the same provider** (another `sub`) → `email_in_use`. One identity per user and provider.
   - **No account has that email, and it is not verified** → `email_unverified`. Creating it would let someone who sets another person's address at a lax provider own an account with that address. When the real owner later signs in through a provider that verifies it, rule 2 would link them into that account, which the first person can still enter.

A disabled account is refused in every case (UC-06 E3), even after the provider accepted the user.

**Why accounts with a password are not linked.** git2 does not verify the email of password accounts. An earlier draft linked them anyway, because FR-20 removes self-registration from releases. `POST /api/auth/register` now exists only in development, but the rule should not depend on that (#96, from the #65 review). So only accounts without a password are linked: those a provider or LDAP created.

**Username of a new account:** the `preferred_username` claim if it is a valid, free, not reserved username (the names #29 reserves for web paths included); otherwise the part of the email before `@`, cleaned to the username rules; if that is taken, `-2`, `-3` and so on are added. The user cannot change it in v0 (usernames are part of repository URLs).

## Storage

Migration `008_auth_oidc.sql` (after ci-svc's `007`):

- `auth_svc.oidc_providers`: id, slug (unique, same rule as team names), display name, issuer, client ID, encrypted client secret, enabled, timestamps.
- `auth_svc.user_identities`: provider, subject, user, the email the provider gave, created and last sign-in time. Primary key (provider, subject); one identity per user and provider. Deleting a provider deletes its rows; a user with identities cannot be deleted (users are only disabled anyway).

Redis keeps only the short-lived `oidc-state:<state>` (10 minutes: nonce, PKCE verifier, `return_to`, the cookie hash) and `oidc-handoff:<code>` (60 seconds: the user, `return_to`, the cookie hash). Each is read and deleted in one step, so it works once. Losing Redis only cancels sign-ins in progress (NFR-21).

## Tests

The handler tests run a fake OIDC provider inside the test (`httptest`): discovery document, signing keys, authorization and token endpoints, signed ID tokens. They need no network and cover:

- the whole flow and every error;
- the linking rules, including the admin and unverified-email refusals;
- a callback or exchange without the binding cookie, or with another browser's cookie;
- an http issuer, or an http endpoint in a discovery document read at sign-in, refused on an https instance;
- a provider that answers too slowly, ending in `provider_unavailable`;
- a second tab finishing after the first;
- changing the issuer or client ID of a provider with identities (409).

An end-to-end test against Keycloak can join CI later (FR-21/FR-22 acceptance).

## Open for the web side

- Admin, Authentication page, admin-web (Beste): the provider list, add, edit (the client secret is write-only: left out of an update, the stored one is kept), enable or disable, delete.
- Sign-in pages, in the shared UI kit (Bilge):
  - One button per entry of `GET /api/auth/oidc/providers`, linking to `/api/auth/oidc/<slug>/start?return_to=…`.
  - New routes `/sign-in/callback` and `/admin/sign-in/callback`: remove `code` from the address bar (`history.replaceState`), post it to `/api/auth/oidc/exchange`, then go to the `return_to` from the answer. On `sso_error`, show the message on the sign-in page.
