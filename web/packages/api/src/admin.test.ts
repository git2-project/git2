import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  createUser,
  getPublicInstance,
  getSettings,
  getUser,
  listAuditLog,
  listUsers,
  updateInstanceSettings,
  updateUser,
} from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function calledURL(n = 0): URL {
  return new URL(String(fetchMock.mock.calls[n][0]), "http://localhost");
}

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  saveTokens({
    access: "a1",
    refresh: "r1",
    accessExpiresAt: Date.now() + 60_000,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("admin client", () => {
  it("lists users with the filters in the query and the bearer token", async () => {
    fetchMock.mockResolvedValueOnce(json({ users: [], next_page_token: "n2" }));

    const page = await listUsers({
      query: "ad",
      role: "admin",
      active: false,
      pageToken: "n1",
    });

    expect(page.next_page_token).toBe("n2");
    const u = calledURL();
    expect(u.pathname).toBe("/api/admin/users");
    expect(Object.fromEntries(u.searchParams)).toEqual({
      q: "ad",
      role: "admin",
      active: "false",
      page_token: "n1",
    });
    expect(
      new Headers(fetchMock.mock.calls[0][1]?.headers).get("Authorization"),
    ).toBe("Bearer a1");
  });

  it("leaves out filters that are not set", async () => {
    fetchMock.mockResolvedValueOnce(json({ users: [] }));
    await listUsers({ query: "" });
    expect(calledURL().search).toBe("");
  });

  it("creates, reads and updates a user", async () => {
    fetchMock.mockResolvedValueOnce(json({ id: "u1", username: "bob" }, 201));
    await createUser({
      email: "bob@example.com",
      username: "bob",
      password: "secret-pass",
    });
    expect(fetchMock.mock.calls[0][1]?.method).toBe("POST");
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
      email: "bob@example.com",
      username: "bob",
      password: "secret-pass",
    });

    fetchMock.mockResolvedValueOnce(json({ id: "u1", teams: [] }));
    await getUser("u1");
    expect(calledURL(1).pathname).toBe("/api/admin/users/u1");

    fetchMock.mockResolvedValueOnce(json({ id: "u1", is_active: false }));
    await updateUser("u1", { is_active: false });
    expect(fetchMock.mock.calls[2][1]?.method).toBe("PATCH");
    expect(JSON.parse(String(fetchMock.mock.calls[2][1]?.body))).toEqual({
      is_active: false,
    });
  });

  it("passes the server's 409 message on", async () => {
    fetchMock.mockResolvedValueOnce(
      json(
        { error: "the last active admin cannot be demoted or disabled" },
        409,
      ),
    );
    await expect(updateUser("u1", { is_active: false })).rejects.toMatchObject({
      status: 409,
      message: "the last active admin cannot be demoted or disabled",
    });
  });

  it("reads the audit log with its filters", async () => {
    fetchMock.mockResolvedValueOnce(
      json({ entries: [], next_page_token: "p2" }),
    );
    const page = await listAuditLog({
      actor: "root",
      action: "user.",
      objectType: "user",
      objectId: "u1",
      from: "2026-12-01T00:00:00Z",
      pageToken: "p1",
    });
    expect(page.next_page_token).toBe("p2");
    const u = calledURL();
    expect(u.pathname).toBe("/api/admin/audit-log");
    expect(Object.fromEntries(u.searchParams)).toEqual({
      actor: "root",
      action: "user.",
      object_type: "user",
      object_id: "u1",
      from: "2026-12-01T00:00:00Z",
      page_token: "p1",
    });
    expect(
      new Headers(fetchMock.mock.calls[0][1]?.headers).get("Authorization"),
    ).toBe("Bearer a1");
  });

  it("reads and changes the instance settings", async () => {
    const view = {
      instance: { name: "Acme", updated_at: null, updated_by: null },
      external_url: "https://git.example",
    };
    fetchMock.mockResolvedValueOnce(json(view));
    expect((await getSettings()).instance.name).toBe("Acme");
    expect(calledURL().pathname).toBe("/api/admin/settings");

    fetchMock.mockResolvedValueOnce(json(view));
    await updateInstanceSettings({ name: "Acme" });
    expect(calledURL(1).pathname).toBe("/api/admin/settings/instance");
    expect(fetchMock.mock.calls[1][1]?.method).toBe("PATCH");
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
      name: "Acme",
    });
  });

  it("reads the public instance name without a session", async () => {
    fetchMock.mockResolvedValueOnce(json({ name: "Acme Git" }));
    expect(await getPublicInstance()).toEqual({ name: "Acme Git" });
    expect(calledURL().pathname).toBe("/api/auth/instance");
    expect(
      new Headers(fetchMock.mock.calls[0][1]?.headers).get("Authorization"),
    ).toBeNull();
  });
});
