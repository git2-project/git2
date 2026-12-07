import type { Branch, Comparison, MergeRequestDetail, MergeStatus, Repository } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MergeRequestPage } from "./pages/MergeRequestPage";
import { MergeRequestsPage } from "./pages/MergeRequestsPage";
import { NewMergeRequestPage } from "./pages/NewMergeRequestPage";
import { RepoLayout } from "./repo/RepoLayout";

// The signed-in user is bob; ada owns the repository and wrote the merge
// request.
vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: { id: "u2", username: "bob" } }) }));

// ---------------------------------------------------------------- fixtures

const sha = (c: string) => c.repeat(40);
const when = "2026-11-07T10:00:00Z";
const ada = { id: "u1", username: "ada" };
const bob = { id: "u2", username: "bob" };

const repository = (permission: Repository["permission"]): Repository => ({
  id: "r1",
  owner: { id: "u1", name: "ada", kind: "user" },
  name: "billing",
  full_name: "ada/billing",
  description: "",
  default_branch: "main",
  clone_url: "https://git2.example.com/ada/billing.git",
  created_at: when,
  updated_at: when,
  visibility: "private",
  permission,
});

const commit = (s: string, title: string) => ({
  sha: s,
  short_sha: s.slice(0, 7),
  title,
  message: title,
  author: { name: "Ada", email: "ada@example.com", date: when, user: ada },
  committer: { name: "Ada", email: "ada@example.com", date: when, user: ada },
  parent_shas: [],
});

const comparison: Comparison = {
  base_sha: sha("b"),
  head_sha: sha("a"),
  merge_base_sha: sha("c"),
  ahead_by: 1,
  behind_by: 0,
  commits: [commit(sha("a"), "Add invoices")],
  commits_truncated: false,
  stats: { additions: 2, deletions: 1, files_changed: 1 },
  files: [
    {
      status: "modified",
      old_path: "invoice.go",
      new_path: "invoice.go",
      additions: 2,
      deletions: 1,
      binary: false,
      truncated: false,
      patch: "@@ -1,2 +1,3 @@\n package billing\n-old\n+new\n+more\n",
    },
  ],
  files_truncated: false,
};

const clean: MergeStatus = {
  status: "clean",
  mergeable: true,
  can_fast_forward: false,
  source_sha: sha("a"),
  target_sha: sha("b"),
  conflicts: [],
  conflicts_truncated: false,
};

const mr = (over: Partial<MergeRequestDetail> = {}): MergeRequestDetail => ({
  number: 3,
  title: "Add invoices",
  description: "Invoices as PDF.",
  state: "open",
  author: ada,
  source_branch: "feature",
  target_branch: "main",
  created_at: when,
  updated_at: when,
  closed_at: null,
  closed_by: null,
  merged_at: null,
  merged_by: null,
  merge_strategy: null,
  merge_commit_sha: null,
  approvals: [],
  merge_status: clean,
  pipeline: null,
  ...over,
});

const branch = (name: string): Branch => ({
  name,
  commit: { sha: sha("a"), title: "x", committed_at: when },
  default: name === "main",
  protected: false,
});

const mrPath = "/api/repos/ada/billing/merge-requests/3";

// ------------------------------------------------------------ fake dash-api

type Handler = (url: URL, init?: RequestInit) => Response | undefined;
let handlers: Handler[] = [];
const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function on(path: string, body: object | ((url: URL, init?: RequestInit) => Response), method = "GET") {
  handlers.unshift((url, init) => {
    if (url.pathname !== path || (init?.method ?? "GET") !== method) return undefined;
    return typeof body === "function" ? body(url, init) : json(body);
  });
}

function calls(path: string, method = "GET") {
  return fetchMock.mock.calls.filter(
    ([input, init]) => new URL(String(input), "http://localhost").pathname === path && (init?.method ?? "GET") === method,
  );
}

function sentBody(path: string, method: string, n = 0): unknown {
  const init = calls(path, method)[n]?.[1];
  return init?.body ? JSON.parse(String(init.body)) : undefined;
}

