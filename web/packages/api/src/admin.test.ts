import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  createLdapGroupMapping,
  createOidcProvider,
  createUser,
  deleteLdapGroupMapping,
  deleteLdapSettings,
  getLdapSettings,
  getUser,
  listLdapGroupMappings,
  listOidcProviders,
  listTeams,
  listUsers,
  putLdapSettings,
  putTeamMember,
  removeTeamMember,
  updateOidcProvider,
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

  it("lists, creates and changes OIDC providers", async () => {
    fetchMock.mockResolvedValueOnce(
      json({ providers: [{ id: "p1", slug: "company" }] }),
    );
    expect((await listOidcProviders())[0].slug).toBe("company");
    expect(calledURL().pathname).toBe("/api/admin/oidc-providers");

    fetchMock.mockResolvedValueOnce(json({ id: "p2" }, 201));
    await createOidcProvider({
      slug: "okta",
      display_name: "Okta",
      issuer: "https://okta.example",
      client_id: "git2",
      client_secret: "s",
    });
    expect(fetchMock.mock.calls[1][1]?.method).toBe("POST");

    fetchMock.mockResolvedValueOnce(json({ id: "p2" }));
    await updateOidcProvider("p2", { enabled: false });
    expect(calledURL(2).pathname).toBe("/api/admin/oidc-providers/p2");
    expect(JSON.parse(String(fetchMock.mock.calls[2][1]?.body))).toEqual({
      enabled: false,
    });
  });

  it("lists teams and changes members", async () => {
    fetchMock.mockResolvedValueOnce(json({ teams: [] }));
    await listTeams({ query: "back", pageToken: "p1" });
    expect(calledURL().pathname).toBe("/api/admin/teams");
    expect(Object.fromEntries(calledURL().searchParams)).toEqual({
      q: "back",
      page_token: "p1",
    });

    fetchMock.mockResolvedValueOnce(
      json(
        {
          user: { id: "u1", username: "bob" },
          role: "maintainer",
          added_at: "x",
          from_ldap: false,
        },
        201,
      ),
    );
    await putTeamMember("t1", "u1", "maintainer");
    expect(calledURL(1).pathname).toBe("/api/admin/teams/t1/members/u1");
    expect(fetchMock.mock.calls[1][1]?.method).toBe("PUT");
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
      role: "maintainer",
    });

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await removeTeamMember("t1", "u1");
    expect(fetchMock.mock.calls[2][1]?.method).toBe("DELETE");
  });

  it("reads LDAP settings, and null when LDAP is not configured", async () => {
    fetchMock.mockResolvedValueOnce(
      json({ error: "LDAP is not configured" }, 404),
    );
    expect(await getLdapSettings()).toBeNull();
    expect(calledURL().pathname).toBe("/api/admin/ldap");

    fetchMock.mockResolvedValueOnce(json({ url: "ldaps://ldap.example.org" }));
    expect((await getLdapSettings())?.url).toBe("ldaps://ldap.example.org");

    // Other failures are not "not configured".
    fetchMock.mockResolvedValueOnce(json({ error: "x" }, 503));
    await expect(getLdapSettings()).rejects.toMatchObject({ status: 503 });
  });

  it("saves and deletes LDAP settings, and changes group mappings", async () => {
    fetchMock.mockResolvedValueOnce(json({ url: "ldaps://l" }));
    await putLdapSettings({
      url: "ldaps://l",
      bind_dn: "cn=git2",
      user_base_dn: "ou=people",
    });
    expect(fetchMock.mock.calls[0][1]?.method).toBe("PUT");
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
      url: "ldaps://l",
      bind_dn: "cn=git2",
      user_base_dn: "ou=people",
    });

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await deleteLdapSettings();
    expect(calledURL(1).pathname).toBe("/api/admin/ldap");
    expect(fetchMock.mock.calls[1][1]?.method).toBe("DELETE");

    fetchMock.mockResolvedValueOnce(json({ mappings: [{ id: "m1" }] }));
    expect((await listLdapGroupMappings())[0].id).toBe("m1");
    expect(calledURL(2).pathname).toBe("/api/admin/ldap/group-mappings");

    fetchMock.mockResolvedValueOnce(json({ id: "m2" }, 201));
    await createLdapGroupMapping({ group_dn: "cn=devs", team_id: "t1" });
    expect(fetchMock.mock.calls[3][1]?.method).toBe("POST");
    expect(JSON.parse(String(fetchMock.mock.calls[3][1]?.body))).toEqual({
      group_dn: "cn=devs",
      team_id: "t1",
    });

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await deleteLdapGroupMapping("m/2");
    expect(calledURL(4).pathname).toBe("/api/admin/ldap/group-mappings/m%2F2");
    expect(fetchMock.mock.calls[4][1]?.method).toBe("DELETE");
  });
});
