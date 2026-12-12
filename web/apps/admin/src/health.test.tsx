import type { ServiceHealth, User } from "@git2/api";
import { act, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AdminLayout } from "./AdminLayout";
import { HealthPage, pollMs } from "./pages/HealthPage";

const signedIn: User = { id: "me", email: "root@example.com", username: "root", role: "admin", created_at: "2026-12-01T10:00:00Z" };
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: signedIn }) }));

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

const now = new Date("2026-12-12T10:00:30Z");
const recent = "2026-12-12T10:00:25Z";

let services: ServiceHealth[];
let failWith: number | null;
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.useFakeTimers({ now, shouldAdvanceTime: true });
  services = [
    { name: "git2", status: "ok", checks: { redis: "up", postgres: "up" }, checked_at: recent },
    { name: "git-svc", status: "down", checks: {}, checked_at: recent },
    { name: "ci-svc", status: "not_configured", checks: {}, checked_at: null },
  ];
  failWith = null;
  fetchMock.mockReset();
  fetchMock.mockImplementation(async () =>
    failWith ? json({ error: "the database could not be reached" }, failWith) : json({ services }),
  );
  vi.stubGlobal("fetch", fetchMock);
  localStorage.setItem("git2.tokens", JSON.stringify({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 3_600_000 }));
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function renderPage() {
  return render(
    <MemoryRouter initialEntries={["/health"]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route path="health" element={<HealthPage />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

function row(name: string) {
  return screen.getByRole("rowheader", { name: new RegExp(`^${name}`) }).closest("tr")!;
}

async function tick(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe("health dashboard (FR-69, UC-24)", () => {
  it("shows each service with its dependencies", async () => {
    renderPage();
    expect(await screen.findByRole("heading", { name: "1 of 3 need attention" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Health" })).toHaveAttribute("aria-current", "page");

    const git2 = row("git2");
    expect(within(git2).getByText("Healthy")).toBeInTheDocument();
    expect(within(git2).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["postgres up", "redis up"]);
    expect(within(git2).getByText("5 seconds ago")).toBeInTheDocument();

    expect(within(row("git-svc")).getByText("Down")).toBeInTheDocument();
    expect(within(row("git-svc")).getByText("Its health check did not answer.")).toBeInTheDocument();
    expect(within(row("ci-svc")).getByText("Not configured")).toBeInTheDocument();
    expect(within(row("ci-svc")).getByText(/Set CI_SVC_HEALTH_URL/)).toBeInTheDocument();
  });

  it("reads again every 15 seconds while visible", async () => {
    renderPage();
    await screen.findByRole("heading", { name: "1 of 3 need attention" });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    services = services.map((s) =>
      s.name === "git-svc" ? { ...s, status: "ok", checks: { disk: "up" } } : s.name === "git2" ? { ...s, status: "unhealthy", checks: { postgres: "up", redis: "down" } } : s,
    );
    await tick(pollMs);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(within(row("git2")).getByText("redis down")).toBeInTheDocument();
    expect(within(row("git-svc")).getByText("Healthy")).toBeInTheDocument();

    // A hidden tab does not poll, and reads at once when shown again.
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    await tick(pollMs * 3);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    visibility.mockReturnValue("visible");
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(fetchMock).toHaveBeenCalledTimes(3);
    visibility.mockRestore();
  });

  it("says when every service is healthy", async () => {
    services = services.map((s) => ({ ...s, status: "ok" }));
    renderPage();
    expect(await screen.findByRole("heading", { name: "Every service is healthy" })).toBeInTheDocument();
  });

  it("keeps the last result when a read fails, and says why", async () => {
    renderPage();
    await screen.findByRole("heading", { name: "1 of 3 need attention" });
    failWith = 503;
    await tick(pollMs);
    expect(await screen.findByRole("alert")).toHaveTextContent("most likely because its database is down");
    expect(within(row("git2")).getByText("Healthy")).toBeInTheDocument();

    failWith = null;
    await tick(pollMs);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("flags a result that is over a minute old", async () => {
    services[0] = { ...services[0], checked_at: "2026-12-12T09:58:00Z" };
    renderPage();
    expect(await within(await screen.findByRole("table")).findByText(/Over a minute old/)).toBeInTheDocument();
    expect(within(row("ci-svc")).queryByText(/Over a minute old/)).not.toBeInTheDocument();
    expect(screen.getAllByText(/Over a minute old/)).toHaveLength(1);
  });
});
