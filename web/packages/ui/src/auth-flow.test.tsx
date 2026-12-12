import { act, render, screen } from "@testing-library/react";
import { StrictMode } from "react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthProvider } from "./AuthProvider";
import { RegisterPage } from "./RegisterPage";
import { RequireAuth } from "./RequireAuth";
import { SignInCallbackPage, pathInApp } from "./SignInCallbackPage";
import { SignInPage } from "./SignInPage";

const user = { id: "u1", email: "ada@git2.dev", username: "ada", created_at: "2026-10-29T00:00:00Z" };

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

const fetchMock = vi.fn<typeof fetch>();
// The sign-in page lists the OIDC providers as it opens. That request is
// answered here, apart from fetchMock, so each test's queued answers go to
// the requests it is about.
let providersAnswer: () => Response;

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  providersAnswer = () => json(200, { providers: [] });
  vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) =>
    String(input) === "/api/auth/oidc/providers" ? Promise.resolve(providersAnswer()) : fetchMock(input, init),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const intro = { eyebrow: "e", headline: "h", highlight: "x", text: "t", features: [] };

function renderApp(initialPath: string, basename?: string, strict = false) {
  const app = (
    <MemoryRouter
      initialEntries={[(basename ?? "") + initialPath]}
      basename={basename}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <AuthProvider>
        <Routes>
          <Route path="/sign-in" element={<SignInPage plane="Dash" intro={intro} otherPlane={{ label: "Admin", href: "/admin/" }} registerPath="/register" />} />
          <Route path="/sign-in/callback" element={<SignInCallbackPage />} />
          <Route path="/register" element={<RegisterPage plane="Dash" intro={intro} />} />
          <Route element={<RequireAuth />}>
            <Route path="/" element={<p>home page</p>} />
            <Route path="/repos" element={<p>repos page</p>} />
          </Route>
        </Routes>
      </AuthProvider>
    </MemoryRouter>
  );
  // strict runs effects twice, as the apps do in development.
  return render(strict ? <StrictMode>{app}</StrictMode> : app);
}

async function fillAndSubmit(email: string, password: string) {
  const u = userEvent.setup();
  await u.type(screen.getByLabelText("Email"), email);
  await u.type(screen.getByLabelText("Password"), password);
  await u.click(screen.getByRole("button", { name: "Sign in" }));
}

