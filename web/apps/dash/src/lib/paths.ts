import type { RepoName } from "@git2/api";

// Links inside a repository. A ref can contain "/" (feature/login), so it
// travels as one encoded segment; react-router decodes it back into the
// :ref param. Each part of a file path is encoded on its own, so "/" stays a
// separator and names like "a#b" or "100%" survive.

function encodePath(path: string): string {
  return path.split("/").map(encodeURIComponent).join("/");
}

export function repoHome({ owner, repo }: RepoName): string {
  return `/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`;
}

export function treeLink(name: RepoName, ref: string, path = ""): string {
  const base = `${repoHome(name)}/tree/${encodeURIComponent(ref)}`;
  return path ? `${base}/${encodePath(path)}` : base;
}

export function blobLink(name: RepoName, ref: string, path: string): string {
  return `${repoHome(name)}/blob/${encodeURIComponent(ref)}/${encodePath(path)}`;
}

export function commitsLink(name: RepoName, ref: string, path?: string): string {
  const base = `${repoHome(name)}/commits/${encodeURIComponent(ref)}`;
  return path ? `${base}?path=${encodeURIComponent(path)}` : base;
}

export function commitLink(name: RepoName, sha: string): string {
  return `${repoHome(name)}/commit/${encodeURIComponent(sha)}`;
}

export function settingsLink(name: RepoName): string {
  return `${repoHome(name)}/settings`;
}

export function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

// pipelinesLink lists pipelines, of one full ref name when given.
export function pipelinesLink(name: RepoName, ref?: string): string {
  const base = `${repoHome(name)}/pipelines`;
  return ref ? `${base}?ref=${encodeURIComponent(ref)}` : base;
}

export function pipelineLink(name: RepoName, id: string): string {
  return `${repoHome(name)}/pipelines/${encodeURIComponent(id)}`;
}

export function jobLink(name: RepoName, id: string): string {
  return `${repoHome(name)}/jobs/${encodeURIComponent(id)}`;
}

// shortId shows a pipeline's UUID as its first 8 characters.
export function shortId(id: string): string {
  return id.slice(0, 8);
}

// mergeRequestsLink lists merge requests: open ones, or those of state.
export function mergeRequestsLink(name: RepoName, state?: string): string {
  const base = `${repoHome(name)}/merge-requests`;
  return state && state !== "open" ? `${base}?state=${encodeURIComponent(state)}` : base;
}

export type MergeRequestTab = "overview" | "commits" | "changes";

export function mergeRequestLink(name: RepoName, number: number, tab: MergeRequestTab = "overview"): string {
  const base = `${repoHome(name)}/merge-requests/${number}`;
  return tab === "overview" ? base : `${base}?tab=${tab}`;
}

// newMergeRequestLink opens the new merge request page, with the branches
// chosen when given.
export function newMergeRequestLink(name: RepoName, source?: string, target?: string): string {
  const params = new URLSearchParams();
  if (source) params.set("source", source);
  if (target) params.set("target", target);
  const qs = params.toString();
  return `${repoHome(name)}/merge-requests/new${qs ? `?${qs}` : ""}`;
}
