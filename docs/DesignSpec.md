# Software Engineering — Software Design Specification

## Cover Page

| Field | Details |
|---|---|
| **Course** | BLG 411E Software Engineering |
| **Report name** | Software Design Specification (Software Design Report, WBS-18.6) |
| **Project title** | git2: A Self-Hosted Git Platform |
| **Group name / number** | feastLabs |
| **Group members** | Osman Yahya Akıncı (150230106), Abdullah Akcan (150220051), Bilge Bostanbaşı (150230081), Ceyda Akın (150220096), Zarif Beste Süner (150220085) |
| **Instructor** | Tolga Ovatman, Ayşe Tosun Kühn |
| **Editor** | Abdullah Akcan |
| **Submission date** | — (draft) |
| **Document version** | 0.2 (draft of 11 Dec 2026) |

> **Draft.** This is the skeleton of the combined design document. Only **Section 3.1, Pipelines (CI)**, and **Section 3.3, Git core**, are written. Each part marked *Draft* waits for its owner; the editor merges the lane sections, writes the shared parts and renumbers.
>
> Lane sections written so far for the Software Design Report (#79):
> - Pipelines (CI): Section 3.1 below, brought up to date on 11 Dec from git2-runner `docs/reports/software-design-ci.md` (git2-runner #63).
> - Dash: `docs/reports/software-design-dash.md` (#85).
> - Platform & Backup: git2-deploy #39, `docs/reports/software-design-platform.md`.
> - Git core: Section 3.3 below, written on 11 Dec from git2-codeplane's ADRs and `main`.
> - Admin & Identity: not linked yet.

---

## Contents

1. Introduction
2. System overview
3. Lane designs
   - 3.1 Pipelines (CI): ci-svc and git2-runner
   - 3.2 Platform & Backup
   - 3.3 Git core: git-svc and the git2 CLI
   - 3.4 Dash
   - 3.5 Admin & Identity
4. Cross-cutting design
5. Requirements traceability
6. Change log

---

## 1. Introduction

### 1.1 Purpose

*Draft (editor).* What this document is for and who reads it.

### 1.2 Scope

*Draft (editor).* The v1 system of the Charter and Project Plan v1.1, and what is left out.

### 1.3 Definitions

*Draft (editor).* The Requirements Specification's terms, plus the design terms used here: outbox, inbox, relay, lease, replica.

### 1.4 References

*Draft (editor).* The Charter, Project Plan v1.1, Requirements Specification v1.1, Requirements Analysis, the contracts in `contracts/`, and each repository's ADRs.

### 1.5 Document overview

*Draft (editor).*

---

## 2. System overview

### 2.1 Architecture

*Draft (editor).* Every service, the two planes (Dash for developers, Admin for administrators), the gateway as the only public entry, one PostgreSQL schema per service, and Redis for signals and sessions. Figure 3.1-1 shows the CI lane's view of the system and can be a starting point.

### 2.2 Deployment view

*Draft (Platform & Backup).* Compose and Helm, which ports are published, and where build hosts sit.

### 2.3 Events between services

*Draft (editor).* Outboxes, `events.v1.EventSink`, relays, at-least-once delivery, and who subscribes to what. The CI lane's part is in 3.1.4 and 3.1.5; git-svc's outbox and relay are in 3.3.3 and 3.3.5.

### 2.4 Decisions that bind several lanes

*Draft (editor).*

---

## 3. Lane designs

Each lane's section has the same parts, agreed in #79: purpose and scope, architecture, data design, interface design, dynamic behaviour, quality attributes, and what is still to build.

### 3.1 Pipelines (CI): ci-svc and git2-runner

Owner: Osman Yahya Akıncı. This section describes the design **as built** in git2-runner on 11 Dec 2026: release `v0.5.0`, plus health and metrics from git2-runner #69 (approved, not merged yet). It meets FR-50 to FR-62, FR-66, FR-67, FR-07 and FR-80 (for ci-svc and git2-runner), and UC-21, UC-22, UC-23 and UC-28. Section 3.1.8 traces each requirement to the design and to its test case in the Test Specification.

ADR numbers in this section are git2-runner's (`docs/decisions/`).

#### 3.1.1 Purpose and scope

The CI lane turns a push into a **pipeline**: the jobs described in the repository's `.git2-ci.yml`, run stage by stage, each in a fresh container on a build host, with a live log and a final status that Dash shows on merge requests. The lane owns two programs, both in the git2-runner repository:

- **ci-svc**, the control plane, runs next to the other git2 services;
- **git2-runner**, the agent, runs on build hosts.

Out of scope here: the pipeline pages in Dash (WBS-10.5, Dash lane) and the runner screens in the console (WBS-11.1, Admin lane). They are clients of the interfaces in 3.1.4.

#### 3.1.2 Architecture

![git2 system map: the user, the git2 server with gateway, git-svc, dash-api and admin-api, ci-svc, PostgreSQL, Redis and the bucket, and the build host with git2-runner and the job container. Arrows show what each connection carries.](images/design-ci-system-map.svg)

*Figure 3.1-1. Where the CI lane runs and what each connection carries. Arrows point from the caller.*

**Components**

| Component | Responsibility | State it holds |
|---|---|---|
| ci-svc | Reads `.git2-ci.yml`, creates pipelines and jobs, queues jobs, leases them to runners, stores logs, results and encrypted CI secrets, stores artifacts, publishes events, reports its health and metrics | None of its own: everything is in PostgreSQL and the bucket. It runs as one or more identical replicas |
| git2-runner | Asks for a job, fetches the commit's files, runs the script in a container, streams the log with secrets masked, uploads artifacts, reports the result | Only its runner token, in a 0600 config file |
| PostgreSQL, schema `ci_svc` | Source of truth: pipelines, jobs, the job queue, logs, runners, secrets, artifact records, the event inbox and outbox | Backed up nightly with the rest of git2 |
| Instance bucket, prefix `ci/` | Artifact archives | Backed up with the bucket |
| Redis (shared) | Wake-up signals for waiting runners and live-log followers, rate-limit counters | Nothing durable: it may be empty at any time |

**Why two programs.** A build host runs code that any pusher wrote. If it held the database password or the secrets key, one malicious `.git2-ci.yml` could read every secret of every repository. So only ci-svc has them, and a runner holds nothing but its own token (ADR 0002). A compromised build host leaks at most the secrets of the jobs it ran. The split also lets runners go wherever there is build capacity, with outbound network access only, and keeps all state behind ci-svc, where the backup covers it. GitLab and GitHub Actions use the same split.

**Three ports**

| Port | Serves | Who reaches it | Authentication |
|---|---|---|---|
| 9090, internal gRPC | `PipelineService`, `RunnerAdminService`, `SecretService`, `events.v1.EventSink`, gRPC health | dash-api, admin-api and git-svc, on the instance network only; never behind the public gateway | None at ci-svc: the calling API checks the user's permissions first, as git-svc trusts its callers |
| 9091, runners | `RunnerService` | build hosts | TLS, and a per-runner bearer token on every call except registration |
| 9092, HTTP | `GET /healthz`, `GET /metrics` | admin-api (health dashboard), Prometheus; instance network only | None; never published |

Browsers never call ci-svc; they go through dash-api and admin-api.

**Where it runs**

| Part | Runs on | Ports | Reached by |
|---|---|---|---|
| gateway | git2 server | 8080 / 443 | everyone: the only public entry |
| ci-svc | git2 server, Compose profile `ci` | 9090, 9092 | the instance network only |
| ci-svc's runner port | the same container | 9091 | build hosts, over TLS |
| git-svc, git2 core, PostgreSQL, Redis | git2 server | internal | other services; users only through the gateway |
| git2-runner and Docker | build host, a separate VM | none: the runner dials out | nobody; the runner calls ci-svc |
| bucket | a directory (`file://`) or any S3-compatible store | — | ci-svc only, under `ci/` |

**Main design decisions**

| ADR | Decision | Main reason |
|---|---|---|
| 0001 | ci-svc lives in git2-runner, not in git2 core | One owner and one release for both ends of the runner protocol |
| 0002 | Control plane and runner are separate programs | Build hosts are untrusted |
| 0003 | PostgreSQL holds all state; Redis only carries signals | Redis is not backed up. Everything must survive a restore from last night's snapshot |
| 0004 | A job gets its source as an archive through ci-svc | Build hosts need no Git credentials and no route to git-svc |
| 0005 | Runners long-poll for jobs (`RequestJob`, up to 25 s) | Works through proxies and load balancers, and any replica can answer |
| 0006 | The job queue is a PostgreSQL table with leases | No broker to deploy and back up; our load is far below what one indexed table handles |
| 0007 | CI secrets live in ci-svc, encrypted with AES-256-GCM | One key outside the database; values are write-only |
| 0008 | The runner drives Docker through the Engine API | No CLI parsing; volumes instead of bind mounts, so remote daemons work |
| 0009 | The schema's source of truth is git2's `migrations/` | One migration runner for all services; ci-svc only checks its tables |
| 0010 | Events travel by gRPC push to an `EventSink` | No broker; at-least-once delivery from each service's outbox |
| 0011 | Artifacts: one archive per job, uploaded through ci-svc to the instance bucket | Build hosts never get bucket credentials; one download per job |
| 0012 | Health checks of each dependency, and metrics read from the database at scrape time | Every replica reports the same numbers, and they survive restarts |

#### 3.1.3 Data design

**Schema `ci_svc`.** Created by git2's migrations `003_ci_pipelines.sql`, `006_ci_inbox_and_attempts.sql`, `007_ci_runner_health.sql` and `013_ci_artifacts.sql`. Migration 013 is #80, approved, and merges after 009–012, because migration numbers must be contiguous. ci-svc refuses to start when a table or column is missing and never changes the schema itself. The one exception is the artifacts table: without migration 013, ci-svc starts without artifacts and logs a warning.

```mermaid
erDiagram
  PIPELINES ||--o{ JOBS : "has"
  JOBS ||--o{ JOB_LOG_CHUNKS : "log"
  JOBS ||--o{ ARTIFACTS : "keeps"
  JOBS |o--o| JOBS : "retry_of"
  RUNNERS |o--o{ JOBS : "runs"
  REGISTRATION_TOKENS |o--o| RUNNERS : "registered"
  PIPELINES {
    uuid id PK
    uuid repository_id
    text ref
    text commit_sha
    text trigger "push | manual"
    text idempotency_key UK
    text status
    text error_message
  }
  JOBS {
    uuid id PK
    uuid pipeline_id FK
    text stage
    int stage_index
    text name
    jsonb spec
    text_array tags
    text status
    uuid runner_id FK
    timestamptz lease_expires_at
    int attempt
    uuid retry_of FK
    text failure_reason
    int exit_code
  }
  JOB_LOG_CHUNKS {
    uuid job_id PK
    bigint offset PK
    bytea data
  }
  RUNNERS {
    uuid id PK
    text name
    text_array labels
    text token_sha256 UK
    bool paused
    timestamptz last_seen_at
    jsonb health
  }
  REGISTRATION_TOKENS {
    uuid id PK
    text token_sha256 UK
    timestamptz expires_at
    timestamptz used_at
  }
  SECRETS {
    uuid id PK
    text scope "instance | repository"
    uuid scope_id
    text name
    bytea ciphertext
    text key_id
  }
  ARTIFACTS {
    uuid id PK
    uuid job_id FK
    text name
    text object_key "relative to ci/"
    bigint size_bytes
    text sha256
    timestamptz expires_at
  }
  OUTBOX {
    bigint id PK
    uuid event_id UK
    text event_type
    jsonb payload
    timestamptz published_at
  }
  INBOX {
    uuid event_id PK
    text event_type
    jsonb payload
    timestamptz processed_at
    int attempts
  }
```

*Figure 3.1-2. The `ci_svc` schema.*

- **Repositories and users are referenced by ID only** (`repository_id`, `triggered_by`). Their names live in other services, so a rename never touches CI data.
- **Tokens are stored as SHA-256 hashes.** A database leak gives no usable runner token.
- **Secrets** are ciphertext plus the ID of the key that encrypted them. At startup ci-svc compares `key_id` with its key and refuses to start on a mismatch, so a database restored without its key is caught at once.
- **Logs** are chunks at byte offsets. A runner may resend a chunk after a timeout; the primary key `(job_id, offset)` makes that harmless. A log stops at 4 MiB; the job carries on.
- **Attempts:** `RetryJob` adds a row with `attempt + 1` and `retry_of`; the earlier attempt keeps its status and log.
- **Inbox and outbox:** every incoming event is stored once by `event_id` before it is handled; every outgoing event is written in the same transaction as the change it describes. Handled and delivered rows are deleted after 7 days.

**Bucket objects.** A job's artifacts are one object, `ci/artifacts/<job_id>/artifacts.tar.gz`, with its row in `ci_svc.artifacts` (size, SHA-256, expiry). The health check reads and, when missing, writes one small object, `ci/.healthz`. ci-svc writes nothing outside `ci/`, so its bucket credentials can be limited to that prefix.

**`.git2-ci.yml`.** A small subset of GitLab CI: `stages`, `variables`, and per job `stage`, `image`, `script`, `variables`, `tags`, `timeout`, `artifacts` and `cache`. YAML anchors give templates. Every unknown key is rejected with its line number, so nothing is silently ignored. A JSON schema is published for editors, and the same parser serves `ValidateConfig`. The parsed job is stored as `jobs.spec`, so a job always runs what the file said at the time of the push.

```yaml
stages: [build, test]
build:
  image: golang:1.26
  script: go build -o bin/ ./...
  artifacts:
    paths: [bin/]
```

#### 3.1.4 Interface design

`ci.v1` is a gRPC contract (`app/proto/ci/v1/` in git2-runner), documented for the other lanes in git2-runner's `docs/api/`. Every RPC has its own request and response message, IDs are UUID strings, and list RPCs paginate the same way as git-svc's (AIP-158).

| Service (port) | RPCs | Client |
|---|---|---|
| `PipelineService` (9090) | `TriggerPipeline`, `GetPipeline`, `ListPipelines`, `CancelPipeline`, `RetryJob`, `GetJob`, `StreamJobLog` (server stream, follows a running job), `ValidateConfig`, `ListArtifacts`, `DownloadArtifact` (server stream) | dash-api; git2-mcp |
| `RunnerAdminService` (9090) | `CreateRegistrationToken`, `ListRunners`, `GetRunner`, `UpdateRunner` (pause), `DeleteRunner`, `ListRunningJobs`, `GetOverview` | admin-api (console) |
| `SecretService` (9090) | `SetSecret`, `ListSecrets` (names only), `DeleteSecret` | admin-api (instance), dash-api (repository) |
| `events.v1.EventSink` (9090) | `Deliver` | git-svc's relay: `git.v1.RepositoryPushed` |
| `RunnerService` (9091) | `RegisterRunner`, `RequestJob`, `UpdateJob` (heartbeat and result), `AppendLog`, `GetJobSource` (server stream), `UploadArtifact` (client stream) | git2-runner |

**Events out** (`ci_svc.outbox` → `EventSink` subscribers): `ci.v1.PipelineCreated`, `ci.v1.PipelineFinished` (drives the status on merge requests) and `ci.v1.JobFinished`. Payloads are canonical protobuf JSON; delivery is at least once, so receivers drop duplicates by `event_id`.

**Errors** are standard gRPC codes with messages safe to show. Clients never see SQL, paths, secrets or Docker errors. A database fault is `UNAVAILABLE`, never `UNAUTHENTICATED`, because a runner that receives `UNAUTHENTICATED` discards its token.

**Health and metrics (port 9092, ADR 0012).**
- **Checks.** Every 10 s ci-svc checks PostgreSQL, Redis and the bucket, each with a 2 s timeout. A dependency that is not configured is not checked.
- **`GET /healthz`** answers from the latest results: `{"status", "checks", "checked_at"}`, with HTTP 200 when every dependency is up and 503 otherwise. The admin console's health dashboard reads it (FR-69).
- **gRPC health on 9090** reports the same results under the service names `postgres`, `redis` and `bucket`.
- **A dependency that is down never stops ci-svc.** It keeps serving and recovers by itself, so liveness and readiness probes keep using the overall gRPC health status, not `/healthz`.
- **`GET /metrics`** exports Prometheus metrics named `git2_ci_*`:
  - runners by state, and online runners whose Docker does not answer;
  - jobs waiting and running, and the age of the oldest waiting job;
  - pipelines by status;
  - finished jobs by status and failure reason;
  - histograms of job duration and queue wait;
  - events not handled or not delivered yet;
  - gRPC requests and their durations.

  The database numbers are read when Prometheus scrapes and are reused for 10 s, so every replica reports the same values. The gRPC numbers are counted per process.

#### 3.1.5 Dynamic behaviour

**From a push to a result**

```mermaid
sequenceDiagram
  autonumber
  participant U as Developer
  participant G as git-svc
  participant C as ci-svc
  participant DB as PostgreSQL
  participant R as git2-runner
  participant D as Docker
  participant A as dash-api
  U->>G: git push
  G->>G: git updates the refs
  G->>DB: RepositoryPushed in git_svc.outbox (right after the refs, not one transaction)
  G->>C: EventSink.Deliver(RepositoryPushed)
  C->>DB: store in ci_svc.inbox (by event_id)
  C-->>G: OK
  C->>G: GetBlob(.git2-ci.yml at the pushed commit)
  C->>DB: pipeline + jobs + PipelineCreated (one transaction, key "event_id:ref")
  C--)R: wake (Redis signal)
  R->>C: RequestJob (long poll)
  C->>DB: lease the oldest pending job whose tags match (SKIP LOCKED, 60 s)
  C-->>R: job: image, script, variables, secrets
  R->>C: GetJobSource
  C->>G: GetArchive(commit)
  C-->>R: tar stream
  R->>D: pull image, create container + volume, copy files into /workspace
  loop while the script runs
    R->>C: AppendLog(offset, masked bytes)
    R->>C: UpdateJob(RUNNING) every 15 s: heartbeat, extends the lease
  end
  R->>C: UploadArtifact (on success, when the job declares artifacts)
  R->>C: UpdateJob(SUCCESS or FAILED, exit code)
  C->>DB: job done, next stage queued or pipeline finished, events in the outbox
  C->>A: EventSink.Deliver(PipelineFinished)
```

*Figure 3.1-3. A push, from `git push` to the status on the merge request.*

- **Which pushes start pipelines.** Each pushed branch and tag gets its own pipeline when the pushed commit has a `.git2-ci.yml`. Deleting a branch starts nothing. Merging a merge request in Dash makes git-svc write the same `RepositoryPushed` for the target branch (git2-codeplane ADR 0017), so it starts that branch's pipeline through the same path.
- **Idempotency.** The push is stored by its `event_id` before it is handled, and each pipeline carries the key `"<event_id>:<ref>"`. A redelivered push never creates a second pipeline.
- **An invalid file** still gives a pipeline: `FAILED`, with no jobs, and every error with its line number in `error_message`.
- **The queue.** `RequestJob` takes the oldest pending job whose tags are all among the runner's labels, in one `UPDATE … FOR UPDATE SKIP LOCKED`. Two runners never get the same job, and replicas need no coordination. A paused runner gets no new jobs. Redis only shortens the wait; without it, runners find the job within 3 s.
- **The source.** ci-svc streams git-svc's archive of the commit to the runner without buffering it. It is not a clone: there is no `.git`, and the limit is 256 MB. When git-svc is busy, the runner retries for 45 to 91 s with random gaps.
- **The container.** Each job gets its own container, network and volume. The container is unprivileged, cannot see the Docker socket, and is limited by default to 2 GB of memory, 2 CPUs and 1024 processes. Each command is echoed, then run with `/bin/sh`; the first non-zero exit stops the job. The default timeout is 1 hour. Everything is removed when the job ends.
- **Live logs.** `StreamJobLog` sends the stored log from an offset, then follows new chunks, woken by a Redis signal or a 1 s poll.
- **Secrets** are decrypted only when a job is leased, sent once to its runner, and replaced by `[MASKED]` in every log chunk before it leaves the build host.

**A job's states**

```mermaid
stateDiagram-v2
  [*] --> created: its stage waits
  [*] --> pending: first stage
  created --> pending: previous stage succeeded
  created --> skipped: previous stage failed
  pending --> running: leased by a runner
  running --> success: exit 0
  running --> failed: exit ≠ 0, timeout, image pull, runner lost
  pending --> canceled
  running --> canceled: CancelPipeline (runner stops it within ~15 s)
  success --> [*]
  failed --> [*]
  canceled --> [*]
  skipped --> [*]
```

*Figure 3.1-4. A job's states.*

A final state never changes. `RetryJob` creates a new attempt in the same pipeline instead, and skipped stages continue after it. A failed job records why: `script_failure` with the exit code, `timeout`, `image_pull_failure`, `runner_system_failure` or `runner_lost`.

**Artifacts** (ADR 0011)
- **Collecting.** Only after a job's script succeeds, the runner copies `/workspace` out of the stopped container and keeps the files that match `artifacts.paths`, as one `artifacts.tar.gz`.
- **Storing.** The runner streams the archive to ci-svc with `UploadArtifact`. ci-svc writes it to the bucket and adds its row (3.1.3), so a build host never holds bucket credentials.
- **Limits.**
  - At most 10 MB per job by default: the largest download Dash serves, so an artifact nobody could download fails its job instead of being stored.
  - Kept for `artifacts.expire_in`, 30 days by default.
  - An hourly sweep deletes expired artifacts, bytes first, then the row.
- **Edge cases.**
  - No file matches: a warning in the log, and the job still succeeds.
  - No bucket is configured, or migration 013 is missing: a warning, and the job still succeeds.
  - The archive is over the limit: the job fails, with the reason in its log.
- **Download.** Dash lists and downloads artifacts through dash-api (`ListArtifacts`, `DownloadArtifact`).

**Failure and restore.** Every process can die, including Redis, and the instance can be restored from last night's snapshot onto a new server. One mechanism covers most cases: **the lease**. The last column names the test case in the Test Specification and, where one exists, the scenario of the 6 Dec end-to-end run on the Compose stack (30 of 30 checks passed).

| What fails | What happens | Checked by |
|---|---|---|
| A runner or its host dies mid-job | Heartbeats stop; within 60 s the reaper (every 15 s, in every replica) fails the job as `runner_lost`. On restart, the runner removes its leftover containers, networks and volumes by label | TC-CI-11, TC-CI-16; E2E S9: `runner_lost` 64 s after the kill |
| A ci-svc replica dies | Runners retry on another replica; leases and the queue are in PostgreSQL | TC-CI-10; E2E S8 |
| Redis is down or emptied | Runners and log followers fall back to polling PostgreSQL. Nothing is lost | TC-CI-09; E2E S7: the pipeline passed in 3 s |
| Every ci-svc replica is down | Push events wait in `git_svc.outbox`; git-svc's relay retries with backoff up to 1 minute and never drops them (git2-codeplane ADR 0014) | git2-codeplane's relay tests |
| git-svc is down or busy after a push was delivered | The push waits in ci-svc's inbox and is retried with backoff; runners retry `GetJobSource` for 45 to 91 s | TC-CI-05, TC-CI-07 |
| A subscriber of our events is down | Its events wait in `ci_svc.outbox` and are retried; other subscribers carry on | TC-CI-05 |
| A user cancels | Pending jobs stop at once, running ones at the runner's next heartbeat | TC-CI-15; E2E S6: 17 s |
| An admin deletes a runner | Its token stops working at once; the runner stops and asks to be registered again | TC-CI-20; E2E S11 |
| Restore from a snapshot | Jobs that were running at backup time fail as `runner_lost` within a minute; pending jobs run. Runners registered before the snapshot reconnect by themselves; later ones get `UNAUTHENTICATED` and are registered again. An artifact whose bytes are not in the restored bucket answers `NOT_FOUND`. ci-svc refuses to start if the restored secrets key doesn't match the stored secrets | TC-CI-28, planned for 18 Dec (M4) |

#### 3.1.6 Deployment and operation

- **Turning CI on.**
  - `git2ctl install --with-ci` (git2-deploy) starts ci-svc, writes a new `GIT2_CI_SECRETS_KEY` to `git2.yaml`, makes git-svc send pushes to ci-svc, and waits until ci-svc is healthy.
  - With Compose directly: the profiles `git-svc` and `ci`, and in `.env` the variables `GIT2_CI_SECRETS_KEY`, `GIT2_GITSVC_EVENT_SINKS=ci-svc:9090=git.v1.RepositoryPushed` and, for artifacts, `GIT2_CISVC_BUCKET_URL`.
- **Adding a build host.**
  - An admin gets a registration token. It works once and expires after 1 hour. Today it comes from `ci-svc registration-token`; the console will offer a button.
  - On the host: `git2-runner register -url https://<host>:9091 -token … -labels linux,docker`, then `git2-runner run`, as a systemd unit or as the runner's container image.
  - More parallel jobs need more runners, because each runner runs one job at a time. A job with `tags: [deploy]` goes only to runners labelled `deploy`.
- **Images** (FR-80).
  - `ghcr.io/git2-project/ci-svc` and `ghcr.io/git2-project/git2-runner`, for amd64 and arm64, public.
  - Every merge to `main` publishes `:main` and `:sha-<commit>`.
  - A release tag such as `v0.5.0` publishes `:0.5.0`, `:0.5` and `:latest`.
  - Installs pin a version.
- **Upgrades.**
  - **ci-svc:** a new image and `up -d`. ci-svc drains for 20 s, and runners retry. A release that needs a new migration runs it first.
  - **Runners:** one at a time, at any moment. A runner finishes its current job before it stops.
- **Backup.**
  - Backed up: the `ci_svc` schema (in the database dump), `GIT2_CI_SECRETS_KEY` (with `git2.yaml`), and the bucket's `ci/` prefix.
  - Build hosts hold nothing worth saving.

#### 3.1.7 Quality attributes

| Attribute | How the design meets it |
|---|---|
| Security | Build hosts are untrusted: no DSN, key, bucket or Git credentials on them. Each job gets its own container, network and volume, never privileged, never the Docker socket. Runner tokens and registration tokens are stored hashed; secrets are encrypted at rest, write-only through the API, and masked in logs. Registration is rate-limited per address |
| Reliability | All state in PostgreSQL and the bucket, so a restore needs nothing else. At-least-once events with idempotent receivers. Leases end jobs whose runner disappeared |
| Scalability | ci-svc is stateless and runs as several replicas; `SKIP LOCKED` lets them share the queue. Add build capacity by registering more runners anywhere with outbound network access |
| Operability | gRPC health on both gRPC ports (`ci-svc health` in containers); `/healthz` per dependency and Prometheus metrics on 9092; JSON logs; runner and job-container monitoring through `RunnerAdminService`; images for amd64 and arm64 on GHCR |
| Maintainability | One contract (`ci.v1`) documented for every client, one version note per change, twelve ADRs, and tests against real PostgreSQL and Docker in CI |

#### 3.1.8 Traceability

Test cases are the CI lane's section of the Test Specification (git2-runner `docs/reports/test-spec-ci.md`, git2-runner #72).

| Requirement | Design element | Section | Test cases |
|---|---|---|---|
| FR-50 | One parser for `.git2-ci.yml`, `ValidateConfig` and the published JSON schema | 3.1.3 | TC-CI-01, 02 |
| FR-51 | Inbox by `event_id`; one pipeline per pushed branch or tag, key `"<event_id>:<ref>"` | 3.1.5 | TC-CI-04, 05 |
| FR-52 | An invalid file gives a `FAILED` pipeline with every error and its line | 3.1.5 | TC-CI-03 |
| FR-53 | Stages in order through `created`, `pending` and `skipped` | 3.1.5 | TC-CI-06 |
| FR-54 | The queue table with leases and `SKIP LOCKED`; tags matched to labels; paused runners skipped; no state in Redis or ci-svc | 3.1.5 | TC-CI-08, 09, 10 |
| FR-55, NFR-07 | One unprivileged, limited container, network and volume per job, through the Engine API, removed afterwards; build hosts are separate VMs | 3.1.2, 3.1.5 | TC-CI-07, 11, 12 |
| FR-56, NFR-14 | `AppendLog` chunks at offsets; `StreamJobLog` follows them, woken by Redis or a 1 s poll | 3.1.4, 3.1.5 | TC-CI-13, 27 |
| FR-57, NFR-26 | `UploadArtifact` through ci-svc to any `gocloud.dev/blob` bucket under `ci/`; `ListArtifacts`, `DownloadArtifact` | 3.1.5 | TC-CI-14, 22, 23 |
| FR-58, FR-59 | `ListPipelines`, `GetPipeline` and `GetJob` for Dash's pages; `PipelineFinished` drives the status on merge requests | 3.1.4 | Dash lane |
| FR-60 | `CancelPipeline`; `RetryJob` as a new attempt | 3.1.4, 3.1.5 | TC-CI-15 |
| FR-61 | `jobs.failure_reason` | 3.1.5 | TC-CI-16 |
| FR-62, NFR-06 | `SecretService`; AES-256-GCM with the key outside the database; write-only; masked | 3.1.3, 3.1.5 | TC-CI-17 |
| FR-66, NFR-03 | One-time, expiring registration tokens; all tokens stored as SHA-256 | 3.1.3 | TC-CI-18, 19 |
| FR-67 | `RunnerAdminService`: list, pause, delete | 3.1.4 | TC-CI-20 |
| FR-07 | `/healthz` and gRPC health per dependency | 3.1.4 | TC-CI-24 |
| FR-80, NFR-24 | Images for amd64 and arm64 on GHCR | 3.1.6 | release `v0.5.0` |
| NFR-13 | Long poll woken by Redis, else a poll every 3 s | 3.1.5 | TC-CI-26 |
| NFR-20 | Inbox and outbox; idempotent receivers | 3.1.3, 3.1.4 | TC-CI-05 |
| NFR-21 | Redis carries signals only | 3.1.2 | TC-CI-09 |
| NFR-22 | A database fault is `UNAVAILABLE`, never `UNAUTHENTICATED` | 3.1.4 | TC-CI-21 |
| NFR-31 | Schema from git2's migrations; ci-svc only checks it | 3.1.3 | `migrations-check` in git2's CI |
| NFR-32 | Prometheus metrics on 9092 | 3.1.4 | TC-CI-25 |
| R-09, M4 | Restore from a snapshot | 3.1.5 | TC-CI-28 |

#### 3.1.9 Still to build

- **Caches** (WBS-10.6, FR-63, optional).
- **git2-mcp** (WBS-15.1, FR-88): a local MCP server whose pipeline tools (`get_pipeline_status`, `retry_pipeline`) call `PipelineService` through dash-api. Planned for W8.
- **Traces** (NFR-32): ci-svc exports metrics, not OpenTelemetry traces yet (git2-runner #70).
- **The restore test** of the CI lane (git2-runner #22), with the Platform lane, by 18 Dec (M4).

### 3.2 Platform & Backup

*Draft (Ceyda Akın).* Gateway, Compose and Helm, git2ctl, backup-svc. Source: git2-deploy #39, `docs/reports/software-design-platform.md`.

### 3.3 Git core: git-svc and the git2 CLI

Owner: Abdullah Akcan. This section describes the design **as built** in git2-codeplane on 11 Dec 2026: release `v0.5.0`, plus the changes merged to `main` after it (`3dc0697`). Work in review is named where it appears: Git LFS (git2-codeplane #61), protected branches (ADR 0018, git2-codeplane #33) and the CLI's local Git module (git2 #77). It meets FR-04, FR-25 to FR-27, FR-30 to FR-32 and FR-39 to FR-43 (git-svc's part of each), FR-70 and FR-71 (the repositories' part) and FR-84 (in progress), and UC-10, UC-11, UC-12, UC-16, UC-18 and UC-27. Section 3.3.9 traces each requirement to the design.

ADR numbers in this section are git2-codeplane's (`docs/decisions/`).

#### 3.3.1 Purpose and scope

The Git core lane keeps every repository and speaks Git. Every other part of git2 reaches repository content through it:
- Dash shows files, history, diffs and merge requests.
- ci-svc reads `.git2-ci.yml` and gives each job its commit's files.
- backup-svc saves and restores every repository.
- Developers clone and push with an unmodified `git`.

The lane owns two programs:
- **git-svc** (repository git2-codeplane), the Git engine. It runs next to the other git2 services and is reached from outside only through the gateway.
- **The local Git part of the `git2` CLI** (`cli/` in git2, WBS-14.1): clone, status, stage, commit, branch, push and pull on the user's working copy.

Out of scope here:
- **Who may read or write,** and turning owner and repository names into IDs. The gateway (Platform lane) does both for Git routes, and dash-api (Dash lane) for API calls, before git-svc is called.
- **The pages and screens** that show repositories: Dash, and the terminal UI (WBS-14.2, git2 `docs/design/tui-v0.md`).
- **The backup schedule and the snapshot format:** backup-svc (Section 3.2).

#### 3.3.2 Architecture

```mermaid
flowchart LR
  dev["Developer<br/>git, git2 CLI"]
  gw["gateway<br/>sign-in, access check,<br/>owner/name → ID"]
  dash["dash-api"]
  ci["ci-svc"]
  bk["backup-svc,<br/>git2ctl restore"]
  subgraph gs["git-svc"]
    http[":9080 Smart HTTP"]
    grpc[":9090 gRPC"]
    bport[":9091 BundleService"]
    relay["outbox relay"]
    maint["maintenance job"]
  end
  disk[("storage root<br/>bare repositories")]
  pg[("PostgreSQL<br/>schema git_svc")]
  dev -- "HTTPS: clone, fetch, push" --> gw
  gw -- "HTTP + X-Git2-User-Id" --> http
  gw -- "FindRepository" --> grpc
  dash -- "repositories, reads,<br/>compare, merge" --> grpc
  ci -- "GetBlob, GetArchive" --> grpc
  bk -- "bundles" --> bport
  relay -- "EventSink.Deliver<br/>(RepositoryPushed)" --> ci
  http --> disk
  grpc --> disk
  bport --> disk
  maint --> disk
  http --> pg
  grpc --> pg
  relay --> pg
```

*Figure 3.3-1. git-svc, its callers and its state. Arrows point from the caller.*

**Components of git-svc.** One Go program. A request flows `server → repo → (storage, db, outbox)`; `repo` knows nothing about gRPC, and `server` knows no business rules.

| Package | Responsibility |
|---|---|
| `server` | gRPC handlers, one log line per call, errors mapped to gRPC codes |
| `repo` | The repository domain: validation, create, find, list, delete; records pushes as events; bundles |
| `storage` | The on-disk layout: create, trash and remove bare repositories; write and restore bundles |
| `browse` | Reads: branches, tags, trees, files, commits with diffs, comparisons, archives (ADR 0013, 0016, 0017) |
| `merge` | Checks and does merges; deletes branches (ADR 0017) |
| `smarthttp` | Git's Smart HTTP for clone, fetch and push; `/healthz`, `/readyz` (ADR 0012) |
| `outbox`, `relay` | Write events in the same transaction as the change; deliver them to subscribers (ADR 0007, 0014) |
| `maintenance` | Repacks repositories in the background |
| `gitcmd` | The only place that runs `git`: no shell, explicit arguments, a clean environment, a timeout on every call |

**State.** Git is the source of truth for objects and refs, on disk under one storage root. PostgreSQL holds only the repository rows and the event outbox; it never stores commits. git-svc does not use Redis.

**Why the `git` program.** Risk R-13 says Git protocol work is harder than estimated, and its mitigation is to use Git's own plumbing instead of writing the protocol again. So every protocol exchange, write and read runs `git` (2.38 or newer): `upload-pack` and `receive-pack` for clone and push; `merge-tree`, `commit-tree` and `update-ref` for merges; `archive` and `bundle` for CI and backups.

**Why IDs only** (ADR 0002). git-svc names a repository by a UUID and nothing else. Owners live in auth-svc, so git-svc does not depend on it and has nothing to do when a user is renamed. Disk paths come from the ID alone, so a name typed by a user never reaches a file path or a `git` argument.

**Trust.** git-svc authenticates nobody, on any port. It is reachable only on the instance network, and its callers check permissions first: the gateway for Git routes (FR-28), dash-api for Dash. Each plane then has one place that decides access, and git-svc stays free of users and roles.

**Three ports**

| Port | Serves | Who reaches it |
|---|---|---|
| 9080, HTTP | Smart HTTP (`/<id>.git/...`), `/healthz`, `/readyz` | the gateway; probes |
| 9090, gRPC | `RepositoryService`, `RefService`, `CommitService`, `DiffService`, `OperationService`, gRPC health | dash-api, ci-svc, the gateway (lookup) |
| 9091, gRPC | `BundleService` and gRPC health; off unless `GIT2_GITSVC_BACKUP_ADDR` is set | backup-svc and `git2ctl restore`, on a backup network |

BundleService has its own port because it reads every owner's repositories and writes a repository from the caller's data. A wrong caller is then easy to see in review and can be blocked at the network.

**Main design decisions**

| ADR | Decision | Main reason |
|---|---|---|
| 0002 | git-svc knows repositories by ID; the gateway and dash-api resolve names | No dependency on auth-svc, no rename handling, safe paths |
| 0004 | The `git.v1` contract lives in git2-codeplane's `proto/`; consumers pin a release tag | One source of truth; git2's `contracts/git/README.md` points at it |
| 0005 | Repositories are created in `tmp/` and renamed into place; a delete moves them to `trash/` | A directory appears complete or not at all |
| 0006 | Migrations live in git2's `migrations/`; git-svc only checks its tables | One migration runner for all services; works behind a transaction pooler |
| 0008 | One request and response per RPC, UUID strings, AIP-158 pages | All git2 services look alike; fields can be added without breaking callers |
| 0012 | git-svc serves Smart HTTP itself with `upload-pack` and `receive-pack`; a hook records pushes | Repositories by ID; control over limits, timeouts and push events |
| 0013 | Reads run `git` too, with fixed limits on diffs | One engine; answers that fit one gRPC message |
| 0014 | A relay pushes outbox events to `EventSink` subscribers over gRPC | No broker to run and back up; at-least-once delivery |
| 0015 | Backups are Git bundles through a separate `BundleService` | A bundle is Git's own complete, checkable copy |
| 0016 | A CI job's files come from `git archive` of the commit, through ci-svc | Build hosts need no Git access; files exactly as committed |
| 0017 | Merges run `merge-tree` on the bare repository; a branch moves only if no one else moved it | No working tree; no lost pushes; safe retries |

#### 3.3.3 Data design

**On disk** (ADR 0005), under `GIT2_STORAGE_ROOT`:

```
repositories/<shard>/<id>.git   live bare repositories
tmp/<id>                        repositories being created or restored
trash/<id>.git                  deleted repositories, waiting to be purged
home/                           HOME for git processes
hooks/                          git-svc's push hook
```

- `<shard>` is the first two hex characters of the ID: up to 256 directories. IDs are random (v4) UUIDs, so repositories created on one day do not crowd one shard.
- Every path is built from a UUID, and every disk operation checks that the path stays inside its directory.
- Only one git-svc may use a storage root; nothing coordinates two writers.

**Schema `git_svc`**, created by git2's migration `002_git_repositories.sql`. git-svc refuses to start when a table is missing and never changes the schema.

```mermaid
erDiagram
  REPOSITORIES ||--o{ OUTBOX : "aggregate_id"
  REPOSITORIES {
    uuid id PK
    uuid owner_id
    text name "unique per owner, ignoring case, while live"
    text default_branch
    text description
    timestamptz created_at
    timestamptz updated_at
    timestamptz deleted_at "NULL while live"
  }
  OUTBOX {
    bigint id PK
    uuid event_id UK
    text aggregate_type "repository"
    uuid aggregate_id
    text event_type
    jsonb payload
    timestamptz created_at
    timestamptz published_at "NULL until delivered"
  }
```

*Figure 3.3-2. The `git_svc` schema. The link is logical: `outbox` has no foreign key, so events outlive their repository.*

- **Owners are referenced by ID only.**
- **Names keep their case,** but a unique index on `(owner_id, lower(name))` over live rows makes `Payments` and `payments` clash. A deleted row keeps `deleted_at`, and its name is free again at once (FR-26).
- **The outbox** gets each event in the same transaction as the change, except push events (3.3.5). A partial index finds pending rows. Delivered rows are deleted after `GIT2_GITSVC_OUTBOX_RETENTION` (7 days by default); pending rows never are.

**Events** (`git.v1`, payloads in canonical protobuf JSON):

| Event | Written when | Carries |
|---|---|---|
| `RepositoryCreated`, `RepositoryDeleted` | a repository is created or deleted | ID, owner, name, time |
| `RepositoryPushed` | a push, a merge or a branch deletion changes refs | repository, pusher, time, and per changed ref: `ref`, `old_sha`, `new_sha` (zeros when deleted), `forced` |

`forced` is `true` (not a fast-forward), `false` (a fast-forward, a new or a deleted ref), or unset when git-svc could not tell in time. A consumer must never act on a guess, so git-svc never guesses.

#### 3.3.4 Interface design

`git.v1` is a gRPC contract (`proto/git/v1/` in git2-codeplane). Go services import its committed generated code from a release tag; other languages generate from the tag with buf (ADR 0003, 0004). A change needs the approval of every lane it affects, then a new tag, and git2's `contracts/git/README.md` moves to it.

| Service (port) | RPCs | Client |
|---|---|---|
| `RepositoryService` (9090) | `CreateRepository`, `GetRepository`, `FindRepository` (by owner and name), `ListRepositories`, `DeleteRepository` | dash-api; the gateway (`FindRepository`) |
| `RefService` (9090) | `ListBranches`, `ListTags` | dash-api |
| `CommitService` (9090) | `GetTree`, `GetBlob`, `GetRawBlob` (stream), `ListCommits`, `GetCommit`, `GetArchive` (stream) | dash-api; ci-svc (`GetBlob`, `GetArchive`) |
| `DiffService` (9090) | `CompareRefs` | dash-api |
| `OperationService` (9090) | `CheckMerge`, `MergeBranches`, `DeleteBranch` | dash-api |
| `BundleService` (9091) | `ListAllRepositories`, `CreateBundle` (stream), `RestoreBundle` (client stream) | backup-svc, `git2ctl restore` |
| `events.v1.EventSink` (served by each subscriber) | `Deliver` | git-svc's relay, calling ci-svc |

Reads and writes are split on purpose: `RefService`, `CommitService` and `DiffService` only read, and everything that moves a branch outside a push is in `OperationService`. Every caller that can change history is then easy to find in review.

**Conventions** (ADR 0008). A malformed ID is `INVALID_ARGUMENT`, not `NOT_FOUND`. List RPCs return 50 per page by default and at most 100, sorted by name ignoring case; `ListAllRepositories` pages by ID, up to 1000, because a backup reads every page. A `ref` is a branch, a tag, a full ref name or a full commit SHA; empty means the default branch.

**Smart HTTP** (port 9080, ADR 0012). The gateway rewrites `/<owner>/<repo>.git/...` to `/<id>.git/...`:

| Route | Purpose |
|---|---|
| `GET /<id>.git/info/refs?service=git-upload-pack`, `POST /<id>.git/git-upload-pack` | clone and fetch |
| `GET /<id>.git/info/refs?service=git-receive-pack`, `POST /<id>.git/git-receive-pack` | push |
| `GET /healthz`; `GET /readyz` | the process is up; PostgreSQL answers within 2 s |

- Only the smart protocol is served; the old "dumb" protocol gets `403`.
- A push needs `X-Git2-User-Id`, which only the gateway sets after signing the user in; without it, `403`. An unknown or deleted ID is `404`.
- Errors are plain text, which `git` shows to the user as `remote: ...`. The `Git-Protocol` header is passed on, so fetches use protocol v2.

**Errors.** Clients see `INVALID_ARGUMENT`, `NOT_FOUND`, `ALREADY_EXISTS`, `FAILED_PRECONDITION`, `ABORTED`, `RESOURCE_EXHAUSTED`, `UNAVAILABLE` or a generic `INTERNAL`. Paths, SQL and git's error text are logged, never returned. A database fault is `INTERNAL` or `UNAVAILABLE`, never `UNAUTHENTICATED` (NFR-22). A merge that cannot happen carries a `MergeError` detail (reason, the branches' SHAs, conflicting files), so dash-api maps it without parsing text.

#### 3.3.5 Dynamic behaviour

**A push, from `git push` to the event**

```mermaid
sequenceDiagram
  autonumber
  participant U as Developer (git)
  participant GW as gateway
  participant H as git-svc (port 9080)
  participant RP as git receive-pack
  participant DB as PostgreSQL
  participant RL as git-svc relay
  participant C as ci-svc
  U->>GW: POST /owner/repo.git/git-receive-pack
  GW->>GW: sign in, check write access (FR-28)
  GW->>H: POST /{id}.git/git-receive-pack, X-Git2-User-Id
  H->>DB: look up the repository (live?)
  H->>RP: stream the request body (receive.fsckObjects)
  RP->>RP: check every object, then update the refs
  RP-->>U: result per ref
  RP->>H: post-receive hook: one line per updated ref
  H->>RP: merge-base --is-ancestor per updated ref (sets forced, 30 s budget)
  H->>DB: RepositoryPushed in git_svc.outbox (row locked FOR SHARE)
  RL->>DB: every second: up to 100 pending rows
  RL->>C: EventSink.Deliver(RepositoryPushed)
  C-->>RL: OK
  RL->>DB: mark published_at
```

*Figure 3.3-3. A push and its event.*

- **Only refs that changed are in the event.** git runs the `post-receive` hook only for the updates it applied. The hook lives in git-svc's own `hooks/` directory (`core.hooksPath`), so no hook inside a repository ever runs.
- **The event is written after the refs move.** Refs are files and the event is a row, so they cannot share a transaction. If git-svc stops between the two, the push has no event, and git-svc logs `RepositoryPushed is lost` at ERROR. An event without a push never happens. Writing it in `pre-receive` would announce pushes that later fail, and CI would build commits no branch points to.
- **No order between pushes.** Events of two pushes may be written in either order; `old_sha` and `new_sha` show how each ref moved, and ci-svc starts one pipeline per ref update, which needs no order.
- **A push finishes even if the client leaves.** Once git has the whole push, it runs on a context owned by the server and is recorded. A clone or fetch stops with its client.
- **Malformed objects are refused.** `receive.fsckObjects` checks every pushed object; one bad object, such as a tree entry named `..`, refuses the whole push, and the client sees git's reason.
- **The storage root must allow executing files.** git silently skips a hook it cannot run, and every event would be lost, so git-svc runs its hook once at startup and refuses to start if it cannot.

**A repository's life**

```mermaid
stateDiagram-v2
  [*] --> creating: CreateRepository
  creating --> live: rename tmp/ → repositories/, then row + RepositoryCreated in one transaction
  creating --> [*]: transaction failed, directory removed
  live --> deleted: row soft-deleted + RepositoryDeleted in one transaction
  deleted --> trashed: directory moved to trash/
  trashed --> [*]: purge (not built yet)
```

*Figure 3.3-4. A repository's states.*

- **Create: disk first.** `git init --bare --initial-branch=<b>` runs in `tmp/<id>`, the directory is renamed into `repositories/` (atomic on one filesystem), and then the row and its event are inserted together. A failed insert removes the directory; a duplicate name is `ALREADY_EXISTS`. So a row never points to a missing directory in normal operation.
- **Delete: database first.** The row is soft-deleted with its event, then the directory moves to `trash/`. If the move fails, the delete stands and the error is logged; Smart HTTP already answers `404` and every RPC `NOT_FOUND`.
- **Orphans** left by a crash between the steps are accepted for now; a sweeper will reconcile disk and database (3.3.10).

**Reading content for Dash** (ADR 0013). Each read runs `git` and keeps only what the answer needs, so a directory or commit with 200,000 entries costs a few MiB. A commit shows at most 300 files, with patches cut at 256 KiB per file and 2 MiB per commit (marked `truncated`); long paths reduce the patch budget, so an answer stays under gRPC's default 4 MiB. `GetRawBlob` streams files in 64 KiB messages, the size first, so dash-api can refuse an oversized download at once.

**A merge request's merge** (ADR 0017)

```mermaid
sequenceDiagram
  autonumber
  participant D as dash-api
  participant M as git-svc (merge)
  participant G as git (bare repository)
  participant DB as PostgreSQL
  D->>D: check role, branch rules, approvals
  D->>M: MergeBranches(source, target, strategy, expected_source_sha, author)
  M->>G: rev-parse source and target
  alt source moved since review
    M-->>D: FAILED_PRECONDITION (SOURCE_MOVED)
  end
  M->>G: merge-tree --write-tree (conflicts? already merged?)
  M->>G: commit-tree (merge commit or squash, none for fast-forward)
  M->>G: update-ref target new old
  alt target moved meanwhile
    M->>G: merge again against the new tip (up to 3 tries, else ABORTED)
  end
  M->>DB: RepositoryPushed (one RefUpdate, forced = false)
  M-->>D: merge commit SHA
```

*Figure 3.3-5. Merging a merge request.*

- **`CompareRefs`** answers with what a merge would bring: the commits in `merge_base..head` (at most 250), the three-dot diff with `GetCommit`'s limits, `ahead_by` and `behind_by`, and the three SHAs that dash-api keeps to anchor comments (FR-39, FR-40). Nothing is stored, so a new push shows on the next call.
- **`CheckMerge`** answers the merge box: `CLEAN`, `CONFLICTS` (up to 100 files), `ALREADY_MERGED` or `UNRELATED`, and whether a fast-forward is possible (FR-43).
- **Strategies** (FR-42): `MERGE_COMMIT` always makes a two-parent commit; `SQUASH` makes one commit with all the source's changes; `FAST_FORWARD` makes none and needs the target to be an ancestor of the source.
- **No working tree.** `merge-tree` computes the merged tree in the object store. `commit-tree` gets the user's name, email and message through its environment and standard input, never as arguments.
- **The source is pinned, the target is not.** `expected_source_sha` is the commit the reviewers saw; if the source moved, nothing is merged. A target that moved is merged again, as UC-18 E3 asks, and `update-ref <ref> <new> <old>` never overwrites a push that landed meanwhile.
- **Safe retries.** When the merged files equal the target's, the answer is `ALREADY_MERGED`, never an empty or second commit, so a retried merge ends the same way.
- **The same event as a push.** The merge writes `RepositoryPushed` for the target, so ci-svc starts its pipeline unchanged (FR-51). A merge runs no push hook: dash-api is the only gate for merges.
- **`DeleteBranch`** deletes a branch only if it still points to `expected_sha` (else `ABORTED`), refuses the default branch, and writes `RepositoryPushed` with a zero `new_sha`.

**A CI job's files** (ADR 0016). ci-svc calls `GetArchive` with the pushed commit's SHA and streams the tar to its runner.
- `git archive --worktree-attributes` on a bare repository applies no `.gitattributes`: files marked `export-ignore`, such as tests, stay, and line endings are unchanged. The job gets the files exactly as committed.
- The archive is untrusted: objects pushed before `fsckObjects` was turned on were never checked, and symlinks can point anywhere. Only an extractor that never writes outside its target may unpack it, such as Docker's copy into a container. Only a stream that ends with `OK` is complete.
- At most 8 archives run at once; one more is refused with `UNAVAILABLE`, and the runner retries with backoff. A stage with many parallel jobs then cannot take the CPU and disk that clones and the code browser need.

**Backups** (ADR 0015).
- **`CreateBundle`** streams `git bundle create --all`. Pushes go on meanwhile: a push stores its objects before it moves its refs, so a bundle is the repository as it was when the bundle started. An empty repository answers `empty = true` and no data.
- **`RestoreBundle`** runs after the database restore, so the row must be live and the files absent. git-svc saves the stream in `tmp/`, runs `git init --bare` with the row's default branch and `git fetch` from the bundle, checks that a ref arrived, and renames the repository into place. The fetch is the check: git verifies every object, the pack's checksum and the connectivity of every ref.
- A restore writes no event, so restoring an instance does not start a pipeline for every repository. A bundle over `GIT2_GITSVC_MAX_RESTORE_SIZE` (10 GiB by default) is refused with `RESOURCE_EXHAUSTED`.

**Event delivery** (ADR 0014). `GIT2_GITSVC_EVENT_SINKS` names each subscriber and its event types, for example `ci-svc:9090=git.v1.RepositoryPushed`.
- Every second the relay reads up to 100 pending rows and sends each to its subscribers. An event nobody subscribed to is marked at once; with no subscribers, the relay is off and events wait.
- `OK` marks the event delivered to that subscriber. `INVALID_ARGUMENT` and `FAILED_PRECONDITION` mean it can never be handled: logged at ERROR and not sent again. Any other code, including `UNIMPLEMENTED` from a subscriber not built yet, is retried and never dropped.
- A failing subscriber is paused, 1 s at first and doubling up to 1 minute, so it is not called once per waiting event.
- Delivery is at least once: a restart between `OK` and the mark sends the event again, and subscribers drop it by `event_id` (NFR-20).

**Maintenance.** A push never starts `git gc`. Every hour a background job runs `git gc --auto` in each repository, one at a time, on one thread with a 256 MiB delta window, because git-svc shares its host with PostgreSQL. git's two-week prune expiry is kept: a merge commits a tree that `merge-tree` wrote moments before.

**Failure and restore**

| What fails | What happens |
|---|---|
| git-svc stops in the middle of a push | Before git moved the refs: the push failed, and the client retries. After: the push stands, and its event is written unless git-svc stopped first, in which case the loss is logged |
| PostgreSQL is down | Calls answer `INTERNAL` or `UNAVAILABLE`; Git requests fail, as the repository cannot be looked up; `/readyz` fails. Nothing on disk changes, and the relay waits |
| A subscriber (ci-svc) is down | Its events wait in `git_svc.outbox`, retried with backoff, never dropped |
| A Git client stalls | Every body read and response write has a 5-minute deadline, renewed as data moves. A client that stops sending gets `408`; a half-sent push changes no ref |
| Too many Git operations | Over 32 at once, a request gets `503` with `Retry-After: 30`, without a queue that stalled clients could fill |
| A merge or deletion races with a push | `update-ref` with the old value refuses; a merge is computed again (up to 3 times, then `ABORTED`); a deletion answers `ABORTED` |
| git-svc dies during a restore | The staging directory is removed at the next start; the repository is absent, so the restore runs again |
| git-svc is stopped (SIGTERM) | Requests get 20 s; then git gets SIGTERM, which removes a push's quarantined objects. The relay still marks what it delivered |

#### 3.3.6 Deployment and operation

- **Where it runs.** On the git2 server, under Compose profile `git-svc`; `git2ctl install` turns it on by default. Only the gateway is published: 9080 and 9090 stay on the instance network, 9091 on a backup network.
- **One replica.** Repositories are on a local volume, one git-svc per storage root. The volume must allow executing files (the push hook).
- **Image.** git2-deploy builds it from a release tag of git2-codeplane; publishing it to GHCR is planned (3.3.10).
- **Configuration** comes from the environment: `POSTGRES_DSN` and `GIT2_STORAGE_ROOT` are required; the ports, `GIT2_GITSVC_BACKUP_ADDR` (unset: no BundleService), `GIT2_GITSVC_EVENT_SINKS` (empty: no relay), `GIT2_GITSVC_MAX_RESTORE_SIZE` (10 GiB) and `GIT2_GITSVC_OUTBOX_RETENTION` (7 days) have defaults.
- **Turning CI on.** `git2ctl install --with-ci` sets `GIT2_GITSVC_EVENT_SINKS` to ci-svc (Section 3.1.6). Events that waited while the relay was off are then delivered too, so old pushes can start pipelines; git2-codeplane #60 adds a way to skip them.
- **Startup checks.** git-svc refuses to start when git is older than 2.38, a table is missing, or the push hook cannot run. Before serving, it removes leftovers of interrupted restores.
- **Upgrades.** A new image and `up -d`; a release that needs a migration runs it first, through git2's migration runner.
- **Backup.** The `git_svc` schema is in the database dump, and every repository is a bundle through BundleService, in one consistency window (FR-71, Section 3.2).
- **Disk.** A full repack briefly needs about the pack's size again in free space; a restore needs about twice the bundle's size.

#### 3.3.7 The git2 CLI: local Git

The `git2` command is one Python package (`cli/` in git2, installed with `pipx`, FR-83); its terminal UI is designed in git2 `docs/design/tui-v0.md`. This lane owns the commands (WBS-14.1) and `gitops`, the module that touches the user's working copy (git2 #77, in review).

```
src/git2cli/
  auth/      token store and session, shared by the CLI and the TUI
  gitops/    local Git: status, diff, stage, commit, branches, push, pull, clone
  ports.py   LocalRepo, Credentials, Branch, GitError: the seam shared by cli, tui and gitops
  cli.py     the commands; with no subcommand, the terminal UI
  tui/       the terminal UI's screens
```

- **One module for Git.** The commands and the TUI call the same `gitops.GitRepo`, which satisfies `ports.LocalRepo`, so `git2 commit` and the TUI's commit cannot differ. Every failure is a `ports.GitError`.
- **GitPython starts `git`; gitops waits for it.** One `git` process per call, without a shell, with stdin closed. Time limits: 30 s, 300 s for a commit (hooks run), 30 minutes for push, pull and clone. Git's error text reaches the user unchanged, so a push the server refuses shows the server's reason (FR-35, UC-27 E2).
- **Credentials never touch disk or a command line.** A network call drops the user's credential helpers (`-c credential.helper=`) and adds a one-line helper that prints the username and token from two environment variables of that one process. Prompts are off, and the secret is never in a URL, the repository config or a file under `.git`.
- **User input is never an option:** a branch name, start point or clone URL that starts with `-` is refused before `git` runs, as in git-svc.

The commands (`clone`, `status`, `commit`, `branch`, `push`, `pull`; FR-84) and the merge request commands (FR-85) build on `gitops` and on the API client generated from `contracts/` (3.3.10).

#### 3.3.8 Quality attributes

| Attribute | How the design meets it |
|---|---|
| Security | Reachable only from the instance network; callers check access first. Paths come from UUIDs; user input never reaches a `git` option or a shell. Pushed objects are checked; hooks in repositories never run. Archives are marked untrusted. BundleService has its own port and network. The CLI keeps credentials out of files and command lines |
| Reliability | A repository appears whole or not at all. Events are at least once, from an outbox, to idempotent consumers; a lost push event is the one gap, and it is logged. Merges and deletions compare-and-swap refs, so a concurrent push is never overwritten |
| Performance | Git's own `upload-pack` serves clones (NFR-12). Reads stream and keep only what the answer needs. Background repacks keep repositories fast without slowing pushes |
| Scalability | One git-svc per storage root, protected by bounded work: 32 Git operations and 8 archives at once, fixed diff and message limits. The sharded layout keeps directories small |
| Operability | JSON logs with one line per call; gRPC health, `/healthz`, `/readyz`; slow repacks logged; configuration from the environment with safe defaults |
| Maintainability | One contract with comments on every field and a version note per change; seventeen ADRs; only `gitcmd` runs git; the layers keep business rules out of the handlers |

#### 3.3.9 Traceability

| Requirement | Design element | Section |
|---|---|---|
| FR-04, NFR-20 | `RepositoryPushed` from the push hook, the outbox and the relay; at-least-once delivery, `event_id` against duplicates | 3.3.3, 3.3.5 |
| FR-25 | `CreateRepository`: name rules, case-insensitive unique index, default branch `main` | 3.3.3, 3.3.5 |
| FR-26 | `DeleteRepository`: soft delete, trash, name free at once | 3.3.3, 3.3.5 |
| FR-27, NFR-27 | Smart HTTP with git's own `upload-pack` and `receive-pack`, for unmodified `git` | 3.3.4, 3.3.5 |
| FR-28 | Checked by the gateway; git-svc refuses a push without `X-Git2-User-Id` | 3.3.2, 3.3.4 |
| FR-30, FR-31, FR-32 | `RefService` and `CommitService`, with diff limits and streamed files | 3.3.4, 3.3.5 |
| FR-39, FR-40 | `CompareRefs` reads the current refs and returns the SHAs that anchor comments | 3.3.5 |
| FR-42, FR-43 | `CheckMerge` and `MergeBranches`: three strategies; conflicts and impossible fast-forwards reported | 3.3.5 |
| FR-51 (git-svc's part) | A merge writes the same `RepositoryPushed` as a push; `GetBlob` reads `.git2-ci.yml` at the pushed commit | 3.3.4, 3.3.5 |
| FR-55 (git-svc's part) | `GetArchive` gives a job its commit's files | 3.3.5 |
| FR-70, FR-71, FR-75, NFR-23 | `BundleService`: bundles while pushes go on; restore into the restored rows, checked by `git fetch` | 3.3.5, 3.3.6 |
| FR-07 | gRPC health, `/healthz`, `/readyz` | 3.3.4 |
| FR-83, FR-84 | The `git2` package and its `gitops` module | 3.3.7 |
| NFR-19 | Atomic create, cleanup of interrupted restores at startup, pushes that finish without their client | 3.3.5 |
| NFR-22 | A database fault is `INTERNAL` or `UNAVAILABLE`, never `UNAUTHENTICATED` | 3.3.4 |
| NFR-28 | `git.v1` in git2-codeplane, owner-approved changes, pinned tags | 3.3.4 |
| NFR-31 | Schema from git2's migrations; git-svc only checks it | 3.3.3 |

#### 3.3.10 Still to build

- **Protected branches** (WBS-7.1, FR-34 to FR-36; ADR 0018 proposed, git2-codeplane #33). git-svc stores the rules and, in a `pre-receive` hook, refuses disallowed pushes and every force-push and deletion of a protected branch. dash-api applies the merge rules and approvals before it calls `MergeBranches`. Waits for Dash's and Deploy's approval.
- **Git LFS** (FR-37, FR-70; git2-codeplane #61, in review): the LFS batch API, upload and download on port 9080, with objects inside each repository's directory so that trash and restore move them along; BundleService copies them in and out of backups.
- **Git over SSH** (FR-29, optional, WBS-5.3; git2-codeplane #55), decided at the W7 review.
- **Metrics and traces** (NFR-32, git2-codeplane #48).
- **Purging the trash and the orphan sweeper** (ADR 0005, git2-codeplane #53).
- **A read-only, non-root container** (NFR-35, #51) and **the git-svc image on GHCR** (#58).
- **Contract additions:** `UpdateRepository` (#59), a 64 KiB limit on commit messages in answers (#54), outbox status and skip (#60).
- **The CLI's commands** (FR-84, FR-85) on top of `gitops`, once git2 #77 is merged.

### 3.4 Dash

*Draft (Bilge Bostanbaşı).* dash-api and dash-web. Source: `docs/reports/software-design-dash.md` (#85).

### 3.5 Admin & Identity

*Draft (Zarif Beste Süner).* auth-svc, admin-api and admin-web (the console), including the health dashboard (FR-69) that reads each service's health endpoint.

---

## 4. Cross-cutting design

*Draft (editor).*

- 4.1 Security: authentication at the gateway and the APIs, trust between services.
- 4.2 Error rules (NFR-22).
- 4.3 Observability (NFR-32).
- 4.4 Backup and restore (NFR-23).

---

## 5. Requirements traceability

*Draft (editor).* One table across lanes, from each FR and NFR to its design section. The CI lane's rows are in 3.1.8.

---

## 6. Change log

| Version | Date | Author | Change |
|---|---|---|---|
| 0.1 | 11 Dec 2026 | Osman Yahya Akıncı | Skeleton of the document; Section 3.1, Pipelines (CI) |
| 0.2 | 11 Dec 2026 | Abdullah Akcan | Section 3.3, Git core |
