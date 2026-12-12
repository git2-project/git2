import { request } from "./client";
import type { components, operations } from "./generated/dash-api";
import {
  fileNameFrom,
  getJSON,
  page,
  repoPath,
  url,
  type PageOptions,
  type RawFile,
  type RepoName,
} from "./repos";

// Client for dash-api's pipeline endpoints (WBS-10.5): pipelines, jobs, live
// job logs and artifacts, all under one repository.

type Schemas = components["schemas"];

export type Pipeline = Schemas["Pipeline"];
export type PipelineSummary = Schemas["PipelineSummary"];
export type PipelineStatus = Schemas["PipelineStatus"];
export type Stage = Schemas["Stage"];
export type Job = Schemas["Job"];
export type JobDetail = Schemas["JobDetail"];
export type JobStatus = Schemas["JobStatus"];
export type FailureReason = Schemas["FailureReason"];
export type Artifact = Schemas["Artifact"];
export type PipelinePage = operations["listPipelines"]["responses"][200]["content"]["application/json"];

function jobPath(name: RepoName, id: string, rest = ""): string {
  return repoPath(name, `/jobs/${encodeURIComponent(id)}${rest}`);
}

function pipelinePath(name: RepoName, id: string, rest = ""): string {
  return repoPath(name, `/pipelines/${encodeURIComponent(id)}${rest}`);
}

// listPipelines lists pipelines newest first. ref is a full ref name, such
// as refs/heads/main; without it every ref is listed.
export function listPipelines(name: RepoName, opts: PageOptions & { ref?: string } = {}): Promise<PipelinePage> {
  return getJSON(url(repoPath(name, "/pipelines"), { ref: opts.ref, ...page(opts) }), opts.signal);
}

export function getPipeline(name: RepoName, id: string, signal?: AbortSignal): Promise<Pipeline> {
  return getJSON(url(pipelinePath(name, id)), signal);
}

// runPipeline starts a pipeline for the newest commit of a branch or tag
// (a full ref name, such as refs/heads/main); it needs write access. See
// retryPipeline for idempotencyKey.
export async function runPipeline(name: RepoName, ref: string, idempotencyKey: string): Promise<Pipeline> {
  const res = await request(url(repoPath(name, "/pipelines")), {
    method: "POST",
    auth: true,
    body: { ref },
    headers: { "Idempotency-Key": idempotencyKey },
  });
  return (await res.json()) as Pipeline;
}

// cancelPipeline needs write access. Running jobs may still show running
// for a few seconds, until their runner has stopped them.
export async function cancelPipeline(name: RepoName, id: string): Promise<Pipeline> {
  const res = await request(url(pipelinePath(name, id, "/cancel")), { method: "POST", auth: true });
  return (await res.json()) as Pipeline;
}

// retryPipeline starts a new pipeline for the same ref and commit; it needs
// write access. idempotencyKey is made once per click and sent again when
// the call is repeated, so a repeat never starts a second pipeline.
export async function retryPipeline(name: RepoName, id: string, idempotencyKey: string): Promise<Pipeline> {
  const res = await request(url(pipelinePath(name, id, "/retry")), {
    method: "POST",
    auth: true,
    headers: { "Idempotency-Key": idempotencyKey },
  });
  return (await res.json()) as Pipeline;
}

export function getJob(name: RepoName, id: string, signal?: AbortSignal): Promise<JobDetail> {
  return getJSON(url(jobPath(name, id)), signal);
}

// retryJob runs a finished job again as a new attempt; it needs write
// access. See retryPipeline for idempotencyKey.
export async function retryJob(name: RepoName, id: string, idempotencyKey: string): Promise<JobDetail> {
  const res = await request(url(jobPath(name, id, "/retry")), {
    method: "POST",
    auth: true,
    headers: { "Idempotency-Key": idempotencyKey },
  });
  return (await res.json()) as JobDetail;
}

export async function listArtifacts(name: RepoName, jobId: string, signal?: AbortSignal): Promise<Artifact[]> {
  const body = await getJSON<{ artifacts: Artifact[] }>(url(jobPath(name, jobId, "/artifacts")), signal);
  return body.artifacts;
}

