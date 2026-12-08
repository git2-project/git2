import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  addSSHKey,
  createPersonalAccessToken,
  deleteSSHKey,
  listPersonalAccessTokens,
  listSSHKeys,
  revokePersonalAccessToken,
} from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

function call(n = 0) {
  const [input, init] = fetchMock.mock.calls[n];
  const headers = new Headers(init?.headers);
  return {
    path: new URL(String(input), "http://localhost").pathname,
    method: init?.method ?? "GET",
    auth: headers.get("Authorization"),
    body: init?.body ? JSON.parse(String(init.body)) : undefined,
  };
}

const token = {
  id: "t1",
  name: "laptop",
  scopes: ["read", "write"],
  token_prefix: "git2_pat_AbCd",
  created_at: "2026-12-01T10:00:00Z",
  last_used_at: null,
  expires_at: null,
};
const value = "git2_pat_" + "a".repeat(40);

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  saveTokens({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("personal access tokens", () => {
  it("lists the caller's tokens with the session", async () => {
    fetchMock.mockResolvedValueOnce(json({ tokens: [token] }));
    expect(await listPersonalAccessTokens()).toEqual([token]);
    expect(call()).toMatchObject({ path: "/api/auth/tokens", method: "GET", auth: "Bearer a1" });
  });

  it("creates a token and returns the value from the header", async () => {
    fetchMock.mockResolvedValueOnce(json(token, 201, { "X-Personal-Access-Token": value }));
    const created = await createPersonalAccessToken({
      name: "laptop",
      scopes: ["write"],
      expires_at: "2027-01-01T00:00:00.000Z",
    });
    expect(created).toEqual({ token, value });
    expect(call()).toMatchObject({
      path: "/api/auth/tokens",
      method: "POST",
      auth: "Bearer a1",
      body: { name: "laptop", scopes: ["write"], expires_at: "2027-01-01T00:00:00.000Z" },
    });
  });

  it("refuses a created token without its value", async () => {
    fetchMock.mockResolvedValueOnce(json(token, 201));
    await expect(createPersonalAccessToken({ name: "laptop", scopes: ["read"] })).rejects.toMatchObject({
      status: 500,
    });
  });

  it("passes a 409 message on", async () => {
    fetchMock.mockResolvedValueOnce(json({ error: "a token with this name already exists" }, 409));
    await expect(createPersonalAccessToken({ name: "laptop", scopes: ["read"] })).rejects.toMatchObject({
      status: 409,
      message: "a token with this name already exists",
    });
  });

  it("revokes a token by id", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await revokePersonalAccessToken("t/1");
    expect(call()).toMatchObject({ path: "/api/auth/tokens/t%2F1", method: "DELETE", auth: "Bearer a1" });
  });
});

describe("SSH keys", () => {
  const key = {
    id: "k1",
    title: "ada@laptop",
    key_type: "ssh-ed25519",
    public_key: "ssh-ed25519 AAAAC3Nza",
    fingerprint: "SHA256:" + "A".repeat(43),
    created_at: "2026-12-01T10:00:00Z",
    last_used_at: null,
  };

  it("lists the caller's keys", async () => {
    fetchMock.mockResolvedValueOnce(json({ keys: [key] }));
    expect(await listSSHKeys()).toEqual([key]);
    expect(call()).toMatchObject({ path: "/api/auth/ssh-keys", method: "GET", auth: "Bearer a1" });
  });

  it("adds a key and leaves a missing title out", async () => {
    fetchMock.mockResolvedValueOnce(json(key, 201));
    expect(await addSSHKey({ key: "ssh-ed25519 AAAAC3Nza ada@laptop" })).toEqual(key);
    expect(call()).toMatchObject({
      path: "/api/auth/ssh-keys",
      method: "POST",
      body: { key: "ssh-ed25519 AAAAC3Nza ada@laptop" },
    });
  });

  it("passes the 400 reason on", async () => {
    fetchMock.mockResolvedValueOnce(json({ error: "paste the public key (the .pub file) instead" }, 400));
    await expect(addSSHKey({ key: "-----BEGIN OPENSSH PRIVATE KEY-----" })).rejects.toMatchObject({
      status: 400,
      message: "paste the public key (the .pub file) instead",
    });
  });

  it("deletes a key by id", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await deleteSSHKey("k1");
    expect(call()).toMatchObject({ path: "/api/auth/ssh-keys/k1", method: "DELETE" });
  });
});
