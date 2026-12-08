import type { PersonalAccessToken, SSHKey } from "@git2/api";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Navigate, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SettingsLayout } from "./pages/settings/SettingsLayout";
import { SSHKeysPage } from "./pages/settings/SSHKeysPage";
import { expiresAtFor, TokensPage } from "./pages/settings/TokensPage";

vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: { username: "ada" } }) }));

const DAY = 86_400_000;
const iso = (offset: number) => new Date(Date.now() + offset).toISOString();

const laptop: PersonalAccessToken = {
  id: "t1",
  name: "laptop",
  scopes: ["read", "write"],
  token_prefix: "git2_pat_AbCd",
  created_at: iso(-3 * DAY),
  last_used_at: iso(-2 * 3_600_000),
  expires_at: null,
};
const ci: PersonalAccessToken = {
  id: "t2",
  name: "ci",
  scopes: ["read"],
  token_prefix: "git2_pat_WxYz",
  created_at: iso(-40 * DAY),
  last_used_at: null,
  expires_at: iso(-2 * DAY),
};
const value = "git2_pat_" + "Q".repeat(40);

const workKey: SSHKey = {
  id: "k1",
  title: "ada@work",
  key_type: "ssh-ed25519",
  public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA",
  fingerprint: "SHA256:" + "f".repeat(43),
  created_at: iso(-5 * DAY),
  last_used_at: null,
};

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

// answer decides the response to each request by method and path.
let answer: (method: string, path: string, body: unknown) => Response;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    return answer(init?.method ?? "GET", url.pathname, body);
  });
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem(
    "git2.tokens",
    JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }),
  );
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

