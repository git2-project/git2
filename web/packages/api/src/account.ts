import { request } from "./client";
import { ApiError } from "./errors";

// Client for the caller's personal access tokens and SSH keys in auth-svc
// (contracts/auth-svc/openapi.yaml; docs/design/pat-v0.md and
// ssh-keys-v0.md). auth-svc's types are not generated, so these follow its
// schemas by hand, like User in auth.ts. Every route needs a signed-in
// session: a PAT gets 403.

// TokenScope is auth-svc's TokenScope. "write" includes "read".
export type TokenScope = "read" | "write";

// PersonalAccessToken is auth-svc's PersonalAccessToken: never the value,
// only its first characters.
export interface PersonalAccessToken {
  id: string;
  name: string;
  scopes: TokenScope[];
  // "git2_pat_AbCd", to recognise the token by.
  token_prefix: string;
  created_at: string;
  // Updated at most once a minute.
  last_used_at: string | null;
  // null: the token does not expire.
  expires_at: string | null;
}

// CreatePersonalAccessTokenRequest is auth-svc's request of the same name.
export interface CreatePersonalAccessTokenRequest {
  name: string;
  scopes: TokenScope[];
  // Must be in the future; left out, the token does not expire.
  expires_at?: string;
}

export interface CreatedPersonalAccessToken {
  token: PersonalAccessToken;
  // The secret, from the X-Personal-Access-Token header. It is never
  // returned again.
  value: string;
}

// SSHKey is auth-svc's SSHKey. A public key is not a secret.
export interface SSHKey {
  id: string;
  title: string;
  key_type: string;
  // "<type> <base64>", without options or comment.
  public_key: string;
  // "SHA256:…", as ssh-keygen -l prints it.
  fingerprint: string;
  created_at: string;
  // Stays null until Git over SSH exists (WBS-5.3).
  last_used_at: string | null;
}

// AddSSHKeyRequest is auth-svc's request of the same name.
export interface AddSSHKeyRequest {
  // The line of a .pub file.
  key: string;
  // Left out, auth-svc uses the key's comment, else "<type> key".
  title?: string;
}

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await request(path, { auth: true, signal });
  return (await res.json()) as T;
}

// listPersonalAccessTokens returns the caller's tokens, newest first.
export async function listPersonalAccessTokens(signal?: AbortSignal): Promise<PersonalAccessToken[]> {
  const body = await getJSON<{ tokens: PersonalAccessToken[] }>("/api/auth/tokens", signal);
  return body.tokens;
}

// createPersonalAccessToken makes a token and returns it with its value,
// which the server shows this once. 409: the name is taken, or the caller
// already holds 100 tokens.
export async function createPersonalAccessToken(
  req: CreatePersonalAccessTokenRequest,
): Promise<CreatedPersonalAccessToken> {
  const res = await request("/api/auth/tokens", { method: "POST", body: req, auth: true });
  const value = res.headers.get("X-Personal-Access-Token");
  if (!value) throw new ApiError(500, "token response had no value");
  return { token: (await res.json()) as PersonalAccessToken, value };
}

// revokePersonalAccessToken deletes a token; it is refused from the next
// request on.
export async function revokePersonalAccessToken(id: string): Promise<void> {
  await request(`/api/auth/tokens/${encodeURIComponent(id)}`, { method: "DELETE", auth: true });
}

// listSSHKeys returns the caller's keys, newest first.
export async function listSSHKeys(signal?: AbortSignal): Promise<SSHKey[]> {
  const body = await getJSON<{ keys: SSHKey[] }>("/api/auth/ssh-keys", signal);
  return body.keys;
}

// addSSHKey adds one public key. 400 says why a key is refused; 409: the key
// is already on an account (this one or another).
export async function addSSHKey(req: AddSSHKeyRequest): Promise<SSHKey> {
  const res = await request("/api/auth/ssh-keys", { method: "POST", body: req, auth: true });
  return (await res.json()) as SSHKey;
}

// deleteSSHKey deletes a key; it can be added again.
export async function deleteSSHKey(id: string): Promise<void> {
  await request(`/api/auth/ssh-keys/${encodeURIComponent(id)}`, { method: "DELETE", auth: true });
}
