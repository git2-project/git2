# LDAP sign-in v0

Owner: Beste. Scope: WBS-4.2, Requirements Specification FR-23, FR-24, UC-05 (steps 3–6, E2) and UC-06 (A2, E2, E3). The wire shapes are in [`contracts/auth-svc/openapi.yaml`](../../contracts/auth-svc/openapi.yaml) (sign-in) and [`contracts/admin-api/openapi.yaml`](../../contracts/admin-api/openapi.yaml) (settings and group mappings). It follows [OIDC v0](oidc-v0.md) wherever the two can work the same way.

## What the admin configures (FR-23)

One directory per instance. UC-05 speaks of "the LDAP directory", and a second one can come later without changing the sign-in API. The admin saves it with `PUT /api/admin/ldap`:

| Field | Default | |
|---|---|---|
| `url` | | `ldaps://host[:port]`, or `ldap://host[:port]` with `start_tls` (plain `ldap://` only on localhost, or outside prod) |
| `start_tls` | `false` | StartTLS on an `ldap://` URL |
| `bind_dn`, `bind_password` | | the service account that searches the directory |
| `user_base_dn` | | where users are searched |
| `user_filter` | `(objectClass=person)` | users must also match it to sign in |
| `username_attribute` | `uid` | what users type as their username |
| `email_attribute` | `mail` | |
| `id_attribute` | `entryUUID` | a value that never changes for an entry; fixed while accounts are linked |
| `group_base_dn` | empty | where groups are searched; empty means groups are not read |
| `group_filter` | groupOfNames or group | `groupOfUniqueNames` keeps its members in `uniqueMember`: add it here together with `group_member_attribute` = `uniqueMember` |
| `group_member_attribute` | `member` | the group attribute that holds member DNs |
| `enabled` | `true` | |

The defaults fit OpenLDAP. For Active Directory: `username_attribute` = `sAMAccountName`, `id_attribute` = `objectGUID`, `user_filter` = `(&(objectClass=user)(!(userAccountControl:1.2.840.113556.1.4.803:=2)))` to leave out disabled accounts.

- **TLS is required.** Every sign-in sends the user's password to the directory, so `ldap://` needs `start_tls` unless the host is localhost or a loopback address (a local directory, or a TLS proxy on the same machine). Outside prod (`ENVIRONMENT` is not `prod`), plain `ldap://` is allowed to any host, for a dev directory in another container ([`helpers/dev/ldap`](../../helpers/dev/ldap/README.md)). The rule is checked before saving and again on every connection, so settings saved in dev do not send passwords in clear once the instance runs in prod. Certificates are verified against the system roots.
- **Checked before saving (UC-05 step 4, E2).** git2 connects, binds as `bind_dn`, and runs a sample search in `user_base_dn` and, if set, `group_base_dn`. If any step fails, nothing is saved, and the 400 says which step failed and the directory's reason ("LDAP check failed: bind as cn=git2,…: Invalid Credentials"). Saving with `enabled: false` runs no check, so LDAP can be turned off while the directory is down.
- **The bind password is write-only, and stays with its connection.** It is stored encrypted with `GIT2_SECRET_KEY`, like OIDC client secrets, and never returned: the API says only whether one is set. A `PUT` without `bind_password` keeps the stored one only while `url`, `start_tls` and `bind_dn` are unchanged. Otherwise the answer is 400 `bind_password is required when url, start_tls or bind_dn change`, before anything is dialled. So no request can send the stored password to another server, not even in two steps through a disabled save.
- **`id_attribute` cannot change while accounts are linked** (409): every link is keyed by the old attribute's values, so with another one each linked user would be refused. To change it, delete the settings and save them again.
- **Disabling** (`enabled: false`) hides the form from the sign-in page and refuses LDAP sign-in. It revokes nothing: accounts made through LDAP keep their sessions, PATs and memberships until they expire or an admin disables the account.
- **Deleting** the settings also forgets which account belongs to which entry. The accounts, the mappings and the memberships stay, and so do sessions and PATs. Memberships the sync made then have no sync left to remove them, so their users keep those teams and their repositories. To cut someone off, disable the git2 account (FR-14).

## How a user signs in (UC-06 A2)

