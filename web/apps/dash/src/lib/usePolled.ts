import { ApiError } from "@git2/api";
import { useEffect, useRef, useState } from "react";
import type { ApiState } from "./useApi";

export interface Polled<T> {
  state: ApiState<T>;
  // reload asks again now.
  reload: () => void;
  // replace shows data, such as the answer of an action, until the next load.
  replace: (data: T) => void;
}

// usePolled is useApi for things that change on their own, such as a
// running pipeline: after each answer it asks again after every(data)
// milliseconds, or stops when every returns null. A failed refresh keeps the
// data on screen and tries again later; only a failed first load shows the
// error.
export function usePolled<T>(
  load: (signal: AbortSignal) => Promise<T>,
  deps: readonly unknown[],
  every: (data: T) => number | null,
): Polled<T> {
  const [state, setState] = useState<ApiState<T>>({ status: "loading" });
  const [tick, setTick] = useState(0);
  const latest = useRef<T | undefined>(undefined);

  useEffect(() => {
    latest.current = undefined;
    setState({ status: "loading" });
    // deps are the caller's, as with useEffect.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  useEffect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const again = (ms: number | null) => {
      if (ms !== null) timer = setTimeout(() => setTick((t) => t + 1), ms);
    };
    load(ctrl.signal).then(
      (data) => {
        if (ctrl.signal.aborted) return;
        latest.current = data;
        setState({ status: "ok", data });
        again(every(data));
      },
      (err: unknown) => {
        if (ctrl.signal.aborted) return;
        const prev = latest.current;
        if (prev !== undefined) {
          again(every(prev));
          return;
        }
        setState({ status: "error", error: err instanceof ApiError ? err : new ApiError(0, String(err)) });
      },
    );
    return () => {
      ctrl.abort();
      clearTimeout(timer);
    };
    // deps are the caller's; tick asks again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);

  return {
    state,
    reload: () => setTick((t) => t + 1),
    replace: (data: T) => {
      latest.current = data;
      setState({ status: "ok", data });
    },
  };
}
