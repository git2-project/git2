import { getSetupStatus } from "@git2/api";
import { useEffect, useState, type ReactNode } from "react";
import { Navigate } from "react-router-dom";

// SetupGate wraps Admin's sign-in page. On a fresh install nobody can sign
// in yet, so it sends the browser to the setup wizard instead. While the
// status loads, or when it cannot be read, the sign-in page shows as usual:
// once setup is done, that is the page everyone needs.
export function SetupGate({ children }: { children: ReactNode }) {
  const [needsSetup, setNeedsSetup] = useState(false);

  useEffect(() => {
    const ctrl = new AbortController();
    getSetupStatus(ctrl.signal).then(
      (s) => setNeedsSetup(s.needsSetup),
      () => {
        // Unreadable: keep the sign-in page.
      },
    );
    return () => ctrl.abort();
  }, []);

  if (needsSetup) return <Navigate to="/setup" replace />;
  return <>{children}</>;
}