The sign-in page asks `GET /api/auth/ldap`; when `enabled` is true it shows a second form, "Sign in with your company account", that posts `{username, password}` to `POST /api/auth/ldap/login`. The answer is the same as a password sign-in: tokens in the `X-Access-Token` / `X-Refresh-Token` headers.

```
git2                                         directory
 │ bind as bind_dn ─────────────────────────────▶│
 │ search user_base_dn for                       │
 │   (&<user_filter>(<username_attribute>=<username, escaped>)) ▶│
 │◀── exactly one entry ─────────────────────────│
 │ bind as that entry with the password ────────▶│  ← the password check
 │ bind as bind_dn again                         │
 │ search group_base_dn for                      │
 │   (&<group_filter>(<group_member_attribute>=<entry DN, escaped>)) ▶│
 │◀── the user's groups ─────────────────────────│
 │ find, link or create the account; sync teams; issue tokens
```

- **An empty password is refused before git2 contacts the directory.** A bind with a DN and an empty password is an "unauthenticated bind" (RFC 4513 5.1.2), and many directories accept it. A client that took that as a sign-in would let anyone in with any username.
- **The username is escaped** in the filter (RFC 4515), so `*` or `)(` in it are plain characters.
- **An unknown username, a username that matches more than one entry, a wrong password, and any other refusal of the user's bind** (a locked or expired account, result codes such as 53 or 19) all answer the same 401 `invalid credentials`, so a caller without the password cannot tell which accounts exist. More than one match, and refusals other than a wrong password, are logged for the admin. Only a failure to get an answer is a 503.
- **Groups are read with the service account**, not as the user: directories often do not let users read groups.
- **Errors.** The directory cannot be reached, or refuses the service account: 503 `sign-in provider unavailable` (UC-06 E2). Password sign-in keeps working. The account is disabled in git2: 403 `account is disabled` (UC-06 E3). The entry has no usable email or no `id_attribute`: 403, with a message for the user to pass to an admin.
- **Limits.** 20 per minute per client IP, the budget of the password sign-in. And **5 failed sign-ins per username in 15 minutes**: after that git2 answers 429 without contacting the directory, so a few wrong passwords from anyone who can reach the sign-in page cannot get the person locked out at the directory, which often locks an account after a handful of failed binds. The username is counted trimmed and lowercased; only wrong credentials count, not a directory outage; a successful sign-in clears the count.

Git over HTTPS stays PAT-only ([PAT v0](pat-v0.md)). An LDAP user creates a PAT after signing in, like everyone else, so git2 never sends a Git client's password to the directory.

## Which account an entry belongs to

An LDAP identity is the entry's `id_attribute` value. It is stored as text, or as `hex:<bytes>` when it is binary, as AD's `objectGUID` is. The DN is not used: it changes when an entry is renamed or moved. In order:

1. **A linked entry** → its account.
2. **An account with the entry's email** → the entry is linked to it. Unlike OIDC, git2 does not ask whether the address is verified: the admin chose this directory and trusts it. Three cases are refused with 409:
   - **an account with a password.** Whoever set that password would keep signing in with it, and the sync would give the account the entry's teams and their repositories. In development, where `/register` exists, that could be someone who registered the address before its owner's first LDAP sign-in. A real pre-registered user keeps signing in with the password, without LDAP team sync in v0. The message says "the email of your directory entry belongs to a git2 account with a password; sign in with that password";
   - **an admin account.** Some directories let users edit their own `mail`. Whoever set it to an admin's address would get the admin role, so admin accounts are never linked automatically. The admin keeps signing in with their password. Linking one by hand is not in v0. An entry linked before its account became admin keeps working;
   - **an account already linked to another entry**, for an admin to sort out.
3. **Otherwise** → a new account is created, with the `user` role and no password. The username is the entry's `username_attribute`, cleaned to the username rules, or the part of the email before `@`, with `-2`, `-3` … added if taken (the OIDC rules).

A disabled account is refused in every case. One entry has one account, and one account has at most one entry.

## Teams follow the directory (FR-24)

An admin maps a group DN to a team with a role (`POST /api/admin/ldap/group-mappings`). At **every** LDAP sign-in, in one statement:

