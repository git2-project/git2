import { request } from "./client";
import type { components, operations } from "./generated/dash-api";
import { getJSON, page, repoPath, url, type PageOptions, type RepoName } from "./repos";

// Client for dash-api's merge request endpoints (WBS-8.2): compare two
// refs, open, list, change, approve and merge merge requests.

type Schemas = components["schemas"];

export type Comparison = Schemas["Comparison"];
export type MergeRequest = Schemas["MergeRequest"];
export type MergeRequestDetail = Schemas["MergeRequestDetail"];
export type MergeRequestState = Schemas["MergeRequestState"];
export type MergeStatus = Schemas["MergeStatus"];
export type MergeStrategy = Schemas["MergeStrategy"];
export type Approval = Schemas["Approval"];
export type CreateMergeRequestRequest = Schemas["CreateMergeRequestRequest"];
export type UpdateMergeRequestRequest = Schemas["UpdateMergeRequestRequest"];
export type MergeRequestMerge = Schemas["MergeRequestMerge"];
// MergeRefusalReason is ApiError.reason of a refused merge (409).
export type MergeRefusalReason = Schemas["MergeRefusal"]["reason"];
export type MergeRequestPage = operations["listMergeRequests"]["responses"][200]["content"]["application/json"];

function mrPath(name: RepoName, number: number, rest = ""): string {
  return repoPath(name, `/merge-requests/${number}${rest}`);
}

async function send<T>(path: string, method: string, body?: unknown): Promise<T> {
  const res = await request(url(path), { method, auth: true, body });
  return (await res.json()) as T;
}

// compareRefs is what head would bring to base: the commits head has and
// base lacks, and the changes since their merge base. Each ref is a branch,
// a tag, a full ref name or a full SHA.
export function compareRefs(name: RepoName, base: string, head: string, signal?: AbortSignal): Promise<Comparison> {
  return getJSON(url(repoPath(name, "/compare"), { base, head }), signal);
}

// listMergeRequests lists merge requests newest first; open ones unless
// state says otherwise.
export function listMergeRequests(
  name: RepoName,
  opts: PageOptions & { state?: MergeRequestState | "all" } = {},
): Promise<MergeRequestPage> {
  return getJSON(url(repoPath(name, "/merge-requests"), { state: opts.state, ...page(opts) }), opts.signal);
}

// createMergeRequest needs write access. Branches are names without
// refs/heads/.
export function createMergeRequest(name: RepoName, body: CreateMergeRequestRequest): Promise<MergeRequest> {
  return send(repoPath(name, "/merge-requests"), "POST", body);
}

export function getMergeRequest(name: RepoName, number: number, signal?: AbortSignal): Promise<MergeRequestDetail> {
  return getJSON(url(mrPath(name, number)), signal);
}

// updateMergeRequest changes the fields given; state closes or reopens.
export function updateMergeRequest(
  name: RepoName,
  number: number,
  body: UpdateMergeRequestRequest,
): Promise<MergeRequestDetail> {
  return send(mrPath(name, number), "PATCH", body);
}

// getMergeRequestDiff is the merge request's commits and changes: live from
// its branches, or from the commits saved at the merge once merged.
export function getMergeRequestDiff(name: RepoName, number: number, signal?: AbortSignal): Promise<Comparison> {
  return getJSON(url(mrPath(name, number, "/diff")), signal);
}

// approveMergeRequest approves the source branch's current commit.
export function approveMergeRequest(name: RepoName, number: number): Promise<MergeRequestDetail> {
  return send(mrPath(name, number, "/approvals"), "POST");
}

export function unapproveMergeRequest(name: RepoName, number: number): Promise<MergeRequestDetail> {
  return send(mrPath(name, number, "/approvals"), "DELETE");
}

// mergeMergeRequest merges if the source is still at body.sha. A refusal
// is an ApiError with status 409 and a MergeRefusalReason as its reason. A
// 503 may come after the merge happened: load the merge request again to
// see.
export function mergeMergeRequest(name: RepoName, number: number, body: MergeRequestMerge): Promise<MergeRequestDetail> {
  return send(mrPath(name, number, "/merge"), "POST", body);
}
