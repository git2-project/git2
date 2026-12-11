import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createFirstAdmin, getSetupStatus } from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("setup client", () => {
  it("reads the setup status without a session", async () => {
    saveTokens({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 });
    fetchMock.mockResolvedValueOnce(json({ needs_setup: true }));
    expect(await getSetupStatus()).toEqual({ needsSetup: true });
    const [url, init] = fetchMock.mock.calls[0];
    expect(new URL(String(url), "http://localhost").pathname).toBe("/api/setup/status");
    expect(new Headers(init?.headers).get("Authorization")).toBeNull();
  });

  it("creates the first admin with the token in the body", async () => {
    fetchMock.mockResolvedValueOnce(json({ id: "u1", username: "root", role: "admin" }, 201));
    const u = await createFirstAdmin({ setupToken: "tok", email: "root@example.com", username: "root", password: "secret-pass" });
    expect(u.role).toBe("admin");
    const [url, init] = fetchMock.mock.calls[0];
    expect(new URL(String(url), "http://localhost").pathname).toBe("/api/setup/admin");
    expect(init?.method).toBe("POST");
    expect(JSON.parse(String(init?.body))).toEqual({
      setup_token: "tok",
      email: "root@example.com",
      username: "root",
      password: "secret-pass",
    });
  });

  it("passes auth-svc's refusal on", async () => {
    fetchMock.mockResolvedValueOnce(json({ error: "invalid setup token" }, 403));
    await expect(
      createFirstAdmin({ setupToken: "bad", email: "a@b.c", username: "abc", password: "secret-pass" }),
    ).rejects.toMatchObject({ status: 403, message: "invalid setup token" });
  });
});
