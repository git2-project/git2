import type { AdminUser, Team, TeamMember, User } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { NewTeamPage } from "./pages/NewTeamPage";
import { TeamPage } from "./pages/TeamPage";
import { TeamsPage } from "./pages/TeamsPage";

const when = "2026-12-01T10:00:00Z";
const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function json(body: unknown, status = 200) {
  return new Response(body === null ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function user(username: string): AdminUser {
  return { id: `u-${username}`, email: `${username}@example.com`, username, role: "user", is_active: true, created_at: when, updated_at: when };
}

// A small admin-api with teams, members and users, the rules of the real one.
let teams: Team[];
let members: Record<string, TeamMember[]>;
const users = [user("ada"), user("adam"), user("bob")];
const fetchMock = vi.fn<typeof fetch>();

function teamOf(id: string) {
  return teams.find((t) => t.id === id);
}

function api(method: string, url: URL, body: Record<string, string> | undefined): Response {
  const p = url.pathname;
  if (p === "/api/admin/teams" && method === "GET") {
    const q = url.searchParams.get("q") ?? "";
    return json({ teams: teams.filter((t) => t.name.startsWith(q)) });
  }
  if (p === "/api/admin/teams" && method === "POST") {
    if (teams.some((t) => t.name === body?.name)) return json({ error: "team name already taken" }, 409);
    const t: Team = { id: `t-${body?.name}`, name: body!.name, description: body?.description ?? "", member_count: 0, created_at: when, updated_at: when };
    teams.push(t);
    members[t.id] = [];
    return json(t, 201);
  }
  if (p === "/api/admin/users" && method === "GET") {
    const q = url.searchParams.get("q") ?? "";
    return json({ users: users.filter((u) => u.username.startsWith(q)) });
  }
  let m = /^\/api\/admin\/teams\/([^/]+)$/.exec(p);
  if (m) {
    const t = teamOf(m[1]);
    if (!t) return json({ error: "team not found" }, 404);
    if (method === "GET") return json({ ...t, member_count: members[t.id].length });
    if (method === "PATCH") {
      if (body?.name && teams.some((o) => o.name === body.name && o.id !== t.id)) return json({ error: "team name already taken" }, 409);
      Object.assign(t, body);
      return json({ ...t, member_count: members[t.id].length });
    }
    if (method === "DELETE") {
      teams = teams.filter((o) => o.id !== t.id);
      return json(null, 204);
    }
  }
  if ((m = /^\/api\/admin\/teams\/([^/]+)\/members$/.exec(p))) return json({ members: members[m[1]] ?? [] });
  if ((m = /^\/api\/admin\/teams\/([^/]+)\/members\/([^/]+)$/.exec(p))) {
    const list = members[m[1]];
    const u = users.find((x) => x.id === m![2])!;
    const i = list.findIndex((x) => x.user.id === u.id);
    if (method === "PUT") {
      const member: TeamMember = { user: { id: u.id, username: u.username }, role: body!.role as TeamMember["role"], added_at: when, from_ldap: false };
      if (i >= 0) list[i] = member;
      else list.push(member);
      return json(member, i >= 0 ? 200 : 201);
    }
    if (method === "DELETE") {
      list.splice(i, 1);
      return json(null, 204);
    }
  }
  return json({ error: "not found" }, 404);
}

beforeEach(() => {
  teams = [{ id: "t-backend", name: "backend", description: "Payments and billing", member_count: 0, created_at: when, updated_at: when }];
  members = { "t-backend": [{ user: { id: "u-ada", username: "ada" }, role: "member", added_at: when, from_ldap: true }] };
  teams[0].member_count = 1;
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, string>) : undefined;
    return api(init?.method ?? "GET", url, body);
  });
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function calls(method: string, path: string) {
  return fetchMock.mock.calls.filter(
    ([input, init]) => (init?.method ?? "GET") === method && new URL(String(input), "http://localhost").pathname === path,
  );
}

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="teams" element={<TeamsPage />} />
          <Route path="teams/new" element={<NewTeamPage />} />
          <Route path="teams/:id" element={<TeamPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

describe("teams (FR-15)", () => {
  it("lists teams and searches by name prefix", async () => {
    teams.push({ id: "t-web", name: "web", description: "", member_count: 3, created_at: when, updated_at: when });
    renderAt("/teams");
    const row = (await screen.findByRole("link", { name: "backend" })).closest("tr")!;
    expect(within(row).getByText("Payments and billing")).toBeInTheDocument();
    expect(within(row).getByText("1")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Teams" })).toHaveAttribute("aria-current", "page");
    await userEvent.setup().type(screen.getByLabelText("Search teams"), "WE");
    await waitFor(() => expect(screen.queryByRole("link", { name: "backend" })).not.toBeInTheDocument());
    expect(screen.getByRole("link", { name: "web" })).toBeInTheDocument();
    expect(calls("GET", "/api/admin/teams").at(-1)?.[0]).toContain("q=we");
  });

  it("creates a team and opens it", async () => {
    renderAt("/teams/new");
    const u = userEvent.setup();
    await u.type(screen.getByLabelText("Name"), "Platform team");
    await u.click(screen.getByRole("button", { name: "Create team" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("3 to 39 lowercase");
    expect(calls("POST", "/api/admin/teams")).toHaveLength(0);

    await u.clear(screen.getByLabelText("Name"));
    await u.type(screen.getByLabelText("Name"), "backend");
    await u.click(screen.getByRole("button", { name: "Create team" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Team name already taken.");

    await u.clear(screen.getByLabelText("Name"));
    await u.type(screen.getByLabelText("Name"), "platform");
    await u.type(screen.getByLabelText("Description"), "Infra");
    await u.click(screen.getByRole("button", { name: "Create team" }));
    expect(await screen.findByText("Team created. Add its members below.")).toBeInTheDocument();
    expect(screen.getByTestId("where").textContent).toBe("/teams/t-platform");
  });

  it("renames a team, sending only what changed", async () => {
    renderAt("/teams/t-backend");
    const u = userEvent.setup();
    const name = await screen.findByLabelText("Name");
    await u.clear(name);
    await u.type(name, "payments");
    await u.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("payments"));
    expect(JSON.parse(String(calls("PATCH", "/api/admin/teams/t-backend")[0][1]?.body))).toEqual({ name: "payments" });
  });

  it("adds a member by exact username, and says when there is none", async () => {
    renderAt("/teams/t-backend");
    const u = userEvent.setup();
    const box = await screen.findByLabelText("Username to add");
    await u.type(box, "ad");
    await u.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("No user is called ad.");

    await u.clear(box);
    await u.type(box, "Bob");
    await u.selectOptions(screen.getByLabelText("Team role for the new member"), "maintainer");
    await u.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByRole("link", { name: "bob" })).toHaveAttribute("href", "/users/u-bob");
    expect(JSON.parse(String(calls("PUT", "/api/admin/teams/t-backend/members/u-bob")[0][1]?.body))).toEqual({ role: "maintainer" });
    await waitFor(() => expect(screen.getByText(/2 members/)).toBeInTheDocument());
  });

  it("changes a member's role and removes a member after asking, warning about LDAP", async () => {
    renderAt("/teams/t-backend");
    const u = userEvent.setup();
    const ldap = await screen.findByText("LDAP");
    expect(ldap).toHaveAttribute("title", expect.stringContaining("comes back at the user's next LDAP sign-in"));

    await u.selectOptions(screen.getByLabelText("Team role of ada"), "maintainer");
    await waitFor(() => expect(calls("PUT", "/api/admin/teams/t-backend/members/u-ada")).toHaveLength(1));
    await waitFor(() => expect(screen.queryByText("LDAP")).not.toBeInTheDocument());

    members["t-backend"][0].from_ldap = true; // as if synced again
    await u.click(screen.getByRole("button", { name: "Remove…" }));
    expect(calls("DELETE", "/api/admin/teams/t-backend/members/u-ada")).toHaveLength(0);
    await u.click(screen.getByRole("button", { name: "Remove ada" }));
    await waitFor(() => expect(screen.getByText("No members yet.")).toBeInTheDocument());
  });

  it("deletes a team after asking", async () => {
    renderAt("/teams/t-backend");
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Delete team…" }));
    expect(screen.getByText(/Repositories shared with the team are no longer shared/)).toBeInTheDocument();
    await u.click(screen.getByRole("button", { name: "Delete backend" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/teams"));
    expect(teams).toHaveLength(0);
  });

  it("says so for a team that does not exist", async () => {
    renderAt("/teams/t-nope");
    expect(await screen.findByText("This team does not exist.")).toBeInTheDocument();
  });
});
