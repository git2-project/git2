import type { ReactNode } from "react";
import { errorText } from "../lib/errors";
import type { ApiState } from "../lib/useApi";

export function Loading({ label = "Loading…" }: { label?: string }) {
  return (
    <p className="g2-muted admin-loading" role="status">
      {label}
    </p>
  );
}

export function ErrorView({ error, notFound }: { error: unknown; notFound?: string }) {
  return (
    <p className="g2-error" role="alert">
      {errorText(error, notFound)}
    </p>
  );
}

// Await renders children once state has data, and a loading line or the
// error before that.
export function Await<T>({
  state,
  notFound,
  children,
}: {
  state: ApiState<T>;
  notFound?: string;
  children: (data: T) => ReactNode;
}) {
  if (state.status === "loading") return <Loading />;
  if (state.status === "error") return <ErrorView error={state.error} notFound={notFound} />;
  return <>{children(state.data)}</>;
}
