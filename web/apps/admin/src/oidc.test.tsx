import type { OidcProvider, User } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { AuthenticationPage } from "./pages/auth/AuthenticationPage";
import { NewOidcProviderPage } from "./pages/auth/NewOidcProviderPage";
import { OidcProviderPage } from "./pages/auth/OidcProviderPage";

const when = "2026-12-01T10:00:00Z";
const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: when };
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function json(body: unknown, status = 200) {
  return new Response(body === null ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function provider(over: Partial<OidcProvider> = {}): OidcProvider {
  return {
    id: "p1",
    slug: "company",
    display_name: "Company SSO",
    issuer: "https://login.example.com",
    client_id: "git2",
    has_client_secret: true,
    enabled: true,
    redirect_uri: "https://git.example.com/api/auth/oidc/company/callback",
    created_at: when,
    updated_at: when,
    ...over,
  };
}

let providers: OidcProvider[];
let answer: ((method: string, path: string, body: Record<string, unknown> | undefined) => Response | null) | null;
const fetchMock = vi.fn<typeof fetch>();

function api(method: string, path: string, body: Record<string, unknown> | undefined): Response {
  const special = answer?.(method, path, body);
  if (special) return special;
  if (path === "/api/admin/oidc-providers" && method === "GET") return json({ providers });
  if (path === "/api/admin/oidc-providers" && method === "POST") {
    const p = provider({
      id: `p-${String(body!.slug)}`,
      slug: String(body!.slug),
      display_name: String(body!.display_name),
      issuer: String(body!.issuer),
      client_id: String(body!.client_id),
      enabled: body!.enabled !== false,
      redirect_uri: `https://git.example.com/api/auth/oidc/${String(body!.slug)}/callback`,
    });
    providers.push(p);
    return json(p, 201);
  }
  const m = /^\/api\/admin\/oidc-providers\/([^/]+)$/.exec(path);
  if (m) {
    const p = providers.find((x) => x.id === m[1]);
    if (!p) return json({ error: "provider not found" }, 404);
    if (method === "GET") return json(p);
    if (method === "PATCH") {
      // The secret is write-only: it never comes back.
      const rest = { ...body! };
      delete rest.client_secret;
      Object.assign(p, rest, { updated_at: new Date().toISOString() });
      return json(p);
    }
    if (method === "DELETE") {
      providers = providers.filter((x) => x.id !== p.id);
      return json(null, 204);
    }
  }
  return json({ error: "not found" }, 404);
}

beforeEach(() => {
  providers = [provider(), provider({ id: "p2", slug: "okta", display_name: "Okta", enabled: false })];
  answer = null;
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    return api(init?.method ?? "GET", url.pathname, body);
  });
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function patches() {
  return fetchMock.mock.calls.filter(([, init]) => init?.method === "PATCH").map(([, init]) => JSON.parse(String(init?.body)));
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
          <Route path="authentication/oidc/new" element={<NewOidcProviderPage />} />
          <Route path="authentication/oidc/:id" element={<OidcProviderPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

async function fillNew(over: Partial<Record<string, string>> = {}) {
  const u = userEvent.setup();
  const v = { name: "Keycloak", slug: "keycloak", issuer: "https://kc.example.com/realms/acme", client: "git2", secret: "s3cret", ...over };
  await u.type(await screen.findByLabelText("Button name"), v.name);
  await u.type(screen.getByLabelText("Short name"), v.slug);
  await u.type(screen.getByLabelText("Issuer URL"), v.issuer);
  await u.type(screen.getByLabelText("Client ID"), v.client);
  await u.type(screen.getByLabelText("Client secret"), v.secret);
  await u.click(screen.getByRole("button", { name: "Add provider" }));
}

describe("OIDC providers in Admin (FR-21, UC-05)", () => {
  it("lists providers with their status, and says providers must verify emails", async () => {
    renderAt("/authentication");
    const row = (await screen.findByRole("link", { name: "Okta" })).closest("tr")!;
    expect(within(row).getByText("Disabled")).toBeInTheDocument();
    expect(screen.getByText("Add only providers that verify email addresses.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Authentication" })).toHaveAttribute("aria-current", "page");
  });

  it("adds a provider and shows the redirect URI to register", async () => {
    renderAt("/authentication/oidc/new");
    await fillNew();
    expect(await screen.findByText(/Provider added. Register the redirect URI/)).toBeInTheDocument();
    expect(screen.getByTestId("where").textContent).toBe("/authentication/oidc/p-keycloak");
    const uri = screen.getByLabelText("Redirect URI");
    expect(uri).toHaveValue("https://git.example.com/api/auth/oidc/keycloak/callback");
    expect(uri).toHaveAttribute("readonly");
    // user-event puts a clipboard of its own on navigator.
    await userEvent.setup().click(screen.getByRole("button", { name: "Copy" }));
    expect(await navigator.clipboard.readText()).toBe("https://git.example.com/api/auth/oidc/keycloak/callback");
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  it("shows why a provider was not added", async () => {
    renderAt("/authentication/oidc/new");
    await fillNew({ slug: "Key Cloak" });
    expect(await screen.findByRole("alert")).toHaveTextContent("short name must be 3 to 39");
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  });

  it("passes the discovery check's reason on, and explains when OIDC is off", async () => {
    answer = (method) => (method === "POST" ? json({ error: "the issuer did not answer with a discovery document" }, 400) : null);
    renderAt("/authentication/oidc/new");
    await fillNew();
    expect(await screen.findByRole("alert")).toHaveTextContent("The issuer did not answer with a discovery document.");

    answer = (method) => (method === "POST" ? json({ error: "OIDC needs GIT2_SECRET_KEY and GIT2_EXTERNAL_URL" }, 503) : null);
    await userEvent.setup().click(screen.getByRole("button", { name: "Add provider" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("the operator has to set GIT2_SECRET_KEY and GIT2_EXTERNAL_URL");
  });

  it("changes only what changed, and the secret only when one is typed", async () => {
    renderAt("/authentication/oidc/p1");
    const u = userEvent.setup();
    const name = await screen.findByLabelText("Button name");
    expect(screen.getByLabelText("New client secret")).toHaveAttribute("placeholder", "Leave empty to keep the stored one");
    await u.clear(name);
    await u.type(name, "Acme SSO");
    await u.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Acme SSO"));
    await u.type(screen.getByLabelText("New client secret"), "rotated");
    await u.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(patches()).toHaveLength(2));
    expect(patches()).toEqual([{ display_name: "Acme SSO" }, { client_secret: "rotated" }]);
  });

  it("shows the 409 for an issuer change while accounts are linked", async () => {
    answer = (method) =>
      method === "PATCH" ? json({ error: "issuer and client ID cannot change while accounts are linked to this provider" }, 409) : null;
    renderAt("/authentication/oidc/p1");
    const u = userEvent.setup();
    const issuer = await screen.findByLabelText("Issuer URL");
    await u.clear(issuer);
    await u.type(issuer, "https://other.example.com");
    await u.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Issuer and client ID cannot change while accounts are linked");
  });

  it("disables, enables and deletes a provider", async () => {
    renderAt("/authentication/oidc/p1");
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Disable provider" }));
    expect(await screen.findByRole("button", { name: "Enable provider" })).toBeInTheDocument();
    expect(patches()).toEqual([{ enabled: false }]);

    await u.click(screen.getByRole("button", { name: "Delete provider…" }));
    expect(screen.getByText(/lose their link to it/)).toBeInTheDocument();
    await u.click(screen.getByRole("button", { name: "Delete Company SSO" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/authentication"));
    expect(providers.map((p) => p.id)).toEqual(["p2"]);
  });

  it("says so for a provider that does not exist", async () => {
    renderAt("/authentication/oidc/nope");
    expect(await screen.findByText("This sign-in provider does not exist.")).toBeInTheDocument();
  });
});
