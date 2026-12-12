import { getSetupStatus } from "@git2/api";
import { useEffect, useState, type ReactNode } from "react";
import { Navigate } from "react-router-dom";
import { Loading } from "./Status";

type State = "checking" | "setup" | "sign-in";

// SetupGate wraps Admin's sign-in page. On a fresh install nobody can sign
// in yet, so it sends the browser to the setup wizard instead. While the
// status loads it shows a loading line, so a fresh install does not flash
// the sign-in form first (#98 review). When the status cannot be read, the
// sign-in page shows: once setup is done, that is the page everyone needs.
export function SetupGate({ children }: { children: ReactNode }) {
  const [state, setState] = useState<State>("checking");

  useEffect(() => {
    const ctrl = new AbortController();
    getSetupStatus(ctrl.signal).then(
      (s) => setState(s.needsSetup ? "setup" : "sign-in"),
      () => {
        if (!ctrl.signal.aborted) setState("sign-in");
      },
    );
    return () => ctrl.abort();
  }, []);

  if (state === "checking") return <Loading />;
  if (state === "setup") return <Navigate to="/setup" replace />;
  return <>{children}</>;
}
