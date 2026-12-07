import { ApiError } from "@git2/api";
import type { ReactNode } from "react";
import type { ApiState } from "./useApi";

export function Loading({ label = "Loading…" }: { label?: string }) {
  return (
    <p className="g2-muted g2-loading" role="status">
      {label}
    </p>
  );
}

// describeError is the default text for a failed load. A resource the
// caller may not see is a 404 too, so "not found" never says whether it
// exists. An app whose API writes its own messages for people passes its
// own describe (Admin's errorText).
export function describeError(error: unknown, notFound?: string): string {
  if (!(error instanceof ApiError)) return "Something went wrong on the server. Try again in a moment.";
  if (error.status === 404) return notFound ?? "Not found.";
  if (error.status === 0) return "git2 could not be reached. Check your connection and try again.";
  if (error.status >= 500) return "Something went wrong on the server. Try again in a moment.";
  return error.message;
}

export type Describe = (error: unknown, notFound?: string) => string;

export function ErrorView({
  error,
  notFound,
  describe = describeError,
}: {
  error: unknown;
  notFound?: string;
  describe?: Describe;
}) {
  return (
    <p className="g2-error" role="alert">
      {describe(error, notFound)}
    </p>
  );
}

// Await renders children once state has data, and a loading line or the
// error before that.
export function Await<T>({
  state,
  notFound,
  describe,
  children,
}: {
  state: ApiState<T>;
  notFound?: string;
  describe?: Describe;
  children: (data: T) => ReactNode;
}) {
  if (state.status === "loading") return <Loading />;
  if (state.status === "error") return <ErrorView error={state.error} notFound={notFound} describe={describe} />;
  return <>{children(state.data)}</>;
}
