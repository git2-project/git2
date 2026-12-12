import { ErrorView as SharedErrorView } from "@git2/ui";
import { errorText } from "../lib/errors";

export { Loading } from "@git2/ui";

// ErrorView is @git2/ui's with Admin's texts: admin-api writes its 400 and
// 409 messages for the admin, and a 403 means the admin role is gone.
export function ErrorView({ error, notFound }: { error: unknown; notFound?: string }) {
  return <SharedErrorView error={error} notFound={notFound} describe={errorText} />;
}
