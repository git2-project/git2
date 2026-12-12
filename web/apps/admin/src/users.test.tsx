import type { AdminUser, AdminUserDetail, User } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { NewUserPage } from "./pages/NewUserPage";
import { UserPage } from "./pages/UserPage";
import { UsersPage } from "./pages/UsersPage";

const when = "2026-11-27T10:00:00Z";
let signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };

// Only useAuth is faked; the rest of the kit (Loading, ErrorView, timeAgo) is
// the real one.
vi.mock("@git2/ui", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@git2/ui")>()),
  useAuth: () => ({ user: signedIn }),
}));

function adminUser(over: Partial<AdminUser> = {}): AdminUser {
  return {
    id: "u1",
    email: "bob@example.com",
    username: "bob",
    role: "user",
    is_active: true,
    created_at: when,
    updated_at: when,
    ...over,
  };
}

function detail(over: Partial<AdminUserDetail> = {}): AdminUserDetail {
  return { ...adminUser(), teams: [], ...over };
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

// answer decides the response to each request by method, path and query.
let answer: (method: string, url: URL, body: unknown) => Response;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  signedIn = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    return answer(init?.method ?? "GET", url, body);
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
    ([input, init]) =>
      (init?.method ?? "GET") === method && new URL(String(input), "http://localhost").pathname === path,
  );
}