// downloadArtifact fetches an artifact's bytes, for a Blob URL, like
// getRaw. Artifacts over 10 MiB answer 413.
export async function downloadArtifact(
  name: RepoName,
  jobId: string,
  artifact: string,
  signal?: AbortSignal,
): Promise<RawFile> {
  const res = await request(url(jobPath(name, jobId, `/artifacts/${encodeURIComponent(artifact)}`)), {
    auth: true,
    signal,
  });
  return { name: fileNameFrom(res) ?? artifact, data: await res.blob() };
}

export interface FollowLogOptions {
  // Byte offset to start from; 0 by default.
  offset?: number;
  // Stops following; followJobLog then rejects with the abort reason.
  signal?: AbortSignal;
  // Called with each piece of the log and the offset after it. A piece may
  // end inside a UTF-8 character: decode with a streaming TextDecoder.
  onData: (data: Uint8Array, nextOffset: number) => void;
  // How long to wait before asking again after an error event or a cut
  // stream; 2 s by default.
  retryDelayMs?: number;
}

type LogEvent = { event: string; id?: number; data: string };

// MIN_WINDOW_MS is the least time between two windows that end in "more".
const MIN_WINDOW_MS = 1000;

// followJobLog follows a job's log until the job has finished and every
// byte arrived, and resolves with the log's size. dash-api ends each request
// within 30 s with "more"; followJobLog then asks again from the offset it
// got, so the caller sees one unbroken log. An HTTP error (404, 503 without
// CI, …) rejects; a stream that breaks is resumed after retryDelayMs.
export async function followJobLog(name: RepoName, jobId: string, opts: FollowLogOptions): Promise<number> {
  const { signal, onData, retryDelayMs = 2000 } = opts;
  let offset = opts.offset ?? 0;
  for (;;) {
    const started = Date.now();
    const res = await request(url(jobPath(name, jobId, "/log"), { offset }), { auth: true, signal });
    let outcome: "end" | "more" | "retry" = "retry";
    try {
      for await (const ev of readEvents(res)) {
        if (ev.event === "log" && ev.id !== undefined) {
          onData(decodeBase64(ev.data), ev.id);
          offset = ev.id;
        } else if (ev.event === "end" || ev.event === "more") {
          if (ev.id !== undefined) offset = ev.id;
          outcome = ev.event;
          break;
        } else if (ev.event === "error") {
          if (ev.id !== undefined) offset = ev.id;
          break;
        }
      }
    } catch (err) {
      // The connection broke. Leave on an abort; otherwise resume.
      if (signal?.aborted) throw err;
    }
    if (outcome === "end") return offset;
    if (outcome === "retry") await delay(retryDelayMs, signal);
    // A window lasts up to 25 s; one that ended at once (a proxy, a
    // misbehaving server) must not turn into a loop of requests.
    else if (Date.now() - started < MIN_WINDOW_MS) await delay(MIN_WINDOW_MS, signal);
  }
}

// readEvents parses a text/event-stream body into events.
async function* readEvents(res: Response): AsyncGenerator<LogEvent> {
  if (!res.body) return;
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "";
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) return;
      buf += value.replace(/\r\n?/g, "\n");
      let end: number;
      while ((end = buf.indexOf("\n\n")) >= 0) {
        const block = buf.slice(0, end);
        buf = buf.slice(end + 2);
        const ev = parseEvent(block);
        if (ev) yield ev;
      }
    }
  } finally {
    reader.cancel().catch(() => {});
  }
}

function parseEvent(block: string): LogEvent | undefined {
  const ev: LogEvent = { event: "message", data: "" };
  const data: string[] = [];
  for (const line of block.split("\n")) {
    if (line === "" || line.startsWith(":")) continue;
    const colon = line.indexOf(":");
    const field = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? "" : line.slice(colon + 1).replace(/^ /, "");
    if (field === "event") ev.event = value;
    else if (field === "data") data.push(value);
    else if (field === "id" && /^\d+$/.test(value)) ev.id = Number(value);
  }
  ev.data = data.join("\n");
  return data.length > 0 || ev.event !== "message" ? ev : undefined;
}

function decodeBase64(s: string): Uint8Array {
  const bin = atob(s);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function delay(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const t = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(t);
      reject(signal?.reason);
    };
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}
