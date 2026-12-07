import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { downloadArtifact, followJobLog, listPipelines, retryJob, retryPipeline, runPipeline } from "./index";
import { saveTokens } from "./tokens";

const fetchMock = vi.fn<typeof fetch>();
const repo = { owner: "ada", repo: "billing" };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function calledURL(n = 0): URL {
  return new URL(String(fetchMock.mock.calls[n][0]), "http://localhost");
}

// sse is a text/event-stream response whose body arrives in the given
// pieces, so events split across reads are covered too.
function sse(...pieces: string[]) {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (const p of pieces) c.enqueue(enc.encode(p));
      c.close();
    },
  });
  return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
}

const b64 = (s: string) => btoa(s);
const logEvent = (id: number, text: string) => `event: log\nid: ${id}\ndata: ${b64(text)}\n\n`;

beforeEach(() => {
  localStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  saveTokens({ access: "a1", refresh: "r1", accessExpiresAt: Date.now() + 60_000 });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("pipeline client", () => {
  it("lists pipelines of one ref", async () => {
    fetchMock.mockResolvedValueOnce(json({ pipelines: [] }));
    await listPipelines(repo, { ref: "refs/heads/main", pageToken: "p2" });
    const u = calledURL();
    expect(u.pathname).toBe("/api/repos/ada/billing/pipelines");
    expect(u.searchParams.get("ref")).toBe("refs/heads/main");
    expect(u.searchParams.get("page_token")).toBe("p2");
  });

  it("sends the Idempotency-Key with retries", async () => {
    fetchMock.mockResolvedValueOnce(json({ id: "p2" }, 201));
    await retryPipeline(repo, "p1", "click-1");
    expect(calledURL().pathname).toBe("/api/repos/ada/billing/pipelines/p1/retry");
    let init = fetchMock.mock.calls[0][1];
    expect(init?.method).toBe("POST");
    expect((init?.headers as Record<string, string>)["Idempotency-Key"]).toBe("click-1");

    fetchMock.mockResolvedValueOnce(json({ id: "j2" }, 201));
    await retryJob(repo, "j1", "click-2");
    expect(calledURL(1).pathname).toBe("/api/repos/ada/billing/jobs/j1/retry");
    init = fetchMock.mock.calls[1][1];
    expect((init?.headers as Record<string, string>)["Idempotency-Key"]).toBe("click-2");
    expect((init?.headers as Record<string, string>)["Authorization"]).toBe("Bearer a1");

    fetchMock.mockResolvedValueOnce(json({ id: "p3" }, 201));
    await runPipeline(repo, "refs/heads/main", "click-3");
    expect(calledURL(2).pathname).toBe("/api/repos/ada/billing/pipelines");
    init = fetchMock.mock.calls[2][1];
    expect(init?.method).toBe("POST");
    expect(init?.body).toBe('{"ref":"refs/heads/main"}');
    expect((init?.headers as Record<string, string>)["Idempotency-Key"]).toBe("click-3");
  });

  it("names a download from an unquoted Content-Disposition", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response("tar", { headers: { "Content-Disposition": "attachment; filename=artifacts.tar.gz" } }),
    );
    const file = await downloadArtifact(repo, "j1", "artifacts.tar.gz");
    expect(calledURL().pathname).toBe("/api/repos/ada/billing/jobs/j1/artifacts/artifacts.tar.gz");
    expect(file.name).toBe("artifacts.tar.gz");
    expect(await file.data.text()).toBe("tar");
  });
});

describe("followJobLog", () => {
  it("follows the log across windows until the end", async () => {
    fetchMock
      .mockResolvedValueOnce(sse(logEvent(3, "abc").slice(0, 10), logEvent(3, "abc").slice(10), "event: more\nid: 3\ndata: {}\n\n"))
      .mockResolvedValueOnce(sse(logEvent(5, "de"), "event: end\nid: 5\ndata: {}\n\n"));
    const got: string[] = [];
    const size = await followJobLog(repo, "j1", {
      onData: (d, next) => got.push(`${new TextDecoder().decode(d)}@${next}`),
    });
    expect(size).toBe(5);
    expect(got).toEqual(["abc@3", "de@5"]);
    expect(calledURL(0).searchParams.get("offset")).toBe("0");
    expect(calledURL(1).searchParams.get("offset")).toBe("3");
    expect(calledURL(0).pathname).toBe("/api/repos/ada/billing/jobs/j1/log");
  });

  it("resumes after an error event and after a cut stream", async () => {
    fetchMock
      .mockResolvedValueOnce(sse(logEvent(2, "ab"), 'event: error\nid: 2\ndata: {"error":"x"}\n\n'))
      .mockResolvedValueOnce(sse(logEvent(4, "cd"))) // cut: no closing event
      .mockResolvedValueOnce(sse("event: end\nid: 4\ndata: {}\n\n"));
    const size = await followJobLog(repo, "j1", { onData: () => {}, retryDelayMs: 0 });
    expect(size).toBe(4);
    expect([0, 1, 2].map((n) => calledURL(n).searchParams.get("offset"))).toEqual(["0", "2", "4"]);
  });

  it("starts from an offset and rejects on an HTTP error", async () => {
    fetchMock.mockResolvedValueOnce(json({ error: "pipelines are not available on this instance" }, 503));
    await expect(followJobLog(repo, "j1", { offset: 7, onData: () => {} })).rejects.toMatchObject({ status: 503 });
    expect(calledURL().searchParams.get("offset")).toBe("7");
  });

  it("stops when aborted", async () => {
    const ctrl = new AbortController();
    fetchMock.mockImplementation(async () => sse(logEvent(1, "a")));
    const p = followJobLog(repo, "j1", { signal: ctrl.signal, onData: () => ctrl.abort(), retryDelayMs: 10_000 });
    await expect(p).rejects.toBeDefined();
  });
});