function bodyOf(call: Parameters<typeof fetch>) {
  return JSON.parse(String(call[1]?.body));
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="users" element={<UsersPage />} />
          <Route path="users/new" element={<NewUserPage />} />
          <Route path="users/:id" element={<UserPage />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

describe("admin layout", () => {
  it("explains Admin to a user without the admin role and calls nothing", async () => {
    signedIn = { ...signedIn, role: "user" };
    renderAt("/users");
    expect(screen.getByRole("heading", { name: "Admin is for administrators" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Dash" })).toHaveAttribute("href", "/");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("says so when the server refuses the role later", async () => {
    answer = () => json({ error: "forbidden" }, 403);
    renderAt("/users");
    expect(await screen.findByRole("alert")).toHaveTextContent("does not have the admin role");
  });
});

describe("users list", () => {
  it("lists users and marks the caller", async () => {
    answer = () =>
      json({
        users: [
          adminUser({ id: "me", username: "root", email: "root@example.com", role: "admin" }),
          adminUser({ is_active: false }),
        ],
      });
    renderAt("/users");

    const rows = await screen.findAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(rows[1]).getByText("you")).toBeInTheDocument();
    expect(within(rows[1]).getByText("admin")).toBeInTheDocument();
    expect(within(rows[2]).getByRole("link", { name: "bob" })).toHaveAttribute("href", "/users/u1");
    expect(within(rows[2]).getByText("Disabled")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  it("sends the filters, and the search once typing pauses", async () => {
    answer = () => json({ users: [] });
    renderAt("/users");
    expect(await screen.findByText("There are no users yet.")).toBeInTheDocument();

    await userEvent.selectOptions(screen.getByLabelText("Role"), "admin");
    await userEvent.selectOptions(screen.getByLabelText("Status"), "disabled");
    await userEvent.type(screen.getByLabelText("Search users"), "bo");

    await waitFor(() => {
      const last = calls("GET", "/api/admin/users").at(-1)!;
      expect(Object.fromEntries(new URL(String(last[0]), "http://localhost").searchParams)).toEqual({
        q: "bo",
        role: "admin",
        active: "false",
      });
    });
    // Typing "b" and "o" made one search, not two.
    const searches = calls("GET", "/api/admin/users").filter(([input]) => String(input).includes("q="));
    expect(searches).toHaveLength(1);
    expect(await screen.findByText("No users match these filters.")).toBeInTheDocument();
  });

  it("loads the next page", async () => {
    answer = (_m, url) =>
      url.searchParams.get("page_token") === "p2"
        ? json({ users: [adminUser({ id: "u2", username: "carol" })] })
        : json({ users: [adminUser()], next_page_token: "p2" });
    renderAt("/users");

    await userEvent.click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "carol" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "bob" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });
});

describe("new user", () => {
  it("creates the account and opens it", async () => {
    answer = (method, url) => {
      if (method === "POST" && url.pathname === "/api/admin/users") return json(adminUser({ id: "u9" }), 201);
      if (url.pathname === "/api/admin/users/u9") return json(detail({ id: "u9" }));
      return json({ error: "not found" }, 404);
    };
    renderAt("/users/new");

    const create = screen.getByRole("button", { name: "Create user" });
    expect(create).toBeDisabled();
    await userEvent.type(screen.getByLabelText("Email"), " bob@example.com ");
    await userEvent.type(screen.getByLabelText("Username"), "bob");
    await userEvent.type(screen.getByLabelText("Initial password"), "correct-horse");
    await userEvent.click(screen.getByRole("radio", { name: /Admin/ }));
    await userEvent.click(create);

    expect(await screen.findByText(/Account created/)).toBeInTheDocument();
    expect(bodyOf(calls("POST", "/api/admin/users")[0])).toEqual({
      email: "bob@example.com",
      username: "bob",
      password: "correct-horse",
      role: "admin",
    });
  });

  it("shows the server's reason", async () => {
    answer = () => json({ error: "username already taken" }, 409);
    renderAt("/users/new");
    await userEvent.type(screen.getByLabelText("Email"), "bob@example.com");
    await userEvent.type(screen.getByLabelText("Username"), "bob");
    await userEvent.type(screen.getByLabelText("Initial password"), "correct-horse");
    await userEvent.click(screen.getByRole("button", { name: "Create user" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Username already taken.");
    expect(screen.getByRole("button", { name: "Create user" })).toBeEnabled();
  });
});

describe("user page", () => {
  it("shows the user's teams and sends only what changed", async () => {
    let current = detail({ teams: [{ team: { id: "t1", name: "devs" }, role: "maintainer" }] });
    answer = (method, _url, body) => {
      if (method === "PATCH") {
        current = { ...current, ...(body as object) };
        return json(adminUser(current));
      }
      return json(current);
    };
    renderAt("/users/u1");

    expect(await screen.findByText("devs")).toBeInTheDocument();
    const save = screen.getByRole("button", { name: "Save changes" });
    expect(save).toBeDisabled();
    await userEvent.selectOptions(screen.getByLabelText("Role"), "admin");
    await userEvent.click(save);

    await waitFor(() => expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled());
    expect(bodyOf(calls("PATCH", "/api/admin/users/u1")[0])).toEqual({ role: "admin" });
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("admin");
    // The teams are not in PATCH's answer; they stay.
    expect(screen.getByText("devs")).toBeInTheDocument();
  });

  it("asks before disabling, then shows the account as disabled", async () => {
    let current = detail();
    answer = (method, _url, body) => {
      if (method === "PATCH") {
        current = { ...current, ...(body as object) };
        return json(adminUser(current));
      }
      return json(current);
    };
    renderAt("/users/u1");

    await userEvent.click(await screen.findByRole("button", { name: "Disable account…" }));
    expect(calls("PATCH", "/api/admin/users/u1")).toHaveLength(0);
    await userEvent.click(screen.getByRole("button", { name: "Disable bob" }));

    expect(await screen.findByRole("heading", { name: "Account disabled" })).toBeInTheDocument();
    expect(bodyOf(calls("PATCH", "/api/admin/users/u1")[0])).toEqual({ is_active: false });

    await userEvent.click(screen.getByRole("button", { name: "Enable account" }));
    expect(await screen.findByRole("button", { name: "Disable account…" })).toBeInTheDocument();
    expect(bodyOf(calls("PATCH", "/api/admin/users/u1")[1])).toEqual({ is_active: true });
  });

  it("does not offer to demote or disable the caller", async () => {
    answer = () => json(detail({ id: "me", username: "root", role: "admin" }));
    renderAt("/users/me");

    expect(await screen.findByLabelText("Role")).toBeDisabled();
    expect(screen.getByText("You cannot disable your own account. Another admin can.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Disable/ })).not.toBeInTheDocument();
  });

  it("shows a 409 as it comes", async () => {
    answer = (method) =>
      method === "PATCH"
        ? json({ error: "the last active admin cannot be demoted or disabled" }, 409)
        : json(detail({ role: "admin" }));
    renderAt("/users/u1");

    await userEvent.selectOptions(await screen.findByLabelText("Role"), "user");
    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The last active admin cannot be demoted or disabled.",
    );
    expect(calls("GET", "/api/admin/users/u1")).toHaveLength(1);
  });

  it("reads the user again after a fault, since part of the change may be saved", async () => {
    answer = (method) =>
      method === "PATCH" ? json({ error: "could not save the change, try again" }, 503) : json(detail());
    renderAt("/users/u1");

    await userEvent.click(await screen.findByRole("button", { name: "Disable account…" }));
    await userEvent.click(screen.getByRole("button", { name: "Disable bob" }));

    await waitFor(() => expect(calls("GET", "/api/admin/users/u1")).toHaveLength(2));
    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong on the server");
  });

  it("says when the user does not exist", async () => {
    answer = () => json({ error: "user not found" }, 404);
    renderAt("/users/nope");
    expect(await screen.findByRole("alert")).toHaveTextContent("This user does not exist.");
  });
});