function bodyOf(method: string, path: string) {
  const [[, init]] = calls(method, path);
  return JSON.parse(String(init?.body));
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route path="settings" element={<SettingsLayout />}>
          <Route index element={<Navigate to="tokens" replace />} />
          <Route path="tokens" element={<TokensPage />} />
          <Route path="keys" element={<SSHKeysPage />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

function row(name: string) {
  const list = screen.getByRole("list");
  const item = within(list)
    .getAllByRole("listitem")
    .find((li) => within(li).queryByText(name, { selector: "strong" }));
  if (!item) throw new Error(`no row ${name}`);
  return item;
}

describe("settings", () => {
  it("opens on the access tokens tab", async () => {
    answer = () => json({ tokens: [] });
    renderAt("/settings");

    expect(await screen.findByText("You have no access tokens.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Access tokens" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "SSH keys" })).toHaveAttribute("href", "/settings/keys");
  });
});

describe("access tokens", () => {
  it("lists tokens with scope, prefix, use and expiry", async () => {
    answer = () => json({ tokens: [laptop, ci] });
    renderAt("/settings/tokens");

    const first = await screen.findByText("laptop");
    const lap = row("laptop");
    expect(first).toBeInTheDocument();
    expect(lap).toHaveTextContent("Read and write");
    expect(lap).toHaveTextContent("git2_pat_AbCd…");
    expect(lap).toHaveTextContent("Created 3 days ago");
    expect(lap).toHaveTextContent("Last used 2 hours ago");
    expect(lap).toHaveTextContent("No expiry");
    expect(within(lap).queryByText("Expired")).not.toBeInTheDocument();

    const old = row("ci");
    expect(old).toHaveTextContent("Read only");
    expect(old).toHaveTextContent("Never used");
    expect(within(old).getByText("Expired")).toBeInTheDocument();
    expect(old).toHaveTextContent("Expired 2 days ago");
    // How to use a token with Git, with the git2 username.
    expect(screen.getByText(/For Git, give your git2 username/)).toHaveTextContent("ada");
  });

  it("creates a token and shows its value once", async () => {
    const made: PersonalAccessToken = { ...laptop, id: "t9", name: "deploy", scopes: ["read", "write"] };
    answer = (method) =>
      method === "POST" ? json(made, 201, { "X-Personal-Access-Token": value }) : json({ tokens: [ci] });
    renderAt("/settings/tokens");
    await screen.findByText("ci");

    await userEvent.click(screen.getByRole("button", { name: "New token" }));
    expect(screen.getByRole("form", { name: "New access token" })).toBeInTheDocument();
    const create = screen.getByRole("button", { name: "Create token" });
    expect(create).toBeDisabled();
    await userEvent.type(screen.getByLabelText("Name"), "  deploy ");
    await userEvent.click(screen.getByRole("radio", { name: /Read and write/ }));
    await userEvent.selectOptions(screen.getByLabelText("Expires"), "90");
    const before = Date.now();
    await userEvent.click(create);

    const shown = await screen.findByLabelText("New token");
    expect(shown).toHaveTextContent(value);
    expect(screen.getByText(/cannot show this token again/)).toBeInTheDocument();
    expect(screen.getByText(/When Git asks, the username is/)).toHaveTextContent("ada");

    const body = bodyOf("POST", "/api/auth/tokens");
    expect(body).toMatchObject({ name: "deploy", scopes: ["write"] });
    const expires = new Date(body.expires_at).getTime();
    expect(expires).toBeGreaterThanOrEqual(before + 90 * DAY);
    expect(expires).toBeLessThan(Date.now() + 90 * DAY + 1000);

    // The new token tops the list; the form is gone.
    const names = within(screen.getByRole("list"))
      .getAllByRole("listitem")
      .map((li) => li.querySelector("strong")?.textContent);
    expect(names).toEqual(["deploy", "ci"]);
    expect(screen.queryByRole("form", { name: "New access token" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByText(value)).not.toBeInTheDocument();
  });

  it("leaves expires_at out for no expiry, and needs a date for a custom one", async () => {
    answer = (method) =>
      method === "POST" ? json(laptop, 201, { "X-Personal-Access-Token": value }) : json({ tokens: [] });
    renderAt("/settings/tokens");
    await screen.findByText("You have no access tokens.");

    await userEvent.click(screen.getByRole("button", { name: "New token" }));
    await userEvent.type(screen.getByLabelText("Name"), "laptop");
    await userEvent.selectOptions(screen.getByLabelText("Expires"), "custom");
    expect(screen.getByRole("button", { name: "Create token" })).toBeDisabled();
    expect(screen.getByLabelText("Expiry date")).toBeInTheDocument();

    await userEvent.selectOptions(screen.getByLabelText("Expires"), "never");
    expect(screen.getByText(/works until you revoke it/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Create token" }));

    await screen.findByLabelText("New token");
    expect(bodyOf("POST", "/api/auth/tokens")).toEqual({ name: "laptop", scopes: ["read"] });
  });

  it("shows auth-svc's 409 and keeps the form", async () => {
    answer = (method) =>
      method === "POST"
        ? json({ error: "you already have a token with this name" }, 409)
        : json({ tokens: [laptop] });
    renderAt("/settings/tokens");
    await screen.findByText("laptop");

    await userEvent.click(screen.getByRole("button", { name: "New token" }));
    await userEvent.type(screen.getByLabelText("Name"), "laptop");
    await userEvent.click(screen.getByRole("button", { name: "Create token" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("You already have a token with this name.");
    expect(screen.getByRole("button", { name: "Create token" })).toBeEnabled();
    expect(screen.queryByLabelText("New token", { selector: "code" })).not.toBeInTheDocument();
  });

  it("asks before revoking, and removes the row", async () => {
    answer = (method) => (method === "DELETE" ? new Response(null, { status: 204 }) : json({ tokens: [laptop, ci] }));
    renderAt("/settings/tokens");
    await screen.findByText("laptop");

    await userEvent.click(screen.getByRole("button", { name: "Revoke laptop" }));
    expect(screen.getByText(/stops working at once/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(calls("DELETE", "/api/auth/tokens/t1")).toHaveLength(0);

    await userEvent.click(screen.getByRole("button", { name: "Revoke laptop" }));
    await userEvent.click(within(row("laptop")).getByRole("button", { name: "Revoke" }));

    expect(await screen.findByText("ci")).toBeInTheDocument();
    expect(screen.queryByText("laptop")).not.toBeInTheDocument();
    expect(calls("DELETE", "/api/auth/tokens/t1")).toHaveLength(1);
  });

  it("explains a token that is already gone", async () => {
    answer = (method) =>
      method === "DELETE" ? json({ error: "token not found" }, 404) : json({ tokens: [laptop] });
    renderAt("/settings/tokens");
    await screen.findByText("laptop");

    await userEvent.click(screen.getByRole("button", { name: "Revoke laptop" }));
    await userEvent.click(within(row("laptop")).getByRole("button", { name: "Revoke" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("This token no longer exists. Reload the page.");
  });

  it("does not show a server fault's text", async () => {
    answer = () => json({ error: "pq: connection refused" }, 503);
    renderAt("/settings/tokens");
    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong on the server.");
  });
});

describe("expiresAtFor", () => {
  it("counts days from now, ends a chosen day in the local zone, or gives nothing", () => {
    const now = Date.UTC(2026, 11, 8, 12, 0, 0);
    expect(expiresAtFor("30", "", now)).toBe(new Date(now + 30 * DAY).toISOString());
    expect(expiresAtFor("never", "", now)).toBeUndefined();
    expect(expiresAtFor("custom", "2027-01-15", now)).toBe(new Date(2027, 0, 15, 23, 59, 59).toISOString());
  });
});

describe("SSH keys", () => {
  it("lists keys with type and fingerprint", async () => {
    answer = () => json({ keys: [workKey] });
    renderAt("/settings/keys");

    await screen.findByText("ada@work");
    const k = row("ada@work");
    expect(k).toHaveTextContent("ssh-ed25519");
    expect(k).toHaveTextContent(workKey.fingerprint);
    expect(k).toHaveTextContent("Added 5 days ago");
    expect(k).not.toHaveTextContent("Last used");
    expect(screen.getByText(/does not serve Git over SSH yet/)).toBeInTheDocument();
  });

  it("adds a key, leaving an empty title out", async () => {
    const added: SSHKey = { ...workKey, id: "k2", title: "ada@laptop" };
    answer = (method) => (method === "POST" ? json(added, 201) : json({ keys: [workKey] }));
    renderAt("/settings/keys");
    await screen.findByText("ada@work");

    await userEvent.click(screen.getByRole("button", { name: "Add key" }));
    const submit = within(screen.getByRole("form", { name: "Add SSH key" })).getByRole("button", { name: "Add key" });
    expect(submit).toBeDisabled();
    await userEvent.type(screen.getByLabelText("Public key"), "  ssh-ed25519 AAAAC3Nza ada@laptop\n");
    await userEvent.click(submit);

    expect(await screen.findByText("ada@laptop")).toBeInTheDocument();
    expect(bodyOf("POST", "/api/auth/ssh-keys")).toEqual({ key: "ssh-ed25519 AAAAC3Nza ada@laptop" });
    expect(screen.queryByRole("form", { name: "Add SSH key" })).not.toBeInTheDocument();
  });

  it("sends a title when one is given", async () => {
    answer = (method) => (method === "POST" ? json(workKey, 201) : json({ keys: [] }));
    renderAt("/settings/keys");
    await screen.findByText("You have no SSH keys.");

    await userEvent.click(screen.getByRole("button", { name: "Add key" }));
    await userEvent.type(screen.getByLabelText("Public key"), "ssh-ed25519 AAAAC3Nza");
    await userEvent.type(screen.getByLabelText(/Title/), " work ");
    const form = screen.getByRole("form", { name: "Add SSH key" });
    await userEvent.click(within(form).getByRole("button", { name: "Add key" }));

    await screen.findByText("ada@work");
    expect(bodyOf("POST", "/api/auth/ssh-keys")).toEqual({ key: "ssh-ed25519 AAAAC3Nza", title: "work" });
  });

  it("shows the 400 and 409 messages as they come", async () => {
    answer = (method, _path, body) => {
      if (method !== "POST") return json({ keys: [] });
      return (body as { key: string }).key.startsWith("-----")
        ? json({ error: "this is a private key: paste the public key (the .pub file) instead" }, 400)
        : json({ error: "this key is already in use" }, 409);
    };
    renderAt("/settings/keys");
    await screen.findByText("You have no SSH keys.");

    await userEvent.click(screen.getByRole("button", { name: "Add key" }));
    const key = screen.getByLabelText("Public key");
    const submit = within(screen.getByRole("form", { name: "Add SSH key" })).getByRole("button", { name: "Add key" });
    await userEvent.type(key, "-----BEGIN OPENSSH PRIVATE KEY-----");
    await userEvent.click(submit);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This is a private key: paste the public key (the .pub file) instead.",
    );

    await userEvent.clear(key);
    await userEvent.type(key, "ssh-ed25519 AAAAC3Nza");
    await userEvent.click(submit);
    expect(await screen.findByRole("alert")).toHaveTextContent("This key is already in use.");
    expect(submit).toBeEnabled();
  });

  it("asks before deleting a key", async () => {
    answer = (method) => (method === "DELETE" ? new Response(null, { status: 204 }) : json({ keys: [workKey] }));
    renderAt("/settings/keys");
    await screen.findByText("ada@work");

    await userEvent.click(screen.getByRole("button", { name: "Delete ada@work" }));
    await userEvent.click(within(row("ada@work")).getByRole("button", { name: "Delete" }));

    expect(await screen.findByText("You have no SSH keys.")).toBeInTheDocument();
    expect(calls("DELETE", "/api/auth/ssh-keys/k1")).toHaveLength(1);
  });
});
