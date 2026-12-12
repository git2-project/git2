import type { LdapGroupMapping, LdapSettings, Team, User } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { AuthenticationPage } from "./pages/auth/AuthenticationPage";
import { LdapPage } from "./pages/auth/LdapPage";

const when = "2026-12-01T10:00:00Z";
const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function json(body: unknown, status = 200) {
  return new Response(body === null ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function stored(over: Partial<LdapSettings> = {}): LdapSettings {
  return {
    url: "ldaps://ldap.example.org",
    start_tls: false,
    bind_dn: "cn=git2,ou=services,dc=example,dc=org",
    has_bind_password: true,
    user_base_dn: "ou=people,dc=example,dc=org",
    user_filter: "(objectClass=person)",
    username_attribute: "uid",
    email_attribute: "mail",
    id_attribute: "entryUUID",
    group_base_dn: "ou=groups,dc=example,dc=org",
    group_filter: "(|(objectClass=groupOfNames)(objectClass=group))",
    group_member_attribute: "member",
    enabled: true,
    created_at: when,
    updated_at: when,
    ...over,
  };
}

const teams: Team[] = [
  { id: "t2", name: "backend", description: "", member_count: 4, created_at: when, updated_at: when },
  { id: "t1", name: "back", description: "", member_count: 1, created_at: when, updated_at: when },
];

let settings: LdapSettings | null;
let mappings: LdapGroupMapping[];
let answer: ((method: string, path: string, body: Record<string, unknown> | undefined) => Response | null) | null;
let saves = 0;
const fetchMock = vi.fn<typeof fetch>();

// api follows admin-api's rules for LDAP (admin-api/ldap.go).
function api(method: string, url: URL, body: Record<string, unknown> | undefined): Response {
  const path = url.pathname;
  const special = answer?.(method, path, body);
  if (special) return special;
  if (path === "/api/admin/oidc-providers") return json({ providers: [] });
  if (path === "/api/admin/ldap") {
    if (method === "GET") return settings ? json(settings) : json({ error: "LDAP is not configured" }, 404);
    if (method === "DELETE") {
      if (!settings) return json({ error: "LDAP is not configured" }, 404);
      settings = null;
      return json(null, 204);
    }
    if (method === "PUT") {
      const b = body!;
      const same = settings && settings.url === b.url && settings.start_tls === b.start_tls && settings.bind_dn === b.bind_dn;
      if (b.bind_password === undefined && !same) {
        return json({ error: settings ? "bind_password is required when url, start_tls or bind_dn change" : "bind_password is required" }, 400);
      }
      const rest = { ...b };
      delete rest.bind_password;
      saves++;
      settings = stored({ ...(rest as Partial<LdapSettings>), updated_at: `2026-12-12T10:00:0${saves}Z` });
      return json(settings);
    }
  }
  if (path === "/api/admin/teams" && method === "GET") {
    const q = url.searchParams.get("q") ?? "";
    return json({ teams: teams.filter((t) => t.name.startsWith(q)) });
  }
  if (path === "/api/admin/ldap/group-mappings") {
    if (method === "GET") return json({ mappings });
    const team = teams.find((t) => t.id === body!.team_id);
    if (!team) return json({ error: "team_id: no such team" }, 400);
    const dn = String(body!.group_dn).toLowerCase().replace(/,\s+/g, ",");
    if (mappings.some((m) => m.group_dn === dn && m.team_id === team.id)) {
      return json({ error: "this group is already mapped to this team" }, 409);
    }
    const m: LdapGroupMapping = {
      id: `m${mappings.length + 1}`,
      group_dn: dn,
      team_id: team.id,
      team_name: team.name,
      role: (body!.role as LdapGroupMapping["role"] | undefined) ?? "member",
      created_at: when,
    };
    mappings.push(m);
    return json(m, 201);
  }
  const m = /^\/api\/admin\/ldap\/group-mappings\/([^/]+)$/.exec(path);
  if (m && method === "DELETE") {
    if (!mappings.some((x) => x.id === m[1])) return json({ error: "mapping not found" }, 404);
    mappings = mappings.filter((x) => x.id !== m[1]);
    return json(null, 204);
  }
  return json({ error: "not found" }, 404);
}

beforeEach(() => {
  settings = stored();
  mappings = [
    {
      id: "m0",
      group_dn: "cn=admins,ou=groups,dc=example,dc=org",
      team_id: "t2",
      team_name: "backend",
      role: "maintainer",
      created_at: when,
    },
  ];
  answer = null;
  saves = 0;
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    return api(init?.method ?? "GET", url, body);
  });
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function sent(method: string, path: string) {
  return fetchMock.mock.calls
    .filter(([input, init]) => init?.method === method && new URL(String(input), "http://localhost").pathname === path)
    .map(([, init]) => (init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined));
}

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="authentication" element={<AuthenticationPage />} />
          <Route path="authentication/ldap" element={<LdapPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

async function settingsForm() {
  return screen.findByRole("form", { name: "LDAP settings" });
}

describe("LDAP in Admin (FR-22–FR-24, UC-05)", () => {
  it("sets LDAP up with the defaults, and asks for the bind password first", async () => {
    settings = null;
    const u = userEvent.setup();
    renderAt("/authentication");
    expect(await screen.findByText("Not set up.")).toBeInTheDocument();
    await u.click(screen.getByRole("link", { name: "Set up LDAP" }));
    expect(screen.getByTestId("where")).toHaveTextContent("/authentication/ldap");

    const form = await settingsForm();
    expect(within(form).getByRole("heading", { name: "Set up LDAP" })).toBeInTheDocument();
    expect(within(form).getByLabelText("Username attribute")).toHaveValue("uid");
    expect(within(form).getByLabelText("ID attribute")).toHaveValue("entryUUID");
    expect(within(form).getByRole("button", { name: "Check and save" })).toBeDisabled();

    await u.type(within(form).getByLabelText("Server URL"), "ldap://ldap.corp:389");
    await u.click(within(form).getByLabelText(/StartTLS/));
    await u.type(within(form).getByLabelText("Bind DN"), "cn=git2,dc=corp");
    await u.type(within(form).getByLabelText("User base DN"), "ou=people,dc=corp");
    await u.click(within(form).getByRole("button", { name: "Check and save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("Type the bind password.");
    expect(sent("PUT", "/api/admin/ldap")).toHaveLength(0);

    await u.type(within(form).getByLabelText("Bind password"), "pw");
    await u.click(within(form).getByRole("button", { name: "Check and save" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Saved. git2 signed in to the directory and searched it.");
    expect(sent("PUT", "/api/admin/ldap")).toEqual([
      {
        url: "ldap://ldap.corp:389",
        start_tls: true,
        bind_dn: "cn=git2,dc=corp",
        bind_password: "pw",
        user_base_dn: "ou=people,dc=corp",
        user_filter: "(objectClass=person)",
        username_attribute: "uid",
        email_attribute: "mail",
        id_attribute: "entryUUID",
        group_base_dn: "",
        group_filter: "(|(objectClass=groupOfNames)(objectClass=group))",
        group_member_attribute: "member",
        enabled: true,
      },
    ]);
    // Saved: the password is not shown, and groups are not read yet.
    expect(screen.getByLabelText("New bind password")).toHaveValue("");
    expect(screen.getByText(/Groups are not read/)).toBeInTheDocument();
  });

  it("keeps the stored bind password only for the same server and account", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    const form = await settingsForm();
    expect(within(form).getByLabelText("New bind password")).toHaveAttribute(
      "placeholder",
      "Leave empty to keep the stored one",
    );

    const filter = within(form).getByLabelText("User filter");
    await u.clear(filter);
    await u.type(filter, "(&(objectClass=person)(memberOf=cn=git,ou=groups,dc=example,dc=org))");
    await u.click(within(form).getByRole("button", { name: "Check and save" }));
    await screen.findByRole("status");
    const first = sent("PUT", "/api/admin/ldap")[0]!;
    expect(first).not.toHaveProperty("bind_password");
    expect(first.user_filter).toBe("(&(objectClass=person)(memberOf=cn=git,ou=groups,dc=example,dc=org))");

    const form2 = await settingsForm();
    const bindDn = within(form2).getByLabelText("Bind DN");
    await u.clear(bindDn);
    await u.type(bindDn, "cn=other,dc=example,dc=org");
    expect(within(form2).getByLabelText("New bind password")).toHaveAttribute("placeholder", "Required");
    await u.click(within(form2).getByRole("button", { name: "Check and save" }));
    expect(await within(form2).findByRole("alert")).toHaveTextContent(
      "Type the bind password: it is needed again when the URL, StartTLS or the bind DN change.",
    );
    expect(sent("PUT", "/api/admin/ldap")).toHaveLength(1);

    await u.type(within(form2).getByLabelText("New bind password"), "pw2");
    await u.click(within(form2).getByRole("button", { name: "Check and save" }));
    await waitFor(() => expect(sent("PUT", "/api/admin/ldap")).toHaveLength(2));
    expect(sent("PUT", "/api/admin/ldap")[1]).toMatchObject({ bind_dn: "cn=other,dc=example,dc=org", bind_password: "pw2" });
  });

  it("shows why the settings were not saved", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    const form = await settingsForm();
    const save = within(form).getByRole("button", { name: "Check and save" });

    answer = (method) =>
      method === "PUT" ? json({ error: "LDAP check failed: bind as cn=git2,ou=services,dc=example,dc=org: invalid credentials" }, 400) : null;
    await u.click(save);
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "LDAP check failed: bind as cn=git2,ou=services,dc=example,dc=org: invalid credentials.",
    );

    answer = (method) =>
      method === "PUT"
        ? json({ error: "id_attribute cannot change while accounts are linked to directory entries; delete the LDAP settings first" }, 409)
        : null;
    await u.click(save);
    expect(await within(form).findByRole("alert")).toHaveTextContent("Id_attribute cannot change while accounts are linked");

    answer = (method) => (method === "PUT" ? json({ error: "LDAP needs GIT2_SECRET_KEY" }, 503) : null);
    await u.click(save);
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "LDAP sign-in is off on this instance: the operator has to set GIT2_SECRET_KEY in git2.yaml and restart git2.",
    );
  });

  it("turns LDAP off without checking the directory", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    const form = await settingsForm();
    await u.click(within(form).getByLabelText("LDAP sign-in is on"));
    await u.click(within(form).getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Saved. LDAP sign-in is off; the directory was not checked.");
    expect(sent("PUT", "/api/admin/ldap")[0]).toMatchObject({ enabled: false });
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Disabled");
  });

  it("deletes the settings after a confirmation", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    await settingsForm();
    await u.click(screen.getByRole("button", { name: "Delete settings…" }));
    expect(sent("DELETE", "/api/admin/ldap")).toHaveLength(0);
    await u.click(screen.getByRole("button", { name: "Delete the settings" }));
    expect(await screen.findByRole("heading", { name: "Set up LDAP" })).toBeInTheDocument();
    expect(sent("DELETE", "/api/admin/ldap")).toHaveLength(1);
    expect(screen.getByLabelText("Server URL")).toHaveValue("");
    // The mappings stay.
    expect(screen.getByText("cn=admins,ou=groups,dc=example,dc=org")).toBeInTheDocument();
  });

  it("maps a group to a team found by its exact name", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    const add = await screen.findByRole("form", { name: "Map a group to a team" });
    expect(await screen.findByRole("link", { name: "backend" })).toHaveAttribute("href", "/teams/t2");

    await u.type(within(add).getByLabelText("Group DN"), "CN=Devs, OU=Groups,DC=example,DC=org");
    await u.type(within(add).getByLabelText("Team"), "nope");
    await u.click(within(add).getByRole("button", { name: "Add mapping" }));
    expect(await within(add).findByRole("alert")).toHaveTextContent("No team is called nope.");
    expect(sent("POST", "/api/admin/ldap/group-mappings")).toHaveLength(0);

    await u.clear(within(add).getByLabelText("Team"));
    await u.type(within(add).getByLabelText("Team"), "Back");
    await u.selectOptions(within(add).getByLabelText("Team role"), "maintainer");
    await u.click(within(add).getByRole("button", { name: "Add mapping" }));
    expect(await screen.findByText("cn=devs,ou=groups,dc=example,dc=org")).toBeInTheDocument();
    // "back", not "backend", which the prefix search also finds.
    expect(sent("POST", "/api/admin/ldap/group-mappings")).toEqual([
      { group_dn: "CN=Devs, OU=Groups,DC=example,DC=org", team_id: "t1", role: "maintainer" },
    ]);
    expect(within(add).getByLabelText("Group DN")).toHaveValue("");

    await u.type(within(add).getByLabelText("Group DN"), "cn=devs,ou=groups,dc=example,dc=org");
    await u.type(within(add).getByLabelText("Team"), "back");
    await u.click(within(add).getByRole("button", { name: "Add mapping" }));
    expect(await within(add).findByRole("alert")).toHaveTextContent("This group is already mapped to this team.");
  });

  it("removes a mapping after a confirmation", async () => {
    const u = userEvent.setup();
    renderAt("/authentication/ldap");
    await u.click(
      await screen.findByRole("button", { name: "Remove the mapping of cn=admins,ou=groups,dc=example,dc=org to backend" }),
    );
    expect(screen.getByText(/go at each member’s next LDAP sign-in/)).toBeInTheDocument();
    await u.click(screen.getByRole("button", { name: "Remove mapping" }));
    expect(await screen.findByText("No groups are mapped yet.")).toBeInTheDocument();
    expect(sent("DELETE", "/api/admin/ldap/group-mappings/m0")).toHaveLength(1);
  });

  it("shows LDAP's state on the Authentication page", async () => {
    settings = stored({ enabled: false });
    renderAt("/authentication");
    expect(await screen.findByText("ldaps://ldap.example.org")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "LDAP settings" })).toHaveAttribute("href", "/authentication/ldap");
    const card = screen.getByRole("heading", { name: "LDAP" }).closest("section")!;
    expect(within(card).getByText("Disabled")).toBeInTheDocument();
  });
});
