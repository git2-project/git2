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
| **Document version** | 0.3 (draft of 12 Dec 2026) |

> **Draft.** This is the skeleton of the combined design document. **Section 3.1, Pipelines (CI)**, **Section 3.2, Platform & Backup**, and **Section 3.3, Git core**, are written. Each part marked *Draft* waits for its owner; the editor merges the lane sections, writes the shared parts and renumbers.
>
> Lane sections written so far for the Software Design Report (#79):
> - Pipelines (CI): Section 3.1 below, brought up to date on 11 Dec from git2-runner `docs/reports/software-design-ci.md` (git2-runner #63).
> - Dash: `docs/reports/software-design-dash.md` (#85).
> - Platform & Backup: Section 3.2 below, brought up to date on 12 Dec from git2-deploy `docs/reports/software-design-platform.md` (git2-deploy #39).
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

*Draft (Platform & Backup).* With TLS, Compose publishes 443 and 80, and 9091 when CI is on. Without TLS the gateway is on loopback 8080. Helm uses the gateway's LoadBalancer. Detail is in 3.2.2. Build hosts are the CI lane (3.1).

### 2.3 Events between services

*Draft (editor).* Outboxes, `events.v1.EventSink`, relays, at-least-once delivery, and who subscribes to what. The CI lane's part is in 3.1.4 and 3.1.5; backup-svc's outbox is in 3.2.4; git-svc's outbox and relay are in 3.3.3 and 3.3.5.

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

Owner: Ceyda Akın. The design **as built** in git2-deploy and in git2's `gateway/` on 12 Dec 2026. Helm (git2-deploy #44) and the bucket drivers with the nightly schedule (git2-deploy #46) are merged. backup-svc's process, its migration and `git2ctl restore` are still to build (WBS-12.3). ADR numbers are git2-deploy's (`docs/decisions/`).

#### 3.2.1 Purpose and scope

The lane owns how an instance is reached, installed, upgraded and brought back:

- **the gateway**, the one public entry: TLS, routing, the sign-in check, Git over HTTPS;
- **packaging**: one image per service, Compose for a single host, `git2ctl install` and `upgrade`, and the Helm chart;
- **backup**: an encrypted snapshot of the whole instance. The writer and the checker are a library today; the service and the restore command come with WBS-12.3.

Images and the reference instance are the Pipelines lane (3.1, FR-80 to FR-82). Console backup screens are the Admin lane.

#### 3.2.2 Architecture

```mermaid
flowchart LR
  user(["browser, git client"])
  subgraph instance["git2 instance"]
    gw["gateway<br/>:443 TLS, :80 redirect"]
    core["git2 core"]
    gitsvc["git-svc"]
    backup["backup-svc"]
    pg[("PostgreSQL")]
    redis[("Redis<br/>no persistence")]
    migrate["migrate<br/>one-shot"]
  end
  bucket[("bucket")]
  op(["operator"]) -- "git2ctl" --> instance
  user -- HTTPS --> gw
  gw -- "/api, X-Real-IP" --> core
  gw -- "Git, X-Git2-User-Id" --> gitsvc
  gw -. "sign-in limits" .-> redis
  migrate --> pg
  core --> pg
  gitsvc --> pg
  backup -- "pg_dump" --> pg
  backup -- "bundles" --> gitsvc
  backup -- "snapshot" --> bucket
```

*Figure 3.2-1. Clients reach the instance through the gateway. Arrows point from the caller.*

- **The gateway is its own process** (ADR 0004). It holds nothing durable: TLS, HSTS, the HTTP redirect, both web apps, and the sign-in check, which reuses auth-svc. It strips client `X-Git2-*`, `X-Real-IP` and `X-Forwarded-*` and sets its own (FR-99). An API call has a 30 s timeout; a push is streamed, and a silent stream is cut after 5 minutes.
- **migrate applies git2's migrations and exits.** Services wait for it. Redis is not persisted and is not in a snapshot (NFR-21). With TLS, Compose publishes 443 and 80, and the runner port 9091 when CI is on. Without TLS the gateway is on loopback 8080. Helm uses the gateway's LoadBalancer, a migrate Job and a NetworkPolicy, with one git-svc per volume (NFR-25). Service containers are non-root and read-only, with no capabilities (NFR-35). The one-shot that prepares the CI bucket runs as root.

| ADR | Decision |
|---|---|
| 0001 | Image recipes live in git2-deploy and build from the source repos |
| 0002 | PostgreSQL 18, Redis without persistence, a one-shot migrate, hardened containers |
| 0003 | backup-svc and `backup.v1` live in git2-deploy, one format for write and restore |
| 0004 | The gateway is its own process and the only public port |
| 0005 | ci-svc comes from git2-runner's image, pinned by commit |
| 0006 | Gateway LoadBalancer with TLS, a migrate Job, an always-on NetworkPolicy |

#### 3.2.3 Data design

Users, repositories and pipelines belong to other lanes. This lane's own rows are the backup schedule and the snapshot runs.

```mermaid
erDiagram
  backup_settings ||--o{ snapshots : "schedules"
  snapshots ||--o{ outbox : "SnapshotFinished, SnapshotDeleted"
  backup_settings {
    int id PK "always 1"
    text schedule "cron, UTC"
    int retention_count "1..365"
  }
  snapshots {
    uuid id PK
    text state "PENDING, RUNNING, SUCCEEDED, FAILED"
    text trigger "MANUAL, SCHEDULED"
    uuid request_id UK
    bigint size_bytes
    text failure_reason "no secrets"
  }
  outbox {
    uuid event_id PK
    text type "backup.v1.*"
    timestamptz delivered_at
  }
```

*Figure 3.2-2. Schema `backup_svc`, designed from `backup.v1`. The migration is git2 #99 and lands with WBS-12.3.*

- At most one snapshot is `PENDING` or `RUNNING`. The same `request_id` returns that snapshot. A different `CreateSnapshot` gets `ABORTED`.
- Bucket credentials and the public age recipient stay in `git2.yaml`. The recipient is shown read-only with the destination (FR-65). The private key stays with the operator, off the server, and is not in the snapshot (NFR-05).

Format version 1 (`docs/api/snapshot-format.md` in git2-deploy):

```
backups/<UTC time>_<snapshot-id>/
  snapshot.tar.zst.age    dump, one bundle per repository, git2.yaml, secrets, manifest.json last
  snapshot.json           archive size and sha256, no secrets
backups/latest            the newest succeeded snapshot, written last
```

`snapshot.json` and `latest` follow the upload, so a half-written snapshot is never restored. Redis and `ci/artifacts/` bytes are left out; the artifact rows are in the dump. The dump is one repeatable-read transaction and runs before the bundles (FR-71). A repository created in between has no row, and the sweeper removes it. LFS objects (FR-70) wait on the Git lane (3.3).

#### 3.2.4 Interface design

| Interface | Who | Notes |
|---|---|---|
| Public HTTPS | gateway | `/api/*`, `/<owner>/<repo>.git/*`, `/admin/*`, both web apps. Contract v0.1 |
| Trusted headers | gateway | `X-Real-IP`, `X-Request-Id`, `X-Git2-User-Id`, set only here (FR-99) |
| `backup.v1.BackupService` | backup-svc, called by admin-api | `CreateSnapshot` (idempotent by `request_id`), `GetSnapshot`, `ListSnapshots`, `DeleteSnapshot`, `Get/UpdateBackupSettings` |
| `backup.v1` events | backup-svc outbox, to admin-api's audit log | `SnapshotFinished`, `SnapshotDeleted`, `BackupSettingsChanged`, at least once |
| Snapshot format v1 | the writer; `git2ctl restore` reads it | No RPC. A restore works with no instance running |
| `git2ctl` | operators | `install` and `upgrade` are built; `restore` comes with WBS-12.3 |

The API accepts an access token or a personal access token (FR-03, git2 #63, merged 11 Dec). Git over HTTPS is HTTP Basic: the username and a personal access token as the password. The account password does not work. The gateway answers `401` for a missing, expired or tampered token, and for a revoked one when Redis answers, before git2 core; `404` for a repository the caller may not see; `403` when a read-only token is used to push; and `429` with `Retry-After` after 30 Git failures per IP or 100 per username in 10 minutes. A database or upstream fault is `503`, never `401` (NFR-22). A Redis fault fails open: signature and expiry are still checked, and revocation, the disabled-account marker and the Git sign-in limit are skipped. backup-svc does not authorize: admin-api does. API rate limits (FR-05, WBS-1.4) are not built.

#### 3.2.5 Dynamic behaviour

On a push the checks in 3.2.4 run first. The pack is then streamed to git-svc with `X-Git2-User-Id`; the token is not forwarded.

`git2ctl install` checks Docker, Compose, leftovers, the TLS files, free ports and an `https://` URL before it writes anything. Plain HTTP is only for loopback (NFR-04). It writes `git2.yaml` and `.env` at mode 0600 and waits for `/readyz`. `upgrade` migrates first. Migrations are additive, so the old release still runs on the new schema (FR-77, FR-78).

```mermaid
sequenceDiagram
  participant S as backup-svc
  participant PG as PostgreSQL
  participant G as git-svc
  participant B as bucket
  participant C as git2ctl restore
  S->>PG: PENDING, then RUNNING
  S->>PG: pg_dump, one repeatable-read transaction
  S->>G: one bundle per repository
  S->>B: archive, then snapshot.json, then latest
  S->>PG: SUCCEEDED, SnapshotFinished
  Note over C,B: later, on a new server
  C->>B: latest, then snapshot.json
  C->>C: sha256, decrypt, check the manifest
  C->>C: only then restore the database, repositories, config and secrets
```

*Figure 3.2-3. A snapshot, and a restore onto a new server (FR-71, FR-76, NFR-23). The restore command is WBS-12.3.*

A run is `PENDING`, then `RUNNING`, then `SUCCEEDED` or `FAILED`, with a reason that holds no secrets. `git2ctl restore` checks the archive sha256 before it decrypts, then every manifest entry, and only then writes. A wrong key or a damaged file stops with nothing written (FR-76). Retention keeps 1 to 365 succeeded snapshots and deletes old ones only after the next one reaches `SUCCEEDED` (FR-100).

#### 3.2.6 Traceability and what is left

| Requirement | Design | Section |
|---|---|---|
| FR-02, NFR-04, NFR-35 | Gateway TLS ports; CI also publishes 9091; service containers are hardened | 3.2.2 |
| FR-03, FR-99 | Access token or PAT; trusted headers set only here | 3.2.4 |
| FR-70, FR-71, NFR-05 | age archive, dump then bundles, key off the bucket | 3.2.3 |
| FR-72, FR-73, FR-100, NFR-26 | S3 or disk, nightly schedule, retention after success | 3.2.3, 3.2.5 |
| FR-74 | Snapshot row: state, size, failure reason. The Console is Admin | 3.2.3 |
| FR-75, FR-76, NFR-23 | Restore checks checksums, then writes. The command is WBS-12.3 | 3.2.5 |
| FR-77, FR-78, FR-79, NFR-25 | `git2ctl install` and `upgrade`; Compose and Helm | 3.2.2, 3.2.5 |
| NFR-21, NFR-22 | Redis is not durable. A database or upstream fault is 503, never 401; a Redis fault fails open | 3.2.2, 3.2.4 |

**Still to build:**

- API rate limits and cached reads (FR-05, WBS-1.4, git2-deploy #32). Git sign-in limits are already in the gateway.
- backup-svc as a process, the `backup_svc` migration (git2 #99) and `git2ctl restore` (FR-75, WBS-12.3, M4 on 18 Dec). The snapshot library, the bucket drivers and the nightly schedule are built.
- The install and administration guide (WBS-16.1).
- A restore does not yet check who wrote a snapshot. Behind an Ingress, the gateway still has to read `X-Forwarded-For` only from trusted proxies.

### 3.3 Git core: git-svc and the git2 CLI

Owner: Abdullah Akcan. The design **as built** in git2-codeplane on 11 Dec 2026 (`v0.5.0` plus `3dc0697`). ADR numbers are git2-codeplane's (`docs/decisions/`).

#### 3.3.1 Purpose and scope

The lane keeps every repository and speaks Git. It owns:
- **git-svc**, the Git engine. Developers clone and push through it with an unmodified `git`; Dash reads files, history and diffs and merges through it; ci-svc gets each job's files from it; backup-svc saves and restores repositories through it.
- **The local Git part of the `git2` CLI** (`cli/` in git2, WBS-14.1).

Access checks and owner names are outside git-svc: the gateway handles them for Git routes, dash-api for API calls.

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
  end
  disk[("storage root<br/>bare repositories")]
  pg[("PostgreSQL<br/>schema git_svc")]
  dev -- "HTTPS: clone, fetch, push" --> gw
  gw -- "HTTP + X-Git2-User-Id" --> http
  gw -- "FindRepository" --> grpc
  dash -- "reads, compare, merge" --> grpc
  ci -- "GetBlob, GetArchive" --> grpc
  bk -- "bundles" --> bport
  relay -- "EventSink.Deliver" --> ci
  http --> disk
  grpc --> disk
  bport --> disk
  http --> pg
  grpc --> pg
  relay --> pg
```

*Figure 3.3-1. git-svc, its callers and its state. Arrows point from the caller.*

- **Git is the source of truth** for objects and refs, on disk. PostgreSQL holds only repository rows and the event outbox. git-svc does not use Redis.
- **Built on the `git` program**, as risk R-13's mitigation asks: `upload-pack` and `receive-pack` for clone and push, `merge-tree`, `commit-tree` and `update-ref` for merges, and `archive` and `bundle` for CI and backups. Only one package runs git: no shell, explicit arguments, a timeout on every call.
- **IDs only** (ADR 0002). git-svc knows a repository by its UUID. Disk paths come from the ID alone, so user input never reaches a path, and a renamed owner changes nothing.
- **No authentication.** git-svc is reachable only on the instance network, and its callers check permissions first (FR-28).
- **BundleService has its own port**, because it reads every owner's repositories. A wrong caller is easy to spot in review and can be blocked at the network.
- **One replica per storage root.** Repositories live on a local volume.

| ADR | Decision |
|---|---|
| 0004 | The `git.v1` contract lives in git2-codeplane; consumers pin a release tag |
| 0005 | A repository is created in `tmp/` and renamed into place, so it appears whole or not at all; a delete moves it to `trash/` |
| 0006 | The schema comes from git2's migrations; git-svc only checks it |
| 0012 | git-svc serves Smart HTTP itself, and a hook records each push |
| 0014 | A relay delivers outbox events to `EventSink` subscribers, at least once |
| 0015 | Backups are Git bundles |
| 0016 | CI jobs get a commit as a `git archive` tar |
| 0017 | Merges run on the bare repository, with no working tree |

#### 3.3.3 Data design

Repositories are bare repositories at `repositories/<shard>/<id>.git` under `GIT2_STORAGE_ROOT`. The shard is the ID's first two hex characters.

```mermaid
erDiagram
  REPOSITORIES ||--o{ OUTBOX : "aggregate_id"
  REPOSITORIES {
    uuid id PK
    uuid owner_id
    text name "unique per owner, ignoring case, while live"
    text default_branch
    text description
    timestamptz deleted_at "NULL while live"
  }
  OUTBOX {
    bigint id PK
    uuid event_id UK
    uuid aggregate_id
    text event_type
    jsonb payload
    timestamptz published_at "NULL until delivered"
  }
```

*Figure 3.3-2. The `git_svc` schema (migration 002).*

- A deleted repository keeps its row with `deleted_at`, and its name is free again at once (FR-26).
- Events: `RepositoryCreated`, `RepositoryDeleted` and `RepositoryPushed`. A push, a merge or a branch deletion writes `RepositoryPushed`, with one `ref`, `old_sha`, `new_sha` and `forced` per changed ref.
- Delivered events are deleted after 7 days.

#### 3.3.4 Interface design

`git.v1` is gRPC. Every RPC has its own request and response, IDs are UUID strings, and lists return pages of 50 (ADR 0008).

| Service (port) | RPCs | Client |
|---|---|---|
| `RepositoryService` (9090) | Create, Get, Find (by owner and name), List, Delete | dash-api, gateway |
| `RefService`, `CommitService` (9090) | branches, tags, trees, files, commits with diffs; `GetArchive` | dash-api; ci-svc |
| `DiffService`, `OperationService` (9090) | `CompareRefs`; `CheckMerge`, `MergeBranches`, `DeleteBranch` | dash-api |
| `BundleService` (9091) | list all repositories, create and restore bundles | backup-svc, `git2ctl restore` |
| Smart HTTP (9080) | clone, fetch and push at `/<id>.git/...`; `/healthz`, `/readyz` | gateway, probes |

- **Reads and writes are split.** Only `OperationService` moves branches outside a push.
- **Pushes need a user.** A push needs the `X-Git2-User-Id` header, which only the gateway sets; without it, the answer is `403`.
- **Errors never leak internals.** Paths, SQL and git's text are logged, not returned. A database fault is `INTERNAL` or `UNAVAILABLE`, never `UNAUTHENTICATED` (NFR-22).

#### 3.3.5 Dynamic behaviour

```mermaid
sequenceDiagram
  autonumber
  participant U as Developer (git)
  participant GW as gateway
  participant H as git-svc (port 9080)
  participant RP as git receive-pack
  participant DB as PostgreSQL
  participant C as ci-svc
  U->>GW: git push
  GW->>GW: sign in, check write access
  GW->>H: POST /{id}.git/git-receive-pack, X-Git2-User-Id
  H->>RP: stream the push (every object checked)
  RP->>RP: update the refs
  RP-->>U: result per ref
  RP->>H: post-receive hook: the updated refs
  H->>DB: RepositoryPushed in git_svc.outbox
  H->>C: relay: EventSink.Deliver, retried until OK
```

*Figure 3.3-3. A push and its event (FR-04).*

- **The event reports only refs that changed.** Its lines come from the hook, which git runs only for updates it applied.
- **The event comes after the push.** Refs and rows cannot share a transaction. If git-svc stops in between, the push stands without an event, and the loss is logged; an event without a push never happens.
- **Delivery is at least once** (NFR-20). A subscriber that is down is retried with backoff up to a minute, and consumers drop duplicates by `event_id`.
- **Merges** (FR-42, FR-43):
  1. `CheckMerge` reports `CLEAN`, `CONFLICTS`, `ALREADY_MERGED` or `UNRELATED`.
  2. `MergeBranches` makes a merge commit, a squash or a fast-forward. It merges only the source commit the reviewers saw.
  3. It moves the target with `update-ref <new> <old>`, so a concurrent push is never overwritten.
  4. It writes the same `RepositoryPushed` as a push, so CI runs on the target.
- **CI and backups.** `GetArchive` streams a commit's files exactly as committed. At most 8 archives are written at once. `RestoreBundle` rebuilds a repository with `git fetch`, which checks every object, and writes no event.
- **Bounded work.** At most 32 Git operations run at once; more get `503`. A stalled client is cut after 5 minutes. Diffs stop at 300 files and 2 MiB.

**The CLI.** The commands and the terminal UI share one module, `gitops` (git2 #77, in review). It runs `git` with time limits and shows git's errors unchanged (FR-35). It passes credentials through a one-off helper, so they never land in a file or a command line.

#### 3.3.6 Traceability and what is left

| Requirement | Design | Section |
|---|---|---|
| FR-04, NFR-20 | Push hook, outbox, relay | 3.3.5 |
| FR-25, FR-26 | `RepositoryService`, soft delete | 3.3.3, 3.3.4 |
| FR-27, NFR-27 | Smart HTTP with git's own programs | 3.3.4 |
| FR-30–32, FR-39 | `RefService`, `CommitService`, `CompareRefs` | 3.3.4 |
| FR-42, FR-43 | `CheckMerge`, `MergeBranches` | 3.3.5 |
| FR-70, FR-71 | `BundleService` | 3.3.5 |
| FR-84 | `gitops` | 3.3.5 |
| NFR-22, NFR-31 | Error rules; schema from git2's migrations | 3.3.3, 3.3.4 |

**Still to build:**
- protected branches (FR-34–36, ADR 0018 proposed);
- Git LFS (FR-37, git2-codeplane #61 in review);
- SSH (FR-29, optional);
- metrics (NFR-32);
- purging the trash;
- the CLI's commands on top of `gitops` (FR-84, FR-85).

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
- 4.4 Backup and restore (NFR-23). The lane's design is in 3.2.

---

## 5. Requirements traceability

*Draft (editor).* One table across lanes, from each FR and NFR to its design section. The CI lane's rows are in 3.1.8, the Platform lane's in 3.2.6, and the Git lane's in 3.3.6.

---

## 6. Change log

| Version | Date | Author | Change |
|---|---|---|---|
| 0.1 | 11 Dec 2026 | Osman Yahya Akıncı | Skeleton of the document; Section 3.1, Pipelines (CI) |
| 0.2 | 11 Dec 2026 | Abdullah Akcan | Section 3.3, Git core |
| 0.3 | 12 Dec 2026 | Ceyda Akın | Section 3.2, Platform & Backup |