describe("sign-in flow", () => {
  it("sends a signed-out visitor to the sign-in page", () => {
    renderApp("/repos");
    expect(screen.getByRole("heading", { name: "Sign in to git2 Dash" })).toBeInTheDocument();
    expect(screen.queryByText(/session has expired/)).not.toBeInTheDocument();
  });

  it("shows a clear message for wrong credentials", async () => {
    fetchMock.mockResolvedValueOnce(json(401, { error: "invalid credentials" }));
    renderApp("/sign-in");

    await fillAndSubmit("ada@git2.dev", "wrong-password");

    expect(await screen.findByRole("alert")).toHaveTextContent("Incorrect email or password.");
  });

  it("shows a disabled-account message on 403", async () => {
    fetchMock.mockResolvedValueOnce(json(403, { error: "account is disabled" }));
    renderApp("/sign-in");

    await fillAndSubmit("ada@git2.dev", "secret123");

    expect(await screen.findByRole("alert")).toHaveTextContent("This account is disabled");
  });

  it("signs in and returns to the page the user asked for", async () => {
    fetchMock.mockResolvedValueOnce(
      json(200, { message: "login successful", user }, {
        "X-Access-Token": "a1",
        "X-Refresh-Token": "r1",
        "X-Access-Expires-In": "900",
      }),
    );
    renderApp("/repos");

    await fillAndSubmit("ada@git2.dev", "secret123");

    expect(await screen.findByText("repos page")).toBeInTheDocument();
  });

  it("restores a stored session without asking to sign in again", async () => {
    localStorage.setItem(
      "git2.tokens",
      JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }),
    );
    fetchMock.mockResolvedValueOnce(json(200, user));
    renderApp("/");

    expect(await screen.findByText("home page")).toBeInTheDocument();
  });

  it("keeps the session and offers a retry when the server is down", async () => {
    localStorage.setItem(
      "git2.tokens",
      JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }),
    );
    fetchMock.mockResolvedValueOnce(json(503, { error: "service unavailable" }));
    renderApp("/");

    expect(await screen.findByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(localStorage.getItem("git2.tokens")).not.toBeNull();
  });

  it("explains that the session expired when the server rejects it", async () => {
    localStorage.setItem(
      "git2.tokens",
      JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: 0 }),
    );
    fetchMock
      .mockResolvedValueOnce(json(401, { error: "token expired" }))
      .mockResolvedValueOnce(json(401, { error: "invalid or expired refresh token" }));
    renderApp("/repos");

    expect(await screen.findByRole("status")).toHaveTextContent("Your session has expired");
    expect(localStorage.getItem("git2.tokens")).toBeNull();
  });

  it("does not call a sign-out in another tab an expiry", async () => {
    localStorage.setItem(
      "git2.tokens",
      JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }),
    );
    fetchMock.mockResolvedValueOnce(json(200, user));
    renderApp("/");
    expect(await screen.findByText("home page")).toBeInTheDocument();

    act(() => {
      localStorage.removeItem("git2.tokens");
      window.dispatchEvent(new StorageEvent("storage", { key: "git2.tokens", oldValue: "{}", newValue: null }));
    });

    expect(await screen.findByRole("heading", { name: "Sign in to git2 Dash" })).toBeInTheDocument();
    expect(screen.queryByText(/session has expired/)).not.toBeInTheDocument();
  });

  it("shows and hides the password", async () => {
    renderApp("/sign-in");
    const u = userEvent.setup();
    const input = screen.getByLabelText("Password");
    expect(input).toHaveAttribute("type", "password");

    await u.click(screen.getByRole("button", { name: "Show password" }));
    expect(input).toHaveAttribute("type", "text");

    await u.click(screen.getByRole("button", { name: "Hide password" }));
    expect(input).toHaveAttribute("type", "password");
  });

  it("links to the other plane from the top bar", () => {
    renderApp("/sign-in");
    expect(screen.getByRole("link", { name: "Admin" })).toHaveAttribute("href", "/admin/");
  });

  it("switches between light and dark and remembers the choice", async () => {
    document.documentElement.removeAttribute("data-theme");
    renderApp("/sign-in");
    const u = userEvent.setup();

    // jsdom has no matchMedia, so the starting theme is light.
    await u.click(screen.getByRole("button", { name: "Switch to dark theme" }));
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(localStorage.getItem("git2.theme")).toBe("dark");

    await u.click(screen.getByRole("button", { name: "Switch to light theme" }));
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(localStorage.getItem("git2.theme")).toBe("light");
  });
});

