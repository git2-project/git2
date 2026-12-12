# dash-api: public REST contract of the Dash plane

| | |
|---|---|
| Spec | [`openapi.yaml`](openapi.yaml) (OpenAPI 3.1) |
| Version | `0.1.0-draft` (WBS-1.1, contracts v0) |
| Owner | Dash lane (Bilge Bostanbaşı) |
| Served at | `/api` behind the gateway, next to auth-svc's `/api/auth` |

## Status

| Group | State | Needed by |
|---|---|---|
| Repositories | Complete for v0 | WBS-5.1 / 6.1, W2 |
| Code browsing: branches, tags, tree, blob, raw, commits | Complete for v0 | WBS-6.1, W2–W3 |
| Merge requests, compare, approvals, merge | Complete for v0; comments are a draft (FR-40) | WBS-8.2, M3 |
| Issues, labels, milestones, notifications | Draft | WBS-9.1, W5 |
| Pipelines, jobs, job logs, artifacts | Complete for v0, on `ci.v1` | WBS-10.5, M3 |

Draft operations fix the shape only; they still lack error responses (the 12 `operation-4xx-response` lint warnings; the 13th, `info-license`, goes away once the project picks a license) and will change.

## What it depends on

- **auth-svc** issues the bearer token and owns users; organizations come with WBS-3.1.
- **git-svc** (`git.v1`, [git2-codeplane](https://github.com/git2-project/git2-codeplane)): see [`contracts/git/README.md`](../git/README.md) for the RPCs and the pinned version. Code browsing uses the read RPCs for refs, trees, blobs, commits and diffs (git2-project/git2-codeplane#8); merge requests use `DiffService.CompareRefs` for their commits and changes, and `OperationService.CheckMerge` and `MergeBranches` to merge (git2-project/git2-codeplane#27, #28). git-svc does not decide who may merge; dash-api does, before it calls `MergeBranches`.
- **ci-svc** (`ci.v1`, [git2-runner](https://github.com/git2-project/git2-runner)): see [`contracts/ci/README.md`](../ci/README.md). Pipelines use `ListPipelines`, `GetPipeline`, `CancelPipeline`, `TriggerPipeline` (manual runs: of a branch's or tag's newest commit, read with git-svc's `ListCommits`, and of the same commit for "run again"), `GetJob`, `RetryJob`, `StreamJobLog`, `ListArtifacts` and `DownloadArtifact`. ci-svc knows repositories only by ID and checks nothing, so dash-api also checks that a pipeline or job in the URL belongs to the repository in the URL (otherwise `404`). Without `CI_SVC_GRPC_ADDR` the pipeline operations answer `503`.
- **gateway** authenticates every `/api/*` request (token valid, not expired or revoked, user not disabled), answers `401` itself and forwards the caller's ID. It does no authorization.
- The gateway, git-svc and ci-svc do not check repository access, so **dash-api checks it on every call** (a repository the caller cannot read is a `404`).

## Lint and mock

From this directory, with Node 22 and pnpm:

```bash
pnpm dlx --package=@redocly/cli@1.25.15 redocly lint openapi.yaml
pnpm dlx --package=@stoplight/prism-cli@5.12.0 prism mock -p 4010 openapi.yaml       # fixed example data
pnpm dlx --package=@stoplight/prism-cli@5.12.0 prism mock -d -p 4010 openapi.yaml    # random data each call
```

The mock checks requests against the spec: no bearer token gives `401`, a missing `path` on `/blob` gives `400`.

To build Dash against the mock while signing in with the real auth-svc:

```bash
cd web
GIT2_DASH_MOCK_URL=http://127.0.0.1:4010 pnpm dev
```

The Dash dev server then sends `/api/auth/*` to the Go server and every other `/api/*` to the mock.

## Open questions for v0

1. **URL prefix and versioning**: `/api/repos` (like `/api/auth`) or `/api/v1/repos`?
2. **Owners**: users and organizations share one namespace (`/repos/{owner}/{repo}`); organizations depend on WBS-3.1.
3. **Repository permissions**: settled by [`docs/design/repo-access-v0.md`](../../docs/design/repo-access-v0.md). dash-api stores grants in `dash_api`; levels are `read`, `write` and `maintain`, from the owner, direct grants, team grants (teams from auth-svc) and visibility. `maintain` is not the instance `admin` role.
4. **Visibility**: settled by the same note. `private` (default) or `internal`, stored in `dash_api`, not in `git.v1`; `public` is not in v0.
5. **Pipeline statuses**: settled. `PipelineStatus`, `JobStatus` and `FailureReason` are `ci.v1`'s enums in lower case.
6. **Downloads**: `/raw` needs the bearer header, which a plain `<a>` or `<img>` cannot send. Agreed with Platform (Ceyda) for v0: Dash fetches the bytes and opens them as a Blob URL, files over 10 MiB answer `413`, and dash-api sets the download headers (`attachment`, `nosniff`, a `sandbox` CSP, `private` caching). The same applies to `streamJobLog`: `EventSource` cannot send the header either, so Dash reads the stream with `fetch`, and each request follows the log for at most 25 seconds before it tells Dash to ask again from an offset. Artifacts follow the same rules as `/raw` (`downloadJobArtifact`, 10 MiB). A download must also finish inside the 30-second request timeout (dash-api's router and the gateway's `APITimeout`): a 10 MiB file needs about 350 KB/s, and on a slower link it is cut. The cut is never a short file that looks complete, but the user sees a failed download. The gateway does not bound a stalled stream separately until git2-deploy#27. Still open: a short-lived signed URL (`?exp=…&sig=…`) for large files and images, and whether the gateway or dash-api verifies it.
7. **Commit authors** (for Identity, Beste): `Signature.user` is the git2 account whose email matches the commit's email. Anyone can write any email into a commit, so the match is only as trustworthy as auth-svc's emails. While an email can be set without being verified, a user can make their commits show another account, or put their own account on someone else's commits. GitHub links only verified emails. Fine for v0. Open: does auth-svc verify emails, and should dash-api match only verified ones? A batch `FindByEmails` would also replace today's one lookup per distinct email.

## Changing it

Contract changes go through a PR approved by every affected owner: Git core (Abdullah) for anything backed by git-svc, Pipelines (Osman) for pipelines, Admin & Identity (Zarif) for auth and owners, Platform (Ceyda) for gateway routing.
