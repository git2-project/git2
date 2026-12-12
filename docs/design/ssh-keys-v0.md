# SSH keys v0

Owner: Beste. Scope: WBS-3.2 (second half, after [PATs](pat-v0.md)), Requirements Specification FR-19, UC-08. The wire shapes are in [`contracts/auth-svc/openapi.yaml`](../../contracts/auth-svc/openapi.yaml). Reviewers: Abdullah (Git core, for the SSH transport), Bilge (the Dash settings page).

## What this delivers

Users add, list and delete the SSH public keys of their account, and each key is shown with its fingerprint (FR-19). git2 does not serve Git over SSH yet: that is WBS-5.3, optional, in git2-codeplane. This note fixes what the transport will find when it comes: one account per key, looked up by fingerprint.

## Which keys are accepted

One OpenSSH public key, the line of a `.pub` file: `<type> <base64> [comment]`.

| Accepted | Refused |
|---|---|
| `ssh-ed25519`, `sk-ssh-ed25519@openssh.com` | `ssh-dss` (DSA): off by default since OpenSSH 7.0 |
| `ecdsa-sha2-nistp256`, `-nistp384`, `-nistp521`, `sk-ecdsa-sha2-nistp256@openssh.com` | RSA under 2048 bits |
| `ssh-rsa` with at least 2048 bits | certificates (`…-cert-v01@openssh.com`) |
| | `authorized_keys` options (`command=…`), more than one key, more than 16 KiB |

A pasted **private key** gets its own message: "paste the public key (the .pub file) instead". Pasting the wrong file is the most common mistake, and the user should know that the private key left their machine.

## What is stored

The key is stored without options or comment, as `<type> <base64>`, with its type and its SHA256 fingerprint (`SHA256:` + 43 base64 characters, as `ssh-keygen -l` prints it).

- **The fingerprint is unique across the instance.** A key that is already on an account, the caller's or anyone else's, is refused with 409. The answer does not say whose, so it reveals nothing about other accounts. One key, one account: this is what lets the SSH transport tell the user from the key alone.
- **Title.** It is the one given (1 to 100 characters). Without one, it is the key's comment (cut to 100 characters), or `<type> key`.
- **`last_used_at`** is there for the SSH transport to fill in. It stays empty until then.
- Deleting a key frees it at once. Deleting a user deletes their keys, though users are disabled, never deleted.

A public key is not a secret, so the API returns it. A disabled account keeps its keys. The SSH transport will refuse them, as the gateway refuses the account's PATs.

## API

| Method | Path | |
|---|---|---|
| `GET` | `/api/auth/ssh-keys` | the caller's keys, newest first |
| `POST` | `/api/auth/ssh-keys` | `{key, title?}` → `201` key; `400` with the reason; `409` key already in use |
| `DELETE` | `/api/auth/ssh-keys/{key_id}` | `204`; another user's key is a `404` |

Like PATs, keys are managed with a signed-in session only. A PAT gets 403, so a leaked token cannot add a key and gain a second way in.

## Storage

Migration `010_auth_ssh_keys.sql`: `auth_svc.ssh_keys` (`id`, `user_id`, `title`, `key_type`, `public_key`, `fingerprint` unique, `created_at`, `last_used_at`).
