import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SetupGate } from "./components/SetupGate";
import { SetupPage } from "./pages/SetupPage";

const signIn = vi.fn<(email: string, password: string) => Promise<void>>();

// Only useAuth is faked; AuthLayout and the fields are the kit's own.
vi.mock("@git2/ui", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@git2/ui")>()),
  useAuth: () => ({ signIn, user: null }),
}));

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

let needsSetup = true;
let statusFails = false;
let answerSetup: (body: Record<string, string>) => Response;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  needsSetup = true;
  statusFails = false;
  answerSetup = () => json({ id: "u1", email: "root@example.com", username: "root", role: "admin" }, 201);
  signIn.mockReset();
  signIn.mockResolvedValue(undefined);
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const path = new URL(String(input), "http://localhost").pathname;
    if (path === "/api/setup/status") {
      return statusFails ? json({ error: "could not check setup, try again" }, 503) : json({ needs_setup: needsSetup });
    }
    if (path === "/api/setup/admin" && init?.method === "POST") {
      const res = answerSetup(JSON.parse(String(init.body)) as Record<string, string>);
      // As auth-svc: once an admin exists, the status says so.
      if (res.status === 201) needsSetup = false;
      return res;
    }
    return json({ error: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

// SignInStub stands in for the kit's sign-in page and shows the state it got.
function SignInStub() {
  const state = useLocation().state as { registeredEmail?: string } | null;
  return <p>sign-in page{state?.registeredEmail ? ` for ${state.registeredEmail}` : ""}</p>;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route
          path="/sign-in"
          element={
            <SetupGate>
              <SignInStub />
            </SetupGate>
          }
        />
        <Route path="/setup" element={<SetupPage />} />
        <Route path="/users" element={<p>users page</p>} />
      </Routes>
    </MemoryRouter>,
  );
}

async function fillIn(over: Partial<Record<"token" | "email" | "username" | "password", string>> = {}) {
  const user = userEvent.setup();
  const v = { token: "  the-token  ", email: "root@example.com", username: "root", password: "secret-pass", ...over };
  await user.type(await screen.findByLabelText("Setup token"), v.token);
  await user.type(screen.getByLabelText("Email"), v.email);
  await user.type(screen.getByLabelText("Username"), v.username);
  await user.type(screen.getByLabelText("Password"), v.password);
  await user.click(screen.getByRole("button", { name: "Create administrator" }));
}

function setupCalls() {
  return fetchMock.mock.calls.filter(([input]) => new URL(String(input), "http://localhost").pathname === "/api/setup/admin");
}

describe("setup wizard (FR-64)", () => {
  it("creates the first admin, signs them in and opens Admin", async () => {
    renderAt("/setup");
    await fillIn();
    expect(await screen.findByText("users page")).toBeInTheDocument();
    expect(JSON.parse(String(setupCalls()[0][1]?.body))).toEqual({
      setup_token: "the-token",
      email: "root@example.com",
      username: "root",
      password: "secret-pass",
    });
    expect(signIn).toHaveBeenCalledWith("root@example.com", "secret-pass");
  });

  it("is gone once an admin exists: the wizard URL shows sign-in", async () => {
    needsSetup = false;
    renderAt("/setup");
    expect(await screen.findByText("sign-in page")).toBeInTheDocument();
  });

  it("sends a fresh install's sign-in page to the wizard", async () => {
    renderAt("/sign-in");
    expect(await screen.findByRole("heading", { name: "Set up git2" })).toBeInTheDocument();
  });

  it("keeps the sign-in page when setup is done or its status can't be read", async () => {
    needsSetup = false;
    const { unmount } = renderAt("/sign-in");
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(screen.getByText("sign-in page")).toBeInTheDocument();
    unmount();

    statusFails = true;
    renderAt("/sign-in");
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(screen.getByText("sign-in page")).toBeInTheDocument();
  });

  it("shows auth-svc's message for a wrong or expired token, and keeps the form", async () => {
    answerSetup = () => json({ error: "setup token expired; restart git2 to get a new one" }, 403);
    renderAt("/setup");
    await fillIn();
    expect(await screen.findByRole("alert")).toHaveTextContent("Setup token expired; restart git2 to get a new one");
    expect(screen.getByLabelText("Email")).toHaveValue("root@example.com");
    expect(signIn).not.toHaveBeenCalled();
  });

  it("shows a 409 that is not 'setup done' as a message and stays in the wizard", async () => {
    answerSetup = () => json({ error: "username already taken" }, 409);
    renderAt("/setup");
    await fillIn();
    expect(await screen.findByRole("alert")).toHaveTextContent("Username already taken.");
    expect(screen.getByLabelText("Email")).toHaveValue("root@example.com");
    expect(screen.queryByText("sign-in page")).not.toBeInTheDocument();
  });

  it("does not offer the token to password managers", async () => {
    renderAt("/setup");
    expect(await screen.findByLabelText("Setup token")).toHaveAttribute("autocomplete", "one-time-code");
  });

  it("shows no sign-in form while the status loads", async () => {
    let release: () => void = () => {};
    fetchMock.mockImplementationOnce(
      () => new Promise<Response>((resolve) => (release = () => resolve(json({ needs_setup: true })))),
    );
    renderAt("/sign-in");
    expect(screen.queryByText("sign-in page")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Loading");
    release();
    expect(await screen.findByRole("heading", { name: "Set up git2" })).toBeInTheDocument();
  });

  it("goes to sign-in when someone else finished setup meanwhile (409)", async () => {
    answerSetup = () => {
      needsSetup = false; // someone else's setup just finished
      return json({ error: "setup already completed" }, 409);
    };
    renderAt("/setup");
    await fillIn();
    expect(await screen.findByText("sign-in page")).toBeInTheDocument();
  });

  it("checks the password length before sending", async () => {
    renderAt("/setup");
    await fillIn({ password: "short" });
    expect(await screen.findByRole("alert")).toHaveTextContent("Password must be at least 8 characters.");
    expect(setupCalls()).toHaveLength(0);
  });

  it("offers a retry when the status can't be read", async () => {
    statusFails = true;
    renderAt("/setup");
    expect(await screen.findByRole("alert")).toHaveTextContent("could not tell whether setup is needed");
    statusFails = false;
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByLabelText("Setup token")).toBeInTheDocument();
  });

  it("sends the new admin to sign-in with their email when the automatic sign-in fails", async () => {
    signIn.mockRejectedValue(new Error("redis down"));
    renderAt("/setup");
    await fillIn();
    expect(await screen.findByText("sign-in page for root@example.com")).toBeInTheDocument();
  });
});
