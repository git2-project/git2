import { request } from "./client";
import type { components, operations } from "./generated/admin-api";

// Client for admin-api (contracts/admin-api/openapi.yaml). Every call needs
// the admin instance role; the server checks it on each request, so a 403
// can come at any time, for example after another admin demoted the caller.
// Every type comes from the generated file, so a contract change shows up
// here as a type error.

type Schemas = components["schemas"];

export type InstanceRole = Schemas["InstanceRole"];
export type TeamRole = Schemas["TeamRole"];
export type AdminUser = Schemas["AdminUser"];
export type AdminUserDetail = Schemas["AdminUserDetail"];
export type UpdateUserRequest = Schemas["UpdateUserRequest"];
// role has a default in the contract, so the generated type marks it
// required; the server makes a "user" when it is left out.
export type CreateUserRequest = Omit<Schemas["CreateUserRequest"], "role"> &
  Partial<Pick<Schemas["CreateUserRequest"], "role">>;

type Ok<Op extends keyof operations> = operations[Op] extends {
  responses: { 200: { content: { "application/json": infer T } } };
}
  ? T
  : never;

export type UserPage = Ok<"listUsers">;

export interface ListUsersOptions {
  // Case-insensitive prefix of the username or the email.
  query?: string;
  role?: InstanceRole;
  active?: boolean;
  pageSize?: number;
  pageToken?: string;
  signal?: AbortSignal;
}

type Query = Record<string, string | number | boolean | undefined>;

function url(path: string, query: Query = {}): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== "") params.set(key, String(value));
  }
  const qs = params.toString();
  return `/api/admin${path}${qs ? `?${qs}` : ""}`;
}

async function send<T>(path: string, method: string, body: unknown): Promise<T> {
  const res = await request(path, { method, body, auth: true });
  return (await res.json()) as T;
}

// listUsers lists users, oldest first, a page at a time.
export async function listUsers(opts: ListUsersOptions = {}): Promise<UserPage> {
  const path = url("/users", {
    q: opts.query,
    role: opts.role,
    active: opts.active,
    page_size: opts.pageSize,
    page_token: opts.pageToken,
  });
  const res = await request(path, { auth: true, signal: opts.signal });
  return (await res.json()) as UserPage;
}

// getUser returns one user with their teams.
export async function getUser(id: string, signal?: AbortSignal): Promise<AdminUserDetail> {
  const res = await request(url(`/users/${encodeURIComponent(id)}`), { auth: true, signal });
  return (await res.json()) as AdminUserDetail;
}

// createUser creates an account with an initial password. A bad email,
// username or password is a 400 and a taken one a 409, both with a message
// to show.
export function createUser(body: CreateUserRequest): Promise<AdminUser> {
  return send(url("/users"), "POST", body);
}

// updateUser changes the email or role, or disables or enables the account.
// Disabling ends every session of the user at once. A 409 says why the
// change was refused (the caller's own account, the last admin, a taken
// email). After a 5xx part of the change may be saved: read the user again.
export function updateUser(id: string, body: UpdateUserRequest): Promise<AdminUser> {
  return send(url(`/users/${encodeURIComponent(id)}`), "PATCH", body);
}

export type AuditEntry = Schemas["AuditEntry"];
export type AuditPage = Ok<"listAuditLog">;

export interface ListAuditLogOptions {
  // The actor's username.
  actor?: string;
  // An action such as "user.disable", or a prefix ending in "." ("user.").
  action?: string;
  objectType?: string;
  objectId?: string;
  // RFC 3339 times: from inclusive, to exclusive.
  from?: string;
  to?: string;
  pageSize?: number;
  pageToken?: string;
  signal?: AbortSignal;
}

// listAuditLog reads the audit log of admin actions, newest first, a page at
// a time (FR-68). The log has no write calls.
export async function listAuditLog(opts: ListAuditLogOptions = {}): Promise<AuditPage> {
  const path = url("/audit-log", {
    actor: opts.actor,
    action: opts.action,
    object_type: opts.objectType,
    object_id: opts.objectId,
    from: opts.from,
    to: opts.to,
    page_size: opts.pageSize,
    page_token: opts.pageToken,
  });
  const res = await request(path, { auth: true, signal: opts.signal });
  return (await res.json()) as AuditPage;
}

export type InstanceSettingsView = Schemas["InstanceSettingsView"];
export type UpdateInstanceSettingsRequest = Schemas["UpdateInstanceSettingsRequest"];

// getSettings reads the instance settings (FR-65), with GIT2_EXTERNAL_URL
// read-only.
export async function getSettings(signal?: AbortSignal): Promise<InstanceSettingsView> {
  const res = await request(url("/settings"), { auth: true, signal });
  return (await res.json()) as InstanceSettingsView;
}

// updateInstanceSettings changes the instance section; admin-api audits it.
export function updateInstanceSettings(body: UpdateInstanceSettingsRequest): Promise<InstanceSettingsView> {
  return send(url("/settings/instance"), "PATCH", body);
}
