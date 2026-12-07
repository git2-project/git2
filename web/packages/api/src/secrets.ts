import { request } from "./client";
import type { components, operations } from "./generated/dash-api";
import { getJSON, page, repoPath, url, type PageOptions, type RepoName } from "./repos";

// Client for a repository's CI secrets (FR-62). dash-api needs maintain
// access for all of them. Values are write-only: they go in with
// putCISecret and never come back.

export type CISecret = components["schemas"]["CISecret"];
export type CISecretPage = operations["listCISecrets"]["responses"][200]["content"]["application/json"];

function secretPath(name: RepoName, secret: string): string {
  return repoPath(name, `/ci/secrets/${encodeURIComponent(secret)}`);
}

// listCISecrets lists names and dates, sorted by name.
export function listCISecrets(name: RepoName, opts: PageOptions = {}): Promise<CISecretPage> {
  return getJSON(url(repoPath(name, "/ci/secrets"), page(opts)), opts.signal);
}

// putCISecret adds a secret or replaces its value; created says which.
export async function putCISecret(
  name: RepoName,
  secret: string,
  value: string,
): Promise<{ secret: CISecret; created: boolean }> {
  const res = await request(url(secretPath(name, secret)), { method: "PUT", auth: true, body: { value } });
  return { secret: (await res.json()) as CISecret, created: res.status === 201 };
}

export async function deleteCISecret(name: RepoName, secret: string): Promise<void> {
  await request(url(secretPath(name, secret)), { method: "DELETE", auth: true });
}
