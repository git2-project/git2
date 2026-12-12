// ApiError is any non-2xx answer from the git2 API. status 0 means the request
// never got an answer (network down, gateway unreachable).
export class ApiError extends Error {
  readonly status: number;
  // reason is a machine-readable cause that some answers carry next to the
  // message, such as a refused merge's `source_moved` (dash-api's 409).
  readonly reason?: string;

  constructor(status: number, message: string, reason?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.reason = reason;
  }
}

export async function errorFrom(res: Response): Promise<ApiError> {
  let message = res.statusText || `HTTP ${res.status}`;
  let reason: string | undefined;
  try {
    const body = (await res.json()) as { error?: unknown; reason?: unknown };
    if (typeof body.error === "string") message = body.error;
    if (typeof body.reason === "string") reason = body.reason;
  } catch {
    // Not a JSON error body; keep the status text.
  }
  return new ApiError(res.status, message, reason);
}
