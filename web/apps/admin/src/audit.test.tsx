import type { AuditEntry, User } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { AuditLogPage, detailLines } from "./pages/AuditLogPage";
import { UserPage } from "./pages/UserPage";

const when = "2026-12-11T10:00:00Z";
const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };

vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function entry(over: Partial<AuditEntry>): AuditEntry {
  return {
    id: "1",
    at: when,
    actor_id: "me",
    actor_username: "root",
    action: "user.create",
    object_type: "user",
    object_id: "u1",
    object_name: "bob",
    details: {},
    request_id: "",
    client_ip: "",
    ...over,
  };
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

let answer: (url: URL) => Response;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  answer = () => json({ entries: [] });
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input) => answer(new URL(String(input), "http://localhost")));
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function auditCalls(): URLSearchParams[] {
  return fetchMock.mock.calls
    .map(([input]) => new URL(String(input), "http://localhost"))
    .filter((u) => u.pathname === "/api/admin/audit-log")
    .map((u) => u.searchParams);
}

function Where() {
  const l = useLocation();
  return <p data-testid="where">{l.pathname + l.search}</p>;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="audit-log" element={<AuditLogPage />} />
          <Route path="users/:id" element={<UserPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

describe("audit log page (FR-68)", () => {
  it("lists the entries, newest first, readable", async () => {
    answer = () =>
      json({
        entries: [
          entry({
            id: "4",
            action: "oidc_provider.update",
            object_type: "oidc_provider",
            object_id: "p1",
            object_name: "company",
            details: { client_secret: "changed", enabled: { from: true, to: false } },
            client_ip: "192.0.2.7",
            request_id: "req-9",
          }),
          entry({
            id: "3",
            action: "team.member_put",
            object_type: "team",
            object_id: "t1",
            object_name: "backend",
            details: { user_id: "u1", username: "bob", role: "maintainer", added: true },
          }),
          entry({ id: "2", action: "user.update", details: { role: { from: "user", to: "admin" } } }),
          entry({ id: "1", action: "setup.first_admin", actor_id: null, actor_username: "", object_name: "root", object_id: "me" }),
        ],
      });
    renderAt("/audit-log");
    const rows = await screen.findAllByRole("row");
    expect(rows).toHaveLength(5);
    const [provider, member, update, setup] = rows.slice(1);
    expect(within(provider).getByText("Changed sign-in provider")).toBeInTheDocument();
    expect(within(provider).getByText("client secret changed")).toBeInTheDocument();
    expect(within(provider).getByText("enabled: yes → no")).toBeInTheDocument();
    expect(within(provider).getByText(/from 192\.0\.2\.7 · request req-9/)).toBeInTheDocument();
    expect(within(member).getByText("added bob as maintainer")).toBeInTheDocument();
    expect(within(update).getByText("role: user → admin")).toBeInTheDocument();
    expect(within(update).getByRole("link", { name: "bob" })).toHaveAttribute("href", "/users/u1");
    expect(within(update).getByRole("link", { name: "root" })).toHaveAttribute("href", "/users/me");
    expect(within(setup).getByText("system")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Audit log" })).toHaveAttribute("aria-current", "page");
  });

  it("filters by kind of action, actor and dates, in the address", async () => {
    renderAt("/audit-log");
    const user = userEvent.setup();
    await waitFor(() => expect(auditCalls()).toHaveLength(1));

    await user.selectOptions(screen.getByLabelText("Action"), "Teams");
    await waitFor(() => expect(auditCalls().at(-1)?.get("action")).toBe("team."));

    await user.type(screen.getByLabelText("Actor"), "ada");
    await waitFor(() => expect(auditCalls().at(-1)?.get("actor")).toBe("ada"));
    // One search for the whole name, not one per key.
    expect(auditCalls().filter((p) => p.get("actor") !== null)).toHaveLength(1);

    await user.type(screen.getByLabelText("From"), "2026-12-01");
    await user.type(screen.getByLabelText("To"), "2026-12-10");
    await waitFor(() => expect(auditCalls().at(-1)?.get("to")).not.toBeNull());
    const last = auditCalls().at(-1)!;
    expect(last.get("from")).toBe(new Date(2026, 11, 1).toISOString());
    // "To" includes that whole day.
    expect(last.get("to")).toBe(new Date(2026, 11, 11).toISOString());
    expect(screen.getByTestId("where").textContent).toBe(
      "/audit-log?action=team.&actor=ada&from=2026-12-01&to=2026-12-10",
    );
  });

  // #101 review: the actor filter lands 250 ms late and must not undo a
  // filter picked meanwhile. The actor is lowercased (usernames are).
  it("keeps a filter picked while the actor search waits", async () => {
    renderAt("/audit-log");
    const user = userEvent.setup();
    await waitFor(() => expect(auditCalls()).toHaveLength(1));
    await user.type(screen.getByLabelText("Actor"), "Ada");
    await user.selectOptions(screen.getByLabelText("Action"), "Teams");
    await waitFor(() => expect(auditCalls().at(-1)?.get("actor")).toBe("ada"));
    expect(auditCalls().at(-1)?.get("action")).toBe("team.");
    expect(screen.getByTestId("where").textContent).toBe("/audit-log?action=team.&actor=ada");
    expect(screen.getByLabelText("Actor")).toHaveAttribute("placeholder", "Exact username of the actor");
  });

  it("narrows to one object from a link, and shows all again", async () => {
    answer = (u) =>
      json({ entries: u.searchParams.get("object_id") ? [entry({ action: "user.disable", object_name: "bob" })] : [] });
    renderAt("/audit-log?object_type=user&object_id=u1");
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Only actions on user bob (team memberships are actions on the team, so they are not listed here).",
    );
    expect(auditCalls()[0].get("object_type")).toBe("user");
    await userEvent.setup().click(screen.getByRole("button", { name: "Show all" }));
    await waitFor(() => expect(auditCalls().at(-1)?.get("object_id")).toBeNull());
    expect(await screen.findByText("Nothing has been recorded yet.")).toBeInTheDocument();
  });

  it("loads more a page at a time", async () => {
    answer = (u) =>
      u.searchParams.get("page_token") === "p2"
        ? json({ entries: [entry({ id: "1", object_name: "old" })] })
        : json({ entries: [entry({ id: "2", object_name: "new" })], next_page_token: "p2" });
    renderAt("/audit-log");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "old" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "new" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  it("says when nothing matches, and why a 403 is a 403", async () => {
    renderAt("/audit-log?action=user.");
    expect(await screen.findByText("No entries match these filters.")).toBeInTheDocument();

    answer = () => json({ error: "your role does not allow this" }, 403);
    renderAt("/audit-log");
    expect(await screen.findByText(/does not have the admin role/)).toBeInTheDocument();
  });

  it("is linked from a user's page", async () => {
    answer = (u) =>
      u.pathname === "/api/admin/users/u1"
        ? json({ id: "u1", email: "ada@example.com", username: "ada", role: "admin", is_active: true, created_at: when, updated_at: when, teams: [] })
        : json({ entries: [] });
    renderAt("/users/u1");
    expect(await screen.findByRole("link", { name: "Changes to this account" })).toHaveAttribute(
      "href",
      "/audit-log?object_type=user&object_id=u1",
    );
    expect(screen.getByRole("link", { name: "Actions by ada" })).toHaveAttribute("href", "/audit-log?actor=ada");
  });
});

describe("detailLines", () => {
  it("reads every kind of detail", () => {
    expect(detailLines(entry({ action: "team.member_put", details: { username: "bob", role: "member", added: false } }))).toEqual([
      "bob is now member",
    ]);
    expect(detailLines(entry({ action: "team.member_remove", details: { user_id: "u1", username: "bob" } }))).toEqual(["removed bob"]);
    expect(
      detailLines(
        entry({
          action: "team.member_put",
          details: { username: "bob", role: { from: "member", to: "maintainer" }, added: false, taken_over_from_ldap: true },
        }),
      ),
    ).toEqual(["bob is now maintainer (was member)", "taken over from the LDAP sync"]);
    expect(
      detailLines(entry({ action: "team.update", details: { description: { from: "", to: "Payments" }, name: { from: "a", to: "b" } } })),
    ).toEqual(["description: (empty) → Payments", "name: a → b"]);
    expect(detailLines(entry({ action: "user.disable", details: { sessions_ended: false } }))).toEqual([
      "sessions not ended yet; disable again to finish",
    ]);
    expect(detailLines(entry({ action: "user.create", details: { email: "bob@example.com", role: "user" } }))).toEqual([
      "email: bob@example.com",
      "role: user",
    ]);
  });
});