describe("sign-in through a provider", () => {
  const providers = [
    { slug: "acme", display_name: "Acme SSO" },
    { slug: "campus", display_name: "Campus" },
  ];

  afterEach(() => {
    window.history.replaceState(null, "", "/");
  });

  it("offers a button per provider that comes back to the page asked for", async () => {
    providersAnswer = () => json(200, { providers });
    renderApp("/repos");

    const acme = await screen.findByRole("link", { name: "Continue with Acme SSO" });
    expect(acme).toHaveAttribute("href", "/api/auth/oidc/acme/start?return_to=%2Frepos");
    expect(screen.getByRole("link", { name: "Continue with Campus" })).toBeInTheDocument();
    expect(screen.getByText("or sign in with your password")).toBeInTheDocument();
  });

  it("puts Admin's prefix in the return path", async () => {
    providersAnswer = () => json(200, { providers });
    renderApp("/repos", "/admin");

    const acme = await screen.findByRole("link", { name: "Continue with Acme SSO" });
    expect(acme).toHaveAttribute("href", "/api/auth/oidc/acme/start?return_to=%2Fadmin%2Frepos");
  });

  it("keeps the password form alone when the providers cannot be listed", async () => {
    providersAnswer = () => json(503, { error: "could not list sign-in providers, try again" });
    renderApp("/sign-in");

    expect(await screen.findByLabelText("Email")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Continue with/ })).not.toBeInTheDocument();
    expect(screen.queryByText("or sign in with your password")).not.toBeInTheDocument();
  });

  it.each([
    ["cancelled", "Sign-in was cancelled."],
    ["email_unverified", "has not verified your email address"],
    ["expired", "started in another browser"],
    ["something_new", "Sign-in failed."],
  ])("explains sso_error=%s", async (reason, text) => {
    renderApp(`/sign-in?sso_error=${reason}`);

    expect(await screen.findByRole("alert")).toHaveTextContent(text);
  });

  it("takes the code out of the address bar, signs in and goes where the sign-in started", async () => {
    window.history.replaceState(null, "", "/sign-in/callback?code=c0de");
    fetchMock.mockResolvedValueOnce(
      json(200, { message: "login successful", user, return_to: "/repos" }, {
        "X-Access-Token": "a1",
        "X-Refresh-Token": "r1",
        "X-Access-Expires-In": "900",
      }),
    );
    renderApp("/sign-in/callback", undefined, true);

    expect(await screen.findByText("repos page")).toBeInTheDocument();
    expect(window.location.search).toBe("");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [path, init] = fetchMock.mock.calls[0];
    expect(path).toBe("/api/auth/oidc/exchange");
    expect(init?.body).toBe(JSON.stringify({ code: "c0de" }));
    expect(localStorage.getItem("git2.tokens")).not.toBeNull();
  });

  it("maps Admin's return path into its router", async () => {
    window.history.replaceState(null, "", "/admin/sign-in/callback?code=c0de");
    fetchMock.mockResolvedValueOnce(
      json(200, { message: "login successful", user, return_to: "/admin/repos" }, {
        "X-Access-Token": "a1",
        "X-Refresh-Token": "r1",
        "X-Access-Expires-In": "900",
      }),
    );
    renderApp("/sign-in/callback", "/admin");

    expect(await screen.findByText("repos page")).toBeInTheDocument();
  });

  it("sends a used or foreign code back to sign-in with a reason", async () => {
    window.history.replaceState(null, "", "/sign-in/callback?code=used");
    fetchMock.mockResolvedValueOnce(json(401, { error: "invalid or expired sign-in code" }));
    renderApp("/sign-in/callback");

    expect(await screen.findByRole("alert")).toHaveTextContent("started in another browser");
    expect(localStorage.getItem("git2.tokens")).toBeNull();
  });

  it("treats a callback without a code as failed", async () => {
    window.history.replaceState(null, "", "/sign-in/callback");
    renderApp("/sign-in/callback");

    expect(await screen.findByRole("alert")).toHaveTextContent("Sign-in failed.");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it.each([
    ["/", "/x/y?q=1", "/x/y?q=1"],
    ["/admin", "/admin", "/"],
    ["/admin", "/admin/users/1", "/users/1"],
    ["/admin", "/admin?tab=a", "/?tab=a"],
    ["/admin", "/ada/web", null],
    ["/admin", "/administrator", null],
    ["/admin", "/abcdef/g", null],
  ])("maps %s + %s to %s", (base, path, want) => {
    expect(pathInApp(base, path)).toBe(want);
  });
});

describe("registration (development only)", () => {
  async function fillAndRegister() {
    const u = userEvent.setup();
    await u.type(screen.getByLabelText("Email"), "ada@git2.dev");
    await u.type(screen.getByLabelText("Username"), "ada");
    await u.type(screen.getByLabelText("Password"), "secret123");
    await u.click(screen.getByRole("button", { name: "Create account" }));
  }

  it("sends the user to sign-in when the account was created but sign-in failed", async () => {
    fetchMock
      .mockResolvedValueOnce(json(201, user))
      .mockResolvedValueOnce(json(503, { error: "could not sign in, try again" }));
    renderApp("/register");

    await fillAndRegister();

    expect(await screen.findByRole("status")).toHaveTextContent("Your account was created. Sign in to continue.");
    expect(screen.getByLabelText("Email")).toHaveValue("ada@git2.dev");
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("says sign-up is turned off on 403", async () => {
    fetchMock.mockResolvedValueOnce(json(403, { error: "registration is disabled" }));
    renderApp("/register");

    await fillAndRegister();

    expect(await screen.findByRole("alert")).toHaveTextContent("Sign-up is turned off");
  });
});
