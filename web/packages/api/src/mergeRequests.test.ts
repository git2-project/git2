import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  ApiError,
  approveMergeRequest,
  compareRefs,
  createMergeRequest,
  listMergeRequests,
  mergeMergeRequest,
  unapproveMergeRequest,
  updateMergeRequest,
} from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();
const repo = { owner: "ada", repo: "billing" };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function call(n = 0): { url: URL; init: RequestInit | undefined } {
  const [input, init] = fetchMock.mock.calls[n];
  return { url: new URL(String(input), "http://localhost"), init };
}

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  saveTokens({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("merge request client", () => {
  it("compares refs with base and head in the query", async () => {
    fetchMock.mockResolvedValue(json({ ahead_by: 1 }));
    await compareRefs(repo, "refs/heads/main", "refs/heads/feature/login");
    const { url } = call();
    expect(url.pathname).toBe("/api/repos/ada/billing/compare");
    expect(url.searchParams.get("base")).toBe("refs/heads/main");
    expect(url.searchParams.get("head")).toBe("refs/heads/feature/login");
  });

  it("lists by state and page", async () => {
    fetchMock.mockResolvedValue(json({ merge_requests: [] }));
    await listMergeRequests(repo, { state: "merged", pageToken: "m1.7" });
    const { url } = call();
    expect(url.pathname).toBe("/api/repos/ada/billing/merge-requests");
    expect(url.searchParams.get("state")).toBe("merged");
    expect(url.searchParams.get("page_token")).toBe("m1.7");
  });

  it("sends changes as JSON with the access token", async () => {
    fetchMock.mockImplementation(async () => json({ number: 3 }));
    await createMergeRequest(repo, { title: "Add login", source_branch: "login", target_branch: "main" });
    await updateMergeRequest(repo, 3, { state: "closed" });
    await approveMergeRequest(repo, 3);
    await unapproveMergeRequest(repo, 3);
    await mergeMergeRequest(repo, 3, { strategy: "squash", sha: "a".repeat(40) });

    const seen = fetchMock.mock.calls.map((_, i) => {
      const { url, init } = call(i);
      return [init?.method, url.pathname, init?.body];
    });
    expect(seen).toEqual([
      ["POST", "/api/repos/ada/billing/merge-requests", '{"title":"Add login","source_branch":"login","target_branch":"main"}'],
      ["PATCH", "/api/repos/ada/billing/merge-requests/3", '{"state":"closed"}'],
      ["POST", "/api/repos/ada/billing/merge-requests/3/approvals", undefined],
      ["DELETE", "/api/repos/ada/billing/merge-requests/3/approvals", undefined],
      ["POST", "/api/repos/ada/billing/merge-requests/3/merge", `{"strategy":"squash","sha":"${"a".repeat(40)}"}`],
    ]);
    expect(new Headers(call(0).init?.headers).get("Authorization")).toBe("Bearer a1");
  });

  it("gives a refused merge's reason", async () => {
    fetchMock.mockResolvedValue(
      json({ error: "the source branch has new commits; review them first", reason: "source_moved" }, 409),
    );
    const err = await mergeMergeRequest(repo, 3, { strategy: "merge_commit", sha: "b".repeat(40) }).catch(
      (e: unknown) => e,
    );
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, reason: "source_moved", message: expect.stringContaining("new commits") });
  });
});
