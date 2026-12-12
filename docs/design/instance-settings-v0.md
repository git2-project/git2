# Instance settings v0

Owner: Beste. Scope: WBS-11.1, Requirements Specification FR-65, UC-31 (A1), US-ADM-16. The wire shapes are in [`contracts/admin-api/openapi.yaml`](../../contracts/admin-api/openapi.yaml) (`/admin/settings`) and [`contracts/auth-svc/openapi.yaml`](../../contracts/auth-svc/openapi.yaml) (`GET /auth/instance`).

## Two kinds of settings

| Kind | Where | Changed by | Examples |
|---|---|---|---|
| **Admin settings** | `auth_svc.instance_settings`, edited in Admin → Settings | an admin, at run time, audited | instance name |
| **Operator settings** | `git2.yaml` and the environment | the operator, with a restart | `GIT2_EXTERNAL_URL`, the backup destination and `age` key (FR-65 says these are read-only in Admin), `GIT2_SECRET_KEY` |

Admin shows operator settings read-only where an admin needs to see them, with a note that changing them takes `git2.yaml` and a restart. `GIT2_EXTERNAL_URL` is one: the gateway, clone URLs, OIDC redirect URIs and the setup wizard's address use it, so it cannot change at run time.

## Storage

Migration `016_auth_instance_settings.sql`: `auth_svc.instance_settings`, **one row per section**. Each row holds:
- `section`, the key;
- `value`, a JSON object;
- `updated_at` and `updated_by`.

A section without a row has its defaults, so a fresh install needs no seed. The table accepts only known sections (a `CHECK`), and Go validates each section's fields.

Why a row per section and not a column per setting: more admin-owned sections may come (a logo, if the team adds one). A new section is one `CHECK` change and a Go type, not a new table each time.

Why `auth_svc`: admin-api has no schema of its own, and it manages state through auth-svc's store methods (users, teams, OIDC providers), so settings follow the same rule. auth-svc also serves the public read for the sign-in pages.

## Sections

### `instance` (this PR)

| Field | Default | Rules |
|---|---|---|
| `name` | `git2` | 1–100 characters after trimming, no control characters |

The name is how the instance calls itself, for example "Acme Git". `GET /api/auth/instance` returns it without a session, for the sign-in pages. On a database fault it still answers `git2`, because the sign-in page must keep working. It sits under `/api/auth/` so the gateway lets it through without a token, like the sign-in routes.

### Settings that live with their service

Not every setting an admin edits belongs here. A service that acts on a setting keeps it in its own schema, and Admin edits it through admin-api, which records the audit entry:
- **Backups** (FR-73, FR-100, UC-25): schedule and retention are `backup_svc.backup_settings` (#99, Ceyda's), set through backup-svc's `UpdateBackupSettings`. Admin's Backups page reads and writes them through admin-api, next to the read-only destination and key. backup-svc never reads auth-svc.
- **Runners** (FR-66, FR-67): runner settings stay with ci-svc in the same way.

This table is for admin-owned settings that no other service acts on: the instance name now, perhaps a logo later. One row per section keeps room for those.

**Not a setting: self-registration.** `identity-v0.md` planned a "sign-up" switch here, and US-ADM-16 mentions one. FR-20 has since ruled out self-registration in releases, so there is no switch. `POST /api/auth/register` is to be removed from release builds instead.

## Changing a setting

- `PATCH /api/admin/settings/instance` (`admin:write`) validates the change, saves it, and records `settings.instance_update` in the audit log with `{from, to}` (UC-31 A1, FR-68).
- Sending the current value changes nothing and records nothing.
- `GET /api/admin/settings` (`admin:read`) returns the sections, when each changed and by whom, and `external_url` read-only.
- A change takes effect at once: every reader reads the table, and nothing caches it.
- A `PATCH` reads the section, changes the fields it names, and writes the whole object. With one field that is exact. Once a section has two fields, two admins saving different fields at the same moment could lose one change; a version check (or a JSON merge in SQL) closes that then.

## Admin page

Admin → **Settings**:
- the instance name, with who changed it last and when;
- the external URL, read-only, with how to change it;
- short pointers to where the other settings live: Authentication (OIDC, LDAP), Runners, Backups. Each becomes a link when its page exists.

## Later

- **The setup wizard's second step** (UC-31 step 3): after the first admin exists, the wizard asks for the instance name with this API.
- **Showing the name:** the sign-in pages and the top bar will show it from `GET /api/auth/instance`, with `git2` while the request is in flight or fails. Bilge does this in the kit after #89. Until then the Settings page does not promise it.
- **A logo**, if the team adds one (a "Could" FR), is a field of the `instance` section and the same public read.
