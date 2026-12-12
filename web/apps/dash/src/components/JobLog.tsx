import { ApiError, followJobLog, type RepoName } from "@git2/api";
import { memo, useEffect, useRef, useState } from "react";
import { AnsiLog, type Line } from "../lib/ansi";
import { ErrorView } from "./Status";

// JobLog follows a job's log live (FR-56) and shows it with its colours.
// It keeps the view at the bottom while "Follow" is on; scrolling up turns
// it off, so a reader is not pulled away from what they read.
export function JobLog({
  name,
  jobId,
  waiting,
  onEnd,
}: {
  name: RepoName;
  jobId: string;
  // The job waits for a runner: an empty log says so.
  waiting: boolean;
  // Called once the job has finished and the whole log arrived.
  onEnd?: () => void;
}) {
  const [log, setLog] = useState(() => new AnsiLog());
  const [, setVersion] = useState(0);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<ApiError | null>(null);
  const [follow, setFollow] = useState(true);
  const box = useRef<HTMLPreElement>(null);
  const endRef = useRef(onEnd);
  endRef.current = onEnd;

  useEffect(() => {
    const next = new AnsiLog();
    const decoder = new TextDecoder();
    const ctrl = new AbortController();
    setLog(next);
    setDone(false);
    setError(null);
    followJobLog(name, jobId, {
      signal: ctrl.signal,
      onData: (data) => {
        next.push(decoder.decode(data, { stream: true }));
        setVersion((v) => v + 1);
      },
    }).then(
      () => {
        next.push(decoder.decode());
        setVersion((v) => v + 1);
        setDone(true);
        endRef.current?.();
      },
      (err: unknown) => {
        if (ctrl.signal.aborted) return;
        setError(err instanceof ApiError ? err : new ApiError(0, String(err)));
      },
    );
    return () => ctrl.abort();
  }, [name, jobId]);

  useEffect(() => {
    const el = box.current;
    if (follow && el) el.scrollTop = el.scrollHeight;
  });

  const onScroll = () => {
    const el = box.current;
    if (!el) return;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (atBottom !== follow) setFollow(atBottom);
  };

  // The line after the last newline is empty until more output comes.
  const lines = log.lines.length > 1 && log.lines[log.lines.length - 1].length === 0 ? log.lines.slice(0, -1) : log.lines;
  const empty = lines.length === 1 && lines[0].length === 0;

  return (
    <div className="dash-log-box">
      <div className="dash-log-toolbar">
        <span className="g2-muted">{done ? "Log complete" : "Live"}</span>
        <label>
          <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} /> Follow
        </label>
      </div>
      {error && <ErrorView error={error} notFound="This job does not exist." />}
      <pre className="dash-log" ref={box} onScroll={onScroll} aria-label="Job log" tabIndex={0}>
        {empty ? (
          <span className="g2-muted">{waiting ? "Waiting for a runner…" : done ? "This job printed nothing." : "…"}</span>
        ) : (
          lines.map((line, i) => <LogLine key={i} n={i + 1} line={line} />)
        )}
      </pre>
    </div>
  );
}

// A finished line keeps its identity in AnsiLog, so memo renders only new
// and changed lines.
const LogLine = memo(function LogLine({ n, line }: { n: number; line: Line }) {
  return (
    <div className="dash-log-line">
      <span className="dash-log-n" aria-hidden="true">
        {n}
      </span>
      <span>
        {line.map((s, i) =>
          s.style ? (
            <span key={i} className={s.style}>
              {s.text}
            </span>
          ) : (
            s.text
          ),
        )}
      </span>
    </div>
  );
});
