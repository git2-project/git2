import type { InstanceSettingsView, User } from "@git2/api";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { SettingsPage } from "./pages/SettingsPage";

const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: "2026-12-01T00:00:00Z" };
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

let stored: InstanceSettingsView;
let patchAnswer: ((body: { name: string }) => Response) | null;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  stored = { instance: { name: "git2", updated_at: null, updated_by: null }, external_url: "https://git.example.test" };
  patchAnswer = null;
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const path = new URL(String(input), "http://localhost").pathname;
    if (path === "/api/admin/settings") return json(stored);
    if (path === "/api/admin/settings/instance" && init?.method === "PATCH") {
      const body = JSON.parse(String(init.body)) as { name: string };
      if (patchAnswer) return patchAnswer(body);
      stored = { ...stored, instance: { name: body.name, updated_at: new Date().toISOString(), updated_by: "root" } };
      return json(stored);
    }
    return json({ error: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function renderPage() {
  return render(
    <MemoryRouter initialEntries={["/settings"]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="settings" element={<SettingsPage />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

function patches() {
  return fetchMock.mock.calls.filter(([, init]) => init?.method === "PATCH");
}

describe("settings page (FR-65)", () => {
  it("shows the settings, the address read-only, and where the rest lives", async () => {
    renderPage();
    expect(await screen.findByLabelText("Name")).toHaveValue("git2");
    expect(screen.getByText("https://git.example.test")).toBeInTheDocument();
    expect(screen.getByText(/takes a restart of git2/)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /address/i })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "audit log" })).toHaveAttribute("href", "/audit-log?action=settings.");
  });

  it("saves a new name, trimmed, and says who changed it", async () => {
    renderPage();
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Name");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.clear(input);
    await user.type(input, "  Acme Git ");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/^Saved\.$/);
    expect(JSON.parse(String(patches()[0][1]?.body))).toEqual({ name: "Acme Git" });
    expect(screen.getByLabelText("Name")).toHaveValue("Acme Git");
    expect(screen.getByText(/by root/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("does not send an empty, unchanged or too long name", async () => {
    renderPage();
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Name");
    const save = screen.getByRole("button", { name: "Save" });
    await user.clear(input);
    await user.type(input, "   ");
    expect(save).toBeDisabled();
    await user.clear(input);
    await user.type(input, " git2 ");
    expect(save).toBeDisabled();
    await user.clear(input);
    await user.type(input, "a".repeat(101));
    expect(save).toBeDisabled();
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(patches()).toHaveLength(0);
  });

  it("shows the server's 400 message", async () => {
    patchAnswer = () => json({ error: "name must not contain control characters" }, 400);
    renderPage();
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "x");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Name must not contain control characters.");
  });

  it("reads the settings again after a fault, since the change may have been saved", async () => {
    patchAnswer = (body) => {
      stored = { ...stored, instance: { name: body.name, updated_at: new Date().toISOString(), updated_by: "root" } };
      return json({ error: "could not save the settings, try again" }, 503);
    };
    renderPage();
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Name");
    await user.clear(input);
    await user.type(input, "Acme");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.getByLabelText("Name")).toHaveValue("Acme"));
    const reads = fetchMock.mock.calls.filter(([input]) => new URL(String(input), "http://localhost").pathname === "/api/admin/settings");
    expect(reads).toHaveLength(2);
  });
});
