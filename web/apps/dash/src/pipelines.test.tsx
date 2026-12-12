import type { JobDetail, Pipeline, Repository } from "@git2/api";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { JobPage } from "./pages/JobPage";
import { PipelinePage } from "./pages/PipelinePage";
import { IDLE_POLL_MS, PipelinesPage } from "./pages/PipelinesPage";
import { RepoLayout } from "./repo/RepoLayout";

vi.mock("@git2/ui", () => ({ useAuth: () => ({ user: { username: "ada" } }) }));

// ---------------------------------------------------------------- fixtures

const sha = (c: string) => c.repeat(40);
const when = "2026-11-07T10:00:00Z";
const later = "2026-11-07T10:03:05Z";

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

const job = (id: string, name: string, stage: string, status: JobDetail["status"]) => ({
  id,
  pipeline_id: "p1aaaaaa-0000-0000-0000-000000000000",
  name,
  stage,
  status,
  failure_reason: null,
  exit_code: null,
  image: "golang:1.26",
  log_size: 0,
  attempt: 1,
  retry_of_id: null,
  created_at: when,
  started_at: when,
  finished_at: later,
});

const pipeline: Pipeline = {
  id: "p1aaaaaa-0000-0000-0000-000000000000",
  ref: "refs/heads/main",
  commit_sha: sha("a"),
  status: "failed",
  trigger: "push",
  triggered_by: { id: "u1", username: "ada" },
  error_message: null,
  stages: [
    { name: "build", jobs: [job("j1", "compile", "build", "success")] },
    {
      name: "test",
      jobs: [{ ...job("j2", "unit", "test", "failed"), failure_reason: "script_failure", exit_code: 2 }],
    },
  ],
  created_at: when,
  started_at: when,
  finished_at: later,
  updated_at: later,
};

const summary = { id: pipeline.id, ref: pipeline.ref, commit_sha: pipeline.commit_sha, status: pipeline.status };

// ------------------------------------------------------------ fake dash-api

type Handler = (url: URL, init?: RequestInit) => Response | undefined;
let handlers: Handler[] = [];
const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function sse(text: string) {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      c.enqueue(enc.encode(text));
      c.close();
    },
  });
  return new Response(body, { headers: { "Content-Type": "text/event-stream" } });
}

function on(path: string, body: object | ((url: URL, init?: RequestInit) => Response), method = "GET") {
  handlers.push((url, init) => {
    if (url.pathname !== path || (init?.method ?? "GET") !== method) return undefined;
    return typeof body === "function" ? body(url, init) : json(body);
  });
}

function calls(path: string, method = "GET") {
  return fetchMock.mock.calls.filter(
    ([input, init]) => new URL(String(input), "http://localhost").pathname === path && (init?.method ?? "GET") === method,
  );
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

function renderAt(path: string, permission: Repository["permission"] = "maintain") {
  on("/api/repos/ada/billing", repository(permission));
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route path=":owner/:repo" element={<RepoLayout />}>
          <Route path="pipelines" element={<PipelinesPage />} />
          <Route path="pipelines/:id" element={<PipelinePage />} />
          <Route path="jobs/:id" element={<JobPage />} />
        </Route>
      </Routes>
      <Where />
    </MemoryRouter>,
  );
}

// ------------------------------------------------------------------- tests

