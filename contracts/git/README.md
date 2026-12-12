# git.v1: git-svc contract (reference)

This directory holds no `.proto` files on purpose. The contract of git-svc lives in the [git2-codeplane](https://github.com/git2-project/git2-codeplane) repo, next to its implementation, and is referenced from here so it cannot drift (git2-codeplane ADR 0004).

| | |
|---|---|
| Source | [`proto/git/v1/`](https://github.com/git2-project/git2-codeplane/tree/v0.6.0/proto/git/v1) in git2-codeplane |
| Pinned version | `v0.6.0` |
| Protobuf package | `git.v1` |
| Owner | Git Core lane (Abdullah Akcan) |

## What it contains

- `repository.proto`: `RepositoryService` with `CreateRepository`, `GetRepository`, `FindRepository`, `ListRepositories`, `DeleteRepository`.
- `ref.proto`: `RefService` with `ListBranches` and `ListTags`.
- `commit.proto`: `CommitService` with `GetTree`, `GetBlob`, `GetRawBlob` (a server stream), `ListCommits`, `GetCommit` and `GetArchive` (a server stream): directories, files, history, single commits with their diffs, and a commit's files as a tar archive.
- `bundle.proto`: `BundleService` with `ListAllRepositories`, `CreateBundle` (a server stream) and `RestoreBundle` (a client stream): whole repositories as Git bundles, for backups. It is served on git-svc's backup port only (see "Backups").
- `diff.proto`: `DiffService` with `CompareRefs`: the commits and changes that a merge of one ref into another would bring.
- `operation.proto`: `OperationService` with `CheckMerge`, `MergeBranches` and `DeleteBranch`: whether two branches can be merged, the merge itself (merge commit, squash or fast-forward), and deleting a branch.
- `events.proto`: the domain events `RepositoryCreated`, `RepositoryDeleted` and `RepositoryPushed` (written after every push, merge or branch deletion that changes a ref).

Branches are created, and tags created and deleted, only through `git push`: no RPC does it (git2-codeplane#26).

Every RPC, message and field is documented in the `.proto` files, including validation rules, limits and error codes.

Git clients (clone, fetch, push) do not use gRPC: they reach git-svc's smart HTTP port through the gateway (git2-codeplane ADR 0012).

## Reading repository content

`RefService` and `CommitService` back dash-api's code-browsing endpoints, one RPC per endpoint under `/repos/{owner}/{repo}`:

| dash-api endpoint | git-svc RPC |
|---|---|
| `GET …/branches` | `RefService.ListBranches` |
| `GET …/tags` | `RefService.ListTags` |
| `GET …/tree` | `CommitService.GetTree` |
| `GET …/blob` | `CommitService.GetBlob` |
| `GET …/raw` | `CommitService.GetRawBlob` |
| `GET …/commits` | `CommitService.ListCommits` |
| `GET …/commits/{sha}` | `CommitService.GetCommit` |

dash-api resolves owner and name to a repository ID and checks access before calling, as for `RepositoryService`. It fills three fields of its own contract itself: `Blob.language` (from the file name), `Signature.user` (from the email) and `Branch.protected` (false until WBS-7.1).

ci-svc reads `.git2-ci.yml` with `CommitService.GetBlob`, with `ref` set to the pushed commit's SHA.

- A `ref` that is a full SHA of a commit always means that commit. When no commit has that SHA, it is tried as a branch and then as a tag, so a branch named like a SHA is found; `refs/heads/<name>` always means the branch.
- `GetCommit` (and `CompareRefs`) cut patches at 256 KiB per file and 2 MiB per answer, less when the files' paths are very long; a file whose patch was cut has `truncated = true` and no patch.

The decisions behind these RPCs (ref rules, limits, ordering, and what is left out) are in [git2-codeplane ADR 0013](https://github.com/git2-project/git2-codeplane/blob/v0.6.0/docs/decisions/0013-reading-repository-content.md).

## Merge requests

`DiffService` and `OperationService` back dash-api's merge request endpoints (draft in [`contracts/dash-api/`](../dash-api/README.md)):

| dash-api | git-svc RPC |
|---|---|
| `GET …/compare?base&head` | `DiffService.CompareRefs` |
| `GET …/merge-requests/{number}/diff` | `DiffService.CompareRefs`, with the target branch as `base` and the source branch as `head` |
| `MergeRequest.mergeable` and the merge box | `OperationService.CheckMerge` |
| `POST …/merge-requests/{number}/merge` | `OperationService.MergeBranches` |

- `CompareRefs` is the three-dot diff (`git diff base...head`): the commits after the merge base and the changes from it, at most 250 commits and with `GetCommit`'s file limits. Nothing is stored; every call reads the refs' current commits. `head_sha` and `merge_base_sha` fix the diff, so inline comments can be anchored to them (FR-40).
- git-svc does not decide who may merge. dash-api checks the user's role, the target branch's rules and the approvals before it calls `MergeBranches` (FR-36). A merge does not run the push hook, so branch rules that git-svc applies to pushes (WBS-7.1) do not cover merges.
- `MergeBranches` needs `expected_source_sha`, the source commit the reviewers saw (for example `CheckMergeResponse.source_sha`); if the source has moved, nothing is merged. A target that moved is merged again against its new tip.
- A merge that is not possible is a `MergeStatus` from `CheckMerge` (`CONFLICTS`, `ALREADY_MERGED`, `UNRELATED`), and `FAILED_PRECONDITION` with a `MergeError` detail (the reason, the current SHAs, the conflicting files) from `MergeBranches`. `ABORTED` means the target kept moving; nothing changed and the call may be retried. ADR 0017 maps both to dash-api's `409`.
- Calling `MergeBranches` again with the same request is safe: a merge that already happened answers `MERGE_ERROR_REASON_ALREADY_MERGED`.
- dash-api builds the commit message and sends the author (and optionally a different committer) as `CommitIdentity`; git-svc does not look users up.
- A merge writes `RepositoryPushed` with `pusher_id` set to `merger_id`, so ci-svc starts the target branch's pipeline as for a push.
- `DeleteBranch` deletes a branch, such as the source branch after the merge. It needs `expected_sha`, the commit the user saw (after a merge, `expected_source_sha`), so commits pushed in the meantime are never lost: a branch that moved answers `ABORTED`. It never deletes the default branch (`FAILED_PRECONDITION`). dash-api checks that the user may write to the repository first. The deletion writes `RepositoryPushed` with `pusher_id` set to `user_id` and a `new_sha` of all zeros, like a deleting push.

The decisions are in [git2-codeplane ADR 0017](https://github.com/git2-project/git2-codeplane/blob/v0.6.0/docs/decisions/0017-comparing-and-merging-branches.md).

## Source for CI jobs

`CommitService.GetArchive` gives a CI job the files of the pushed commit. ci-svc calls it with `ref` set to the pushed SHA, and the runner copies the tar into the job's container with Docker's API (git2-runner #19).

- The files are exactly as committed: `.gitattributes` is not applied, there is no `.git` directory, submodules are empty and Git LFS files are their pointers.
- Only a stream that ends with `OK` holds the whole archive.
- git-svc writes at most 8 archives at once. A call over that limit is refused with `UNAVAILABLE` before any message and is not queued; the caller tries it again after a pause.
- The content is whatever was pushed, so it is never extracted on the runner's host.

The decisions are in [git2-codeplane ADR 0016](https://github.com/git2-project/git2-codeplane/blob/v0.6.0/docs/decisions/0016-commit-archives-for-ci-jobs.md).

## Backups

`BundleService` copies every repository out of git-svc as a Git bundle, and back in on restore. It produces the `repositories/<repo-id>.bundle` files of git2-deploy's snapshot format ([`contracts/backup/`](../backup/README.md)).

- Only backup-svc and `git2ctl restore` may call it. It reads repositories whatever their owner, so the gateway and dash-api must never call it.
- A backup runs `pg_dump` first, then `ListAllRepositories` and one `CreateBundle` per repository. A restore loads the database first, then calls `RestoreBundle` per bundle.
- It is served on a port of its own, git-svc's backup port (`GIT2_GITSVC_BACKUP_ADDR`, usually `:9091`), with the health service only; the main gRPC port (`:9090`) does not serve it. Unless that variable is set, git-svc does not serve `BundleService` at all. Only backup-svc and `git2ctl restore` should be able to reach that port. The port alone separates nothing: in Compose, every service on a network can reach every port of git-svc on it, so `GIT2_GITSVC_BACKUP_ADDR` must listen on a network that only git-svc, backup-svc and the restore share; in Helm, a NetworkPolicy opens it to them alone ([ADR 0015](https://github.com/git2-project/git2-codeplane/blob/v0.6.0/docs/decisions/0015-backups-as-git-bundles.md), "A port of its own").
- `RestoreBundle` refuses a bundle larger than git-svc's restore limit (`GIT2_GITSVC_MAX_RESTORE_SIZE`, 10 GiB by default) with `RESOURCE_EXHAUSTED` and keeps nothing; raise the limit and send the bundle again.

The decisions are in [git2-codeplane ADR 0015](https://github.com/git2-project/git2-codeplane/blob/v0.6.0/docs/decisions/0015-backups-as-git-bundles.md).

## Using it

**Go services** import the generated code, which is committed in git2-codeplane:

```sh
go get github.com/git2-project/git2-codeplane@v0.6.0
```

```go
import gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"

repos := gitv1.NewRepositoryServiceClient(conn)
refs := gitv1.NewRefServiceClient(conn)
commits := gitv1.NewCommitServiceClient(conn)
diffs := gitv1.NewDiffServiceClient(conn)
operations := gitv1.NewOperationServiceClient(conn)
bundles := gitv1.NewBundleServiceClient(backupConn) // backup port; backup-svc and git2ctl restore only
```

**Mocks and other languages** generate straight from the pinned tag with buf:

```sh
buf generate "https://github.com/git2-project/git2-codeplane.git#tag=v0.6.0,subdir=proto"
```

**Events** are written to git-svc's outbox, and its relay delivers each one to the services subscribed to its type through `events.v1.EventSink` ([`contracts/events/`](../events/README.md)):
- The event type is the full message name, e.g. `git.v1.RepositoryCreated`.
- The payload is canonical protobuf JSON; decode it with `protojson.Unmarshal` into the matching message.
- Delivery is at least once, so consumers must be idempotent.

## Changing it

1. Open a PR in git2-codeplane that changes `proto/git/v1/` together with the implementation.
2. Every affected owner approves it.
3. After merge, a new tag is cut and the version above is bumped in a PR to this repo.

Do not add `.proto` files for `git.v1` to this directory.
