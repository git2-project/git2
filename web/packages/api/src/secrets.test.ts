import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { deleteCISecret, listCISecrets, putCISecret } from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();
const repo = { owner: "ada", repo: "billing" };
const secret = { name: "DEPLOY_TOKEN", created_at: "2026-12-07T12:00:00Z", updated_at: "2026-12-07T12:00:00Z" };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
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

describe("CI secrets client", () => {
  it("lists one page", async () => {
    fetchMock.mockResolvedValueOnce(json({ secrets: [secret] }));
    const page = await listCISecrets(repo, { pageSize: 100, pageToken: "p2" });
    const u = new URL(String(fetchMock.mock.calls[0][0]), "http://localhost");
    expect(u.pathname).toBe("/api/repos/ada/billing/ci/secrets");
    expect(u.searchParams.get("page_size")).toBe("100");
    expect(u.searchParams.get("page_token")).toBe("p2");
    expect(page.secrets).toEqual([secret]);
  });

  it("puts a value and says whether the secret is new", async () => {
    fetchMock.mockResolvedValueOnce(json(secret, 201)).mockResolvedValueOnce(json(secret, 200));
    expect(await putCISecret(repo, "DEPLOY_TOKEN", "a\nb")).toEqual({ secret, created: true });
    expect(await putCISecret(repo, "DEPLOY_TOKEN", "c")).toEqual({ secret, created: false });
    const [input, init] = fetchMock.mock.calls[0];
    expect(String(input)).toBe("/api/repos/ada/billing/ci/secrets/DEPLOY_TOKEN");
    expect(init?.method).toBe("PUT");
    expect(JSON.parse(String(init?.body))).toEqual({ value: "a\nb" });
  });

  it("deletes", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await deleteCISecret(repo, "DEPLOY_TOKEN");
    const [input, init] = fetchMock.mock.calls[0];
    expect(String(input)).toBe("/api/repos/ada/billing/ci/secrets/DEPLOY_TOKEN");
    expect(init?.method).toBe("DELETE");
  });
});