describe("pipeline list", () => {
  it("lists pipelines with their stages and filters by ref", async () => {
    on("/api/repos/ada/billing/pipelines", { pipelines: [pipeline] });
    renderAt("/ada/billing/pipelines?ref=refs%2Fheads%2Fmain");

    const link = await screen.findByRole("link", { name: "Pipeline p1aaaaaa" });
    expect(link).toHaveAttribute("href", "/ada/billing/pipelines/p1aaaaaa-0000-0000-0000-000000000000");
    expect(screen.getByRole("link", { name: "Pipelines" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByText("Failed")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "test: failed" })).toBeInTheDocument();
    expect(screen.getByText("main", { selector: "code" })).toBeInTheDocument();
    const url = new URL(String(calls("/api/repos/ada/billing/pipelines")[0][0]), "http://localhost");
    expect(url.searchParams.get("ref")).toBe("refs/heads/main");
  });

  it("runs a pipeline on a branch", async () => {
    const branch = (name: string) => ({
      name,
      commit: { sha: sha("a"), title: "x", committed_at: when },
      default: name === "main",
      protected: false,
    });
    on("/api/repos/ada/billing/pipelines", { pipelines: [] });
    on("/api/repos/ada/billing/branches", { branches: [branch("main"), branch("feature")] });
    on("/api/repos/ada/billing/pipelines", () => json({ ...pipeline, id: "p9" }, 201), "POST");
    renderAt("/ada/billing/pipelines");

    await userEvent.click(await screen.findByRole("button", { name: "Run pipeline" }));
    await screen.findByRole("option", { name: "feature" });
    expect(screen.getByLabelText("Branch")).toHaveValue("main");
    await userEvent.selectOptions(screen.getByLabelText("Branch"), "feature");
    await userEvent.click(screen.getByRole("button", { name: "Run" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/ada/billing/pipelines/p9"));
    const [, init] = calls("/api/repos/ada/billing/pipelines", "POST")[0];
    expect(init?.body).toBe('{"ref":"refs/heads/feature"}');
    expect((init?.headers as Record<string, string>)["Idempotency-Key"]).toMatch(/.+/);
  });

  it("hides Run pipeline below write access", async () => {
    on("/api/repos/ada/billing/pipelines", { pipelines: [pipeline] });
    renderAt("/ada/billing/pipelines", "read");
    await screen.findByRole("link", { name: "Pipeline p1aaaaaa" });
    expect(screen.queryByRole("button", { name: "Run pipeline" })).not.toBeInTheDocument();
  });

  it("explains an empty list", async () => {
    on("/api/repos/ada/billing/pipelines", { pipelines: [] });
    renderAt("/ada/billing/pipelines");
    expect(await screen.findByText("No pipelines yet")).toBeInTheDocument();
  });

  it("shows a new pipeline without a reload when nothing was running", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let n = 0;
      on("/api/repos/ada/billing/pipelines", () => json({ pipelines: n++ === 0 ? [] : [pipeline] }));
      renderAt("/ada/billing/pipelines");
      expect(await screen.findByText("No pipelines yet")).toBeInTheDocument();
      await vi.advanceTimersByTimeAsync(IDLE_POLL_MS);
      expect(await screen.findByRole("link", { name: /Pipeline p1aaaaaa/ })).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("says when the instance has no CI", async () => {
    on("/api/repos/ada/billing/pipelines", () => json({ error: "pipelines are not available on this instance" }, 503));
    renderAt("/ada/billing/pipelines");
    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong on the server");
  });
});

describe("pipeline page", () => {
  it("shows the stage graph and runs a finished pipeline again", async () => {
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}`, pipeline);
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}/retry`, () => json({ ...pipeline, id: "p2bbbbbb" }, 201), "POST");
    renderAt(`/ada/billing/pipelines/${pipeline.id}`);

    const unit = await screen.findByRole("link", { name: /unit/ });
    expect(unit).toHaveAttribute("href", "/ada/billing/jobs/j2");
    expect(screen.getByText("The script failed with exit code 2")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Run again" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/ada/billing/pipelines/p2bbbbbb"));
    const [, init] = calls(`/api/repos/ada/billing/pipelines/${pipeline.id}/retry`, "POST")[0];
    expect((init?.headers as Record<string, string>)["Idempotency-Key"]).toMatch(/.+/);
  });

  it("cancels a running pipeline", async () => {
    const running: Pipeline = { ...pipeline, status: "running", finished_at: null };
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}`, running);
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}/cancel`, { ...pipeline, status: "canceled" }, "POST");
    renderAt(`/ada/billing/pipelines/${pipeline.id}`);

    await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    expect(await screen.findByText("Canceled")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run again" })).toBeInTheDocument();
  });

  it("hides the actions below write access", async () => {
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}`, pipeline);
    renderAt(`/ada/billing/pipelines/${pipeline.id}`, "read");
    await screen.findByRole("link", { name: /unit/ });
    expect(screen.queryByRole("button", { name: "Run again" })).not.toBeInTheDocument();
  });

  it("shows a .git2-ci.yml error", async () => {
    on(`/api/repos/ada/billing/pipelines/${pipeline.id}`, {
      ...pipeline,
      stages: [],
      error_message: ".git2-ci.yml line 3: unknown key scripts",
    });
    renderAt(`/ada/billing/pipelines/${pipeline.id}`);
    expect(await screen.findByRole("alert")).toHaveTextContent("line 3: unknown key scripts");
  });
});

describe("job page", () => {
  const failedJob: JobDetail = {
    ...pipeline.stages[1].jobs[0],
    pipeline: summary,
  };

  it("streams the log with its colours and retries the job", async () => {
    on("/api/repos/ada/billing/jobs/j2", failedJob);
    on("/api/repos/ada/billing/jobs/j2/log", () =>
      sse(
        `event: log\nid: 20\ndata: ${btoa("\x1b[31mFAIL\x1b[0m TestPay\n")}\n\n` + "event: end\nid: 20\ndata: {}\n\n",
      ),
    );
    on("/api/repos/ada/billing/jobs/j2/retry", () => json({ ...failedJob, id: "j3", attempt: 2 }, 201), "POST");
    renderAt("/ada/billing/jobs/j2");

    const fail = await screen.findByText("FAIL");
    expect(fail).toHaveClass("dash-ansi-31");
    expect(screen.getByText("Log complete")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("The script failed with exit code 2.");
    expect(screen.getByRole("link", { name: "pipeline p1aaaaaa" })).toHaveAttribute(
      "href",
      `/ada/billing/pipelines/${pipeline.id}`,
    );

    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/ada/billing/jobs/j3"));
  });

  it("lists and downloads the artifacts of a job that passed", async () => {
    const passed: JobDetail = { ...pipeline.stages[0].jobs[0], pipeline: summary };
    on("/api/repos/ada/billing/jobs/j1", passed);
    on("/api/repos/ada/billing/jobs/j1/log", () => sse("event: end\nid: 0\ndata: {}\n\n"));
    on("/api/repos/ada/billing/jobs/j1/artifacts", {
      artifacts: [{ name: "artifacts.tar.gz", size: 2048, sha256: "ab", created_at: when, expires_at: "2026-12-07T10:00:00Z" }],
    });
    on(
      "/api/repos/ada/billing/jobs/j1/artifacts/artifacts.tar.gz",
      () => new Response("tar", { headers: { "Content-Disposition": "attachment; filename=artifacts.tar.gz" } }),
    );
    // jsdom has no Blob URLs and cannot follow the download link.
    const saved = { create: URL.createObjectURL, revoke: URL.revokeObjectURL };
    const createObjectURL = vi.fn<(b: Blob) => string>(() => "blob:x");
    URL.createObjectURL = createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    try {
      renderAt("/ada/billing/jobs/j1");
      expect(await screen.findByText("This job printed nothing.")).toBeInTheDocument();
      const row = (await screen.findByText("artifacts.tar.gz")).closest("li")!;
      expect(within(row).getByText("2.0 KiB")).toBeInTheDocument();
      await userEvent.click(within(row).getByRole("button", { name: "Download" }));
      await waitFor(() => expect(click).toHaveBeenCalled());
      expect(await createObjectURL.mock.calls[0][0].text()).toBe("tar");
    } finally {
      URL.createObjectURL = saved.create;
      URL.revokeObjectURL = saved.revoke;
      click.mockRestore();
    }
  });

  it("says a waiting job waits for a runner", async () => {
    const waiting: JobDetail = { ...failedJob, status: "pending", failure_reason: null, exit_code: null, started_at: null, finished_at: null };
    on("/api/repos/ada/billing/jobs/j2", waiting);
    // The window stays open, as dash-api's does while nothing is printed.
    on("/api/repos/ada/billing/jobs/j2/log", () => new Response(new ReadableStream(), { headers: { "Content-Type": "text/event-stream" } }));
    renderAt("/ada/billing/jobs/j2");
    expect(await screen.findByText("Waiting for a runner…")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });
});