- the user is added to each team one of their groups maps to, with the role of the mapping. When several of their groups map to one team, `maintainer` wins;
- the role of a membership the sync made follows the mappings;
- a membership the sync made whose team none of their groups maps to any more is removed.

**Memberships an admin made are never touched.** `team_members.from_ldap` marks the ones the sync made. When an admin adds or changes a membership (`PUT /admin/teams/{id}/members/{user}`), it becomes the admin's, and the sync leaves it alone from then on. An admin who removes a synced membership sees it come back at the user's next sign-in while the group still maps to the team. The mapping is what to change.

Group DNs are compared normalized: lowercase, no spaces between RDNs. So `CN=Devs, OU=Groups,DC=example,DC=org` in a mapping matches `cn=devs,ou=groups,dc=example,dc=org` from the directory. Lowercasing covers ASCII letters the way directories compare them, but not every non-ASCII case pair a directory may fold (`cn=Çağrı` and `cn=çağrı` can stay different). Such a mapping then never matches, which fails closed; write the DN as the directory returns it.

**Nested groups are not followed** in v0: only groups that list the user's DN directly count. An Active Directory group that contains another group does not make that group's members members.

**Known limit of v0.** Changes reach git2 at the user's next sign-in, as FR-24 says, not before. A user removed from a group keeps the team until then, and also through sessions and PATs that already exist. Since teams grant repository access (repo-access v0), **they keep that team's repositories too**. Refresh sessions and PATs never go through the directory, so for someone who only uses a token, the next sign-in may never come. Deleting a mapping likewise takes effect at each member's next sign-in. **To cut someone off at once, an admin disables the git2 account** (FR-14), which ends every session and PAT. A periodic sync is tracked in #91 for M4.

**A partial group list removes nothing.** At most 1000 groups are read for one user. When the directory has more, the list is partial, so the sync only adds memberships for this sign-in. It does not remove any or lower a role, because a group it did not read may still be the user's. The server log says so.

## Storage

Migration `011_auth_ldap.sql`:

- `auth_svc.ldap_settings`: at most one row (the primary key `id` is always `TRUE`). The fields above, the sealed bind password, and timestamps.
- `auth_svc.ldap_identities`: `subject` (primary key), `user_id` (unique), the DN at the last sign-in, and when the link was made and last used. Deleted with the settings; a user with a link cannot be deleted (users are only disabled anyway).
- `auth_svc.ldap_group_mappings`: id, normalized group DN, team, team role. Unique per (group, team); deleted with the team.
- `auth_svc.team_members.from_ldap`: whether the sync made the membership.

## Tests

`internal/ldaptest` is a small LDAP server for tests. It speaks LDAPv3 over a real socket, so the tests run the real go-ldap client: bind, search, filters (substrings included), size limits and errors, over plain TCP, ldaps:// and StartTLS. Like a real directory, it accepts an empty-password bind as anonymous, lets only the service account search, and can refuse a bind with any result code. The tests in `auth-svc/ldap_test.go` and `admin-api/ldap_test.go` cover sign-in, linking, team sync, every error, filter injection (the username, and the entry DN in the group filter), certificate checks, the limits, and the settings check, including where the stored bind password may go. `auth-svc/ldap_store_integration_test.go` runs the SQL against Postgres in CI. An end-to-end test against OpenLDAP (R-02) can join CI with the dev Compose directory, seeded from [`helpers/dev/ldap/seed.ldif`](../../helpers/dev/ldap/README.md). `auth-svc/ldap_seed_test.go` loads that seed into `ldaptest` and checks the README's table, so the seed and the code stay in step.

## Open for the web side

- **Admin, Authentication page (UC-05), admin-web (Beste).**
  - An LDAP section: the settings form, which shows the 400 reason from the check as it is, and "remove LDAP".
  - Next to it, the group mappings: group DN, team, role.
- **Sign-in pages (Dash and Admin).** `SignInPage` lives in the shared UI kit (`web/packages/ui`, Bilge's), so the change is agreed with Bilge first. When `GET /api/auth/ldap` says `enabled`, show a username/password form that posts to `/api/auth/ldap/login` and then works like the password form. Show the 401, 403, 409 and 503 messages as they are; they are written for users.
