# Dev LDAP directory

`seed.ldif` fills an OpenLDAP directory for trying git2's LDAP sign-in by hand, and for an end-to-end test in CI (R-02). Design: [`docs/design/ldap-v0.md`](../../../docs/design/ldap-v0.md). **Dev only: every password in it is public.**

## The directory

Platform wires the container into the dev Compose file in git2-deploy. What git2 needs from it:

- **Base** `dc=example,dc=org`. If the image creates the base entry itself, drop the first entry of `seed.ldif`.
- **`entryUUID`** on every entry, which OpenLDAP adds by itself. git2 links accounts by it (`id_attribute`).
- **The service account `cn=git2,ou=services,dc=example,dc=org` (password `service-secret`) can search `ou=people` and `ou=groups`** and read `uid`, `mail`, `entryUUID` and `member`. Images differ in their default ACL, so check with the first command below.
- **Users can bind** as their own entry.

Check it from the host (the port depends on the Compose file):

```bash
# The service account can see people and groups:
ldapsearch -x -H ldap://localhost:389 -D cn=git2,ou=services,dc=example,dc=org -w service-secret \
  -b dc=example,dc=org '(|(objectClass=inetOrgPerson)(objectClass=groupOfNames))' uid mail entryUUID member

# A user can bind:
ldapwhoami -x -H ldap://localhost:389 -D uid=ada,ou=people,dc=example,dc=org -w ada-pass
```

## TLS

Every sign-in sends the user's password to the directory, so git2 accepts plain `ldap://` only:
- on localhost (git2 core run with `make run`, the directory's port published on the host);
- or when git2 core runs outside prod (`ENVIRONMENT` is not `prod`), for a directory in another container (`ldap://ldap:389`).

In prod, use `ldaps://` or `start_tls`.

## git2 settings

`GIT2_SECRET_KEY` must be set (it seals the bind password). Sign in as an admin, then:

```bash
curl -X PUT /api/admin/ldap -H "Authorization: Bearer $TOKEN" -d '{
  "url": "ldap://ldap:389",
  "bind_dn": "cn=git2,ou=services,dc=example,dc=org",
  "bind_password": "service-secret",
  "user_base_dn": "ou=people,dc=example,dc=org",
  "group_base_dn": "ou=groups,dc=example,dc=org"
}'
```

The other fields keep their defaults: `(objectClass=person)`, `uid`, `mail`, `entryUUID`, and groups of `groupOfNames` or `group` with `member`.

Map the groups to two teams made in Admin (`$DEVS` and `$LEADS` are their ids):

```bash
curl -X POST /api/admin/ldap/group-mappings -H "Authorization: Bearer $TOKEN" \
  -d '{"group_dn": "cn=devs,ou=groups,dc=example,dc=org", "team_id": "'$DEVS'", "role": "member"}'
curl -X POST /api/admin/ldap/group-mappings -H "Authorization: Bearer $TOKEN" \
  -d '{"group_dn": "cn=leads,ou=groups,dc=example,dc=org", "team_id": "'$LEADS'", "role": "maintainer"}'
```

## What to try

The users sign in with `POST /api/auth/ldap/login` `{"username", "password"}`, or with the company form on the sign-in page.

| User | Password | Expected |
|---|---|---|
| `ada` | `ada-pass` | 200, a new account `ada`; teams: devs (member), leads (maintainer) |
| `bob` | `bob-pass` | 200; devs only. Not ops (see below) |
| `carol` | `carol-pass` | 200; no team |
| `john.doe` | `john-pass` | 200, git2 username `john-doe` |
| `nomail` | `nomail-pass` | 403, the entry has no usable email |
| `root` | `root-pass` | 409 when the first admin's email is `root@example.com`: admin accounts are never linked |
| `ada` | wrong, 5 times | 401 each time, then 429 for 15 minutes without a bind |
| `nobody` | anything | 401, the same as a wrong password |

Also worth trying:
- **A password account.** Make `carol@example.com` in Admin with a password before carol's first LDAP sign-in. The LDAP sign-in then answers 409, and the password keeps working.
- **Teams follow the directory.** Take ada out of `cn=leads` (`ldapmodify`), sign in again, and she leaves the leads team.
- **`groupOfUniqueNames`.** To read `cn=ops`, set `group_filter` to `(|(objectClass=groupOfNames)(objectClass=groupOfUniqueNames))` and `group_member_attribute` to `uniqueMember`. Then `groupOfNames` groups no longer match, because they hold `member`. One directory uses one member attribute in v0.