beforeEach(() => {
  handlers = [];
  fetchMock.mockReset();
  fetchMock.mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    for (const h of handlers) {
      const res = h(url, init);
      if (res) return res;
    }
    return json({ error: "not found" }, 404);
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

function Where() {
  const loc = useLocation();
  return <output data-testid="where">{loc.pathname + loc.search}</output>;
}

function renderAt(path: string, permission: Repository["permission"] = "write") {
  on("/api/repos/ada/billing", repository(permission));
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route path=":owner/:repo" element={<RepoLayout />}>
          <Route path="merge-requests" element={<MergeRequestsPage />} />
          <Route path="merge-requests/new" element={<NewMergeRequestPage />} />
          <Route path="merge-requests/:number" element={<MergeRequestPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

// ------------------------------------------------------------------- tests

describe("merge request list", () => {
  it("lists merge requests of a state", async () => {
    on("/api/repos/ada/billing/merge-requests", (url) =>
      json({
        merge_requests:
          url.searchParams.get("state") === "merged"
            ? [mr({ number: 2, title: "Fix totals", state: "merged", merged_at: when, merged_by: bob })]
            : [mr()],
      }),
    );
    renderAt("/ada/billing/merge-requests");

    const link = await screen.findByRole("link", { name: "Add invoices" });
    expect(link).toHaveAttribute("href", "/ada/billing/merge-requests/3");
    expect(screen.getByRole("link", { name: "Merge requests" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Open" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByText(/!3/)).toHaveTextContent("opened");
    expect(screen.getByRole("link", { name: "New merge request" })).toHaveAttribute(
      "href",
      "/ada/billing/merge-requests/new",
    );

    await userEvent.click(screen.getByRole("link", { name: "Merged" }));
    expect(await screen.findByRole("link", { name: "Fix totals" })).toBeInTheDocument();
    expect(screen.getByText(/!2/)).toHaveTextContent("merged");
    expect(screen.getByText(/!2/)).toHaveTextContent("by bob");
    const urls = calls("/api/repos/ada/billing/merge-requests").map(([u]) => new URL(String(u), "http://localhost"));
    expect(urls.map((u) => u.searchParams.get("state"))).toEqual(["open", "merged"]);
  });

  it("explains an empty list and hides New below write access", async () => {
    on("/api/repos/ada/billing/merge-requests", { merge_requests: [] });
    renderAt("/ada/billing/merge-requests", "read");
    expect(await screen.findByText("No open merge requests")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "New merge request" })).not.toBeInTheDocument();
  });
});

describe("new merge request", () => {
  it("compares the branches and opens a merge request", async () => {
    on("/api/repos/ada/billing/branches", { branches: [branch("main"), branch("feature")] });
    on("/api/repos/ada/billing/compare", comparison);
    on("/api/repos/ada/billing/merge-requests", () => json(mr({ number: 4 }), 201), "POST");
    renderAt("/ada/billing/merge-requests/new");

    await userEvent.selectOptions(await screen.findByLabelText("Source branch"), "feature");
    expect(screen.getByLabelText("Target branch")).toHaveValue("main");

    // The preview: the commit, the file, and the commit's title as title.
    expect(await screen.findByRole("link", { name: "Add invoices" })).toBeInTheDocument();
    expect(screen.getByText("invoice.go")).toBeInTheDocument();
    const cmp = new URL(String(calls("/api/repos/ada/billing/compare").at(-1)?.[0]), "http://localhost");
    expect(cmp.searchParams.get("base")).toBe("refs/heads/main");
    expect(cmp.searchParams.get("head")).toBe("refs/heads/feature");
    expect(screen.getByLabelText("Title")).toHaveValue("Add invoices");
    expect(screen.getByTestId("where")).toHaveTextContent("source=feature");

    await userEvent.type(screen.getByLabelText(/Description/), "Invoices as PDF.");
    await userEvent.click(screen.getByRole("button", { name: "Create merge request" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/ada/billing/merge-requests/4"));
    expect(sentBody("/api/repos/ada/billing/merge-requests", "POST")).toEqual({
      title: "Add invoices",
      description: "Invoices as PDF.",
      source_branch: "feature",
      target_branch: "main",
    });
  });

  it("says when there is nothing to merge", async () => {
    on("/api/repos/ada/billing/branches", { branches: [branch("main"), branch("feature")] });
    on("/api/repos/ada/billing/compare", { ...comparison, ahead_by: 0, commits: [], files: [] });
    renderAt("/ada/billing/merge-requests/new?source=feature");
    expect(await screen.findByText(/there is nothing to merge/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create merge request" })).not.toBeInTheDocument();
  });

  it("shows why a merge request was refused", async () => {
    on("/api/repos/ada/billing/branches", { branches: [branch("main"), branch("feature")] });
    on("/api/repos/ada/billing/compare", comparison);
    on(
      "/api/repos/ada/billing/merge-requests",
      () => json({ error: "an open merge request for these branches exists" }, 409),
      "POST",
    );
    renderAt("/ada/billing/merge-requests/new?source=feature&target=main");
    await userEvent.click(await screen.findByRole("button", { name: "Create merge request" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("An open merge request for these branches exists.");
  });
});

describe("merge request page", () => {
  it("merges with the chosen strategy and the source commit shown", async () => {
    const pipeline = { id: "p1aaaaaa-0000", ref: "refs/heads/feature", commit_sha: sha("a"), status: "failed" as const };
    on(mrPath, mr({ pipeline }));
    on(
      `${mrPath}/merge`,
      mr({
        state: "merged",
        merged_at: when,
        merged_by: bob,
        merge_strategy: "squash",
        merge_commit_sha: sha("d"),
        merge_status: null,
      }),
      "POST",
    );
    renderAt("/ada/billing/merge-requests/3");

    expect(await screen.findByRole("heading", { name: /Add invoices/ })).toHaveTextContent("!3");
    expect(screen.getByText("Invoices as PDF.")).toBeInTheDocument();
    expect(screen.getByText("Ready to merge.")).toBeInTheDocument();
    // A failed pipeline warns but does not block (FR-59).
    expect(screen.getByText(/The latest pipeline failed/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Fast-forward/ })).toBeDisabled();

    await userEvent.click(screen.getByRole("radio", { name: /Squash/ }));
    await userEvent.click(screen.getByRole("button", { name: "Merge" }));
    expect(await screen.findByText(/merged/, { selector: ".dash-box-message" })).toHaveTextContent(
      "bob merged feature into main with squash",
    );
    expect(sentBody(`${mrPath}/merge`, "POST")).toEqual({ strategy: "squash", sha: sha("a") });
    expect(screen.queryByRole("button", { name: "Close merge request" })).not.toBeInTheDocument();
  });

  it("explains why it cannot merge", async () => {
    on(
      mrPath,
      mr({ merge_status: { ...clean, status: "conflicts", mergeable: false, conflicts: ["invoice.go"] } }),
    );
    renderAt("/ada/billing/merge-requests/3");

    const button = await screen.findByRole("button", { name: "Merge" });
    expect(button).toBeDisabled();
    expect(button).toHaveAccessibleDescription(/The branches have conflicts/);
    expect(within(screen.getByRole("list", { name: "Files with conflicts" })).getByText("invoice.go")).toBeInTheDocument();
  });

  it("needs write access to merge", async () => {
    on(mrPath, mr());
    renderAt("/ada/billing/merge-requests/3", "read");
    const button = await screen.findByRole("button", { name: "Merge" });
    expect(button).toBeDisabled();
    expect(screen.getByText("You need write access to the repository to merge.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Close merge request" })).not.toBeInTheDocument();
  });

  it("reloads when the source moved meanwhile", async () => {
    on(mrPath, mr());
    on(
      `${mrPath}/merge`,
      () => json({ error: "the source branch has new commits; review them first", reason: "source_moved" }, 409),
      "POST",
    );
    renderAt("/ada/billing/merge-requests/3");
    await userEvent.click(await screen.findByRole("button", { name: "Merge" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The source branch has new commits; review them first.");
    await waitFor(() => expect(calls(mrPath)).toHaveLength(2));
  });

  it("approves the current commit and withdraws", async () => {
    on(mrPath, mr({ approvals: [{ user: ada, sha: sha("9"), created_at: when }] }));
    on(`${mrPath}/approvals`, mr({ approvals: [{ user: bob, sha: sha("a"), created_at: when }] }), "POST");
    on(`${mrPath}/approvals`, mr(), "DELETE");
    renderAt("/ada/billing/merge-requests/3");

    // ada approved a commit the source has moved past.
    expect(await screen.findByText(/an earlier commit/)).toHaveTextContent("9999999");
    await userEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByRole("button", { name: "Withdraw approval" })).toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Withdraw approval" }));
    expect(await screen.findByText("No approvals yet.")).toBeInTheDocument();
  });

  it("does not offer approving one's own merge request", async () => {
    on(mrPath, mr({ author: bob }));
    renderAt("/ada/billing/merge-requests/3");
    expect(await screen.findByText("You cannot approve your own merge request.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  it("closes and reopens", async () => {
    on(mrPath, mr());
    on(
      mrPath,
      (_url, init) => {
        const { state } = JSON.parse(String(init?.body)) as { state: "open" | "closed" };
        return json(
          state === "closed"
            ? mr({ state: "closed", closed_at: when, closed_by: bob, merge_status: null })
            : mr(),
        );
      },
      "PATCH",
    );
    renderAt("/ada/billing/merge-requests/3");

    await userEvent.click(await screen.findByRole("button", { name: "Close merge request" }));
    expect(await screen.findByText(/Closed by bob/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Merge" })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Reopen merge request" }));
    expect(await screen.findByRole("button", { name: "Merge" })).toBeInTheDocument();
    expect(sentBody(mrPath, "PATCH", 1)).toEqual({ state: "open" });
  });

  it("shows the commits and changes", async () => {
    on(mrPath, mr());
    on(`${mrPath}/diff`, comparison);
    renderAt("/ada/billing/merge-requests/3?tab=changes");

    expect(await screen.findByText("invoice.go")).toBeInTheDocument();
    const tabs = within(screen.getByRole("navigation", { name: "Merge request" }));
    expect(tabs.getByRole("link", { name: "Changes" })).toHaveAttribute("aria-current", "page");
    await userEvent.click(tabs.getByRole("link", { name: "Commits" }));
    expect(await screen.findByRole("link", { name: "Add invoices" })).toHaveAttribute(
      "href",
      `/ada/billing/commit/${sha("a")}`,
    );
  });

  it("says when the merge request does not exist", async () => {
    renderAt("/ada/billing/merge-requests/abc");
    expect(await screen.findByRole("alert")).toHaveTextContent("This merge request does not exist.");
  });
});
