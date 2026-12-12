package dashapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Pipelines, jobs, job logs and artifacts (WBS-10.5, FR-56 to FR-61) come
// from ci-svc's PipelineService (ci.v1, contracts/ci). ci-svc checks no
// permissions and knows repositories only by ID, so every route runs after
// resolveRepo and then makes sure that the pipeline or job in the URL
// belongs to the repository in the URL. One from another repository is a
// 404, the same as one that does not exist: a reader of one repository must
// not reach another repository's logs by ID.

const (
	msgCIOff            = "pipelines are not available on this instance"
	msgPipelineNotFound = "pipeline not found"
	msgJobNotFound      = "job not found"
	msgArtifactNotFound = "artifact not found"

	// maxPageTokenLen bounds a page token before it reaches ci-svc.
	maxPageTokenLen = 1024
	// maxIdempotencyKeyLen bounds the client's Idempotency-Key. dash-api
	// puts its own prefix in front, and ci-svc takes up to 512 bytes.
	maxIdempotencyKeyLen = 200
	// maxArtifactBytes is the largest artifact dash-api serves, for the same
	// reason as maxRawBytes: a download must finish within the request
	// timeout.
	maxArtifactBytes = maxRawBytes
)

// requireCI answers 503 when the instance has no ci-svc.
func (h *Handler) requireCI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.deps.Pipelines == nil {
			httpx.Error(w, http.StatusServiceUnavailable, msgCIOff)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- JSON shapes ---

type pipelineJSON struct {
	ID           string       `json:"id"`
	Ref          string       `json:"ref"`
	CommitSHA    string       `json:"commit_sha"`
	Status       string       `json:"status"`
	Trigger      string       `json:"trigger"`
	TriggeredBy  *userRefJSON `json:"triggered_by"`
	ErrorMessage *string      `json:"error_message"`
	Stages       []stageJSON  `json:"stages"`
	CreatedAt    time.Time    `json:"created_at"`
	StartedAt    *time.Time   `json:"started_at"`
	FinishedAt   *time.Time   `json:"finished_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

type stageJSON struct {
	Name string    `json:"name"`
	Jobs []jobJSON `json:"jobs"`
}

type jobJSON struct {
	ID            string     `json:"id"`
	PipelineID    string     `json:"pipeline_id"`
	Name          string     `json:"name"`
	Stage         string     `json:"stage"`
	Status        string     `json:"status"`
	FailureReason *string    `json:"failure_reason"`
	ExitCode      *int32     `json:"exit_code"`
	Image         string     `json:"image"`
	LogSize       int64      `json:"log_size"`
	Attempt       int32      `json:"attempt"`
	RetryOfID     *string    `json:"retry_of_id"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

// pipelineSummaryJSON is what a job page and a merge request show of a
// pipeline.
type pipelineSummaryJSON struct {
	ID        string `json:"id"`
	Ref       string `json:"ref"`
	CommitSHA string `json:"commit_sha"`
	Status    string `json:"status"`
}

// jobDetailJSON is GET …/jobs/{id}: the job and its pipeline.
type jobDetailJSON struct {
	jobJSON
	Pipeline pipelineSummaryJSON `json:"pipeline"`
}

type pipelinePage struct {
	Pipelines     []pipelineJSON `json:"pipelines"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

type artifactJSON struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// A status this dash-api does not know yet, from a newer ci-svc, shows as
// not finished: the page keeps polling instead of claiming a result.
var (
	pipelineStatuses = map[civ1.PipelineStatus]string{
		civ1.PipelineStatus_PIPELINE_STATUS_PENDING:  "pending",
		civ1.PipelineStatus_PIPELINE_STATUS_RUNNING:  "running",
		civ1.PipelineStatus_PIPELINE_STATUS_SUCCESS:  "success",
		civ1.PipelineStatus_PIPELINE_STATUS_FAILED:   "failed",
		civ1.PipelineStatus_PIPELINE_STATUS_CANCELED: "canceled",
	}
	jobStatuses = map[civ1.JobStatus]string{
		civ1.JobStatus_JOB_STATUS_CREATED:  "created",
		civ1.JobStatus_JOB_STATUS_PENDING:  "pending",
		civ1.JobStatus_JOB_STATUS_RUNNING:  "running",
		civ1.JobStatus_JOB_STATUS_SUCCESS:  "success",
		civ1.JobStatus_JOB_STATUS_FAILED:   "failed",
		civ1.JobStatus_JOB_STATUS_CANCELED: "canceled",
		civ1.JobStatus_JOB_STATUS_SKIPPED:  "skipped",
	}
	// The names of FR-61.
	failureReasons = map[civ1.JobFailureReason]string{
		civ1.JobFailureReason_JOB_FAILURE_REASON_SCRIPT_FAILURE:        "script_failure",
		civ1.JobFailureReason_JOB_FAILURE_REASON_TIMEOUT:               "timeout",
		civ1.JobFailureReason_JOB_FAILURE_REASON_RUNNER_LOST:           "runner_lost",
		civ1.JobFailureReason_JOB_FAILURE_REASON_IMAGE_PULL_FAILURE:    "image_pull_failure",
		civ1.JobFailureReason_JOB_FAILURE_REASON_RUNNER_SYSTEM_FAILURE: "runner_system_failure",
	}
)

func pipelineStatus(s civ1.PipelineStatus) string {
	if v, ok := pipelineStatuses[s]; ok {
		return v
	}
	return "pending"
}

func jobStatus(s civ1.JobStatus) string {
	if v, ok := jobStatuses[s]; ok {
		return v
	}
	return "pending"
}

func pipelineTrigger(t civ1.PipelineTrigger) string {
	if t == civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL {
		return "manual"
	}
	return "push"
}

func optTime(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil {
		return nil
	}
	t := ts.AsTime()
	return &t
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toJob(j *civ1.Job) jobJSON {
	out := jobJSON{
		ID:         j.GetId(),
		PipelineID: j.GetPipelineId(),
		Name:       j.GetName(),
		Stage:      j.GetStage(),
		Status:     jobStatus(j.GetStatus()),
		Image:      j.GetImage(),
		LogSize:    j.GetLogSize(),
		Attempt:    j.GetAttempt(),
		RetryOfID:  optString(j.GetRetryOfId()),
		CreatedAt:  toTime(j.GetCreatedAt()),
		StartedAt:  optTime(j.GetStartedAt()),
		FinishedAt: optTime(j.GetFinishedAt()),
	}
	if reason, ok := failureReasons[j.GetFailureReason()]; ok {
		out.FailureReason = &reason
	}
	if j.ExitCode != nil {
		code := j.GetExitCode()
		out.ExitCode = &code
	}
	return out
}

func toPipelineSummary(p *civ1.Pipeline) pipelineSummaryJSON {
	return pipelineSummaryJSON{
		ID:        p.GetId(),
		Ref:       p.GetRef(),
		CommitSHA: p.GetCommitSha(),
		Status:    pipelineStatus(p.GetStatus()),
	}
}

// userRefs looks up the users that pipelines name, once per user in a
// request.
type userRefs struct {
	users UserDirectory
	seen  map[string]*userRefJSON
}

func (h *Handler) newUserRefs() *userRefs {
	return &userRefs{users: h.deps.Users, seen: map[string]*userRefJSON{}}
}

// ref returns the user with ID id, or nil for no ID, a malformed one or a
// user auth-svc no longer has. An error is a fault.
func (u *userRefs) ref(ctx context.Context, id string) (*userRefJSON, error) {
	if id == "" {
		return nil, nil
	}
	if v, ok := u.seen[id]; ok {
		return v, nil
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		u.seen[id] = nil
		return nil, nil
	}
	user, err := u.users.FindByID(ctx, uid)
	switch {
	case errors.Is(err, authsvc.ErrNotFound):
		u.seen[id] = nil
		return nil, nil
	case err != nil:
		return nil, err
	}
	v := &userRefJSON{ID: user.ID, Username: user.Username}
	u.seen[id] = v
	return v, nil
}

func (u *userRefs) pipeline(ctx context.Context, p *civ1.Pipeline) (pipelineJSON, error) {
	by, err := u.ref(ctx, p.GetTriggeredById())
	if err != nil {
		return pipelineJSON{}, err
	}
	out := pipelineJSON{
		ID:           p.GetId(),
		Ref:          p.GetRef(),
		CommitSHA:    p.GetCommitSha(),
		Status:       pipelineStatus(p.GetStatus()),
		Trigger:      pipelineTrigger(p.GetTrigger()),
		TriggeredBy:  by,
		ErrorMessage: optString(p.GetErrorMessage()),
		Stages:       make([]stageJSON, 0, len(p.GetStages())),
		CreatedAt:    toTime(p.GetCreatedAt()),
		StartedAt:    optTime(p.GetStartedAt()),
		FinishedAt:   optTime(p.GetFinishedAt()),
		UpdatedAt:    toTime(p.GetUpdatedAt()),
	}
	for _, s := range p.GetStages() {
		stage := stageJSON{Name: s.GetName(), Jobs: make([]jobJSON, 0, len(s.GetJobs()))}
		for _, j := range s.GetJobs() {
			stage.Jobs = append(stage.Jobs, toJob(j))
		}
		out.Stages = append(out.Stages, stage)
	}
	return out, nil
}

// writePipeline answers with one pipeline.
func (h *Handler) writePipeline(w http.ResponseWriter, r *http.Request, code int, p *civ1.Pipeline) {
	out, err := h.newUserRefs().pipeline(r.Context(), p)
	if err != nil {
		writeUnavailable(w, r, "find pipeline user", err)
		return
	}
	httpx.JSON(w, code, out)
}

// --- lookups that check the repository ---

// pathID reads the {id} of the URL as a UUID. Anything else cannot name a
// pipeline or job, so it answers 404 with notFound.
func pathID(w http.ResponseWriter, r *http.Request, notFound string) (string, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, notFound)
		return "", false
	}
	return id.String(), true
}

// inRepo says whether p belongs to the repository of the request.
func inRepo(r *http.Request, p *civ1.Pipeline) bool {
	id, err := uuid.Parse(p.GetRepositoryId())
	return err == nil && id == repoFrom(r.Context()).ID
}

// pipelineFor returns the pipeline of the URL if it belongs to the
// repository of the URL. Otherwise it answers itself and returns false.
func (h *Handler) pipelineFor(w http.ResponseWriter, r *http.Request) (*civ1.Pipeline, bool) {
	id, ok := pathID(w, r, msgPipelineNotFound)
	if !ok {
		return nil, false
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.GetPipeline(ctx, &civ1.GetPipelineRequest{Id: id})
	switch {
	case status.Code(err) == codes.NotFound || (err == nil && !inRepo(r, resp.GetPipeline())):
		httpx.Error(w, http.StatusNotFound, msgPipelineNotFound)
		return nil, false
	case err != nil:
		writeCIError(w, r, err)
		return nil, false
	}
	return resp.GetPipeline(), true
}

// jobFor returns the job of the URL and its pipeline if they belong to the
// repository of the URL. Otherwise it answers itself and returns false.
// A job carries only its pipeline's ID, so this takes two calls.
func (h *Handler) jobFor(w http.ResponseWriter, r *http.Request) (*civ1.Job, *civ1.Pipeline, bool) {
	id, ok := pathID(w, r, msgJobNotFound)
	if !ok {
		return nil, nil, false
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	jr, err := h.deps.Pipelines.GetJob(ctx, &civ1.GetJobRequest{Id: id})
	if status.Code(err) == codes.NotFound {
		httpx.Error(w, http.StatusNotFound, msgJobNotFound)
		return nil, nil, false
	}
	if err != nil {
		writeCIError(w, r, err)
		return nil, nil, false
	}
	pr, err := h.deps.Pipelines.GetPipeline(ctx, &civ1.GetPipelineRequest{Id: jr.GetJob().GetPipelineId()})
	switch {
	case status.Code(err) == codes.NotFound || (err == nil && !inRepo(r, pr.GetPipeline())):
		httpx.Error(w, http.StatusNotFound, msgJobNotFound)
		return nil, nil, false
	case err != nil:
		writeCIError(w, r, err)
		return nil, nil, false
	}
	return jr.GetJob(), pr.GetPipeline(), true
}

// idempotencyKey is the key a retry sends to ci-svc. Dash makes one per
// click and sends it again when it repeats the request, so a
// repeat never starts a second run (ci.v1). Without the header every
// request gets a key of its own. The caller's ID goes in front, so one
// user's key can never match another's.
func idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	k := r.Header.Get("Idempotency-Key")
	if k == "" {
		k = uuid.NewString()
	} else if len(k) > maxIdempotencyKeyLen || !printableASCII(k) {
		httpx.Error(w, http.StatusBadRequest,
			"Idempotency-Key must be 1 to "+strconv.Itoa(maxIdempotencyKeyLen)+" printable ASCII characters")
		return "", false
	}
	return "dash-api:" + authsvc.UserID(r.Context()).String() + ":" + k, true
}

const msgFullRef = "ref must be a full ref name, such as refs/heads/main"

// isFullRef: ci-svc keeps pipelines under full branch and tag names.
func isFullRef(ref string) bool {
	return strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/")
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// --- routes ---

// listPipelines answers GET …/pipelines (ListPipelines): newest first, each
// with its jobs, optionally for one full ref name. Page tokens are
// ci-svc's, bound to the repository and ref, and passed through.
func (h *Handler) listPipelines(w http.ResponseWriter, r *http.Request) {
	size, ok := pageSize(w, r)
	if !ok {
		return
	}
	ref, ok := queryParam(w, r, "ref", maxRefLen)
	if !ok {
		return
	}
	if ref != "" && !isFullRef(ref) {
		httpx.Error(w, http.StatusBadRequest, msgFullRef)
		return
	}
	token, ok := queryParam(w, r, "page_token", maxPageTokenLen)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.ListPipelines(ctx, &civ1.ListPipelinesRequest{
		RepositoryId: repoFrom(r.Context()).ID.String(),
		Ref:          ref,
		PageSize:     size,
		PageToken:    token,
	})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	users := h.newUserRefs()
	page := pipelinePage{Pipelines: make([]pipelineJSON, 0, len(resp.GetPipelines())), NextPageToken: resp.GetNextPageToken()}
	for _, p := range resp.GetPipelines() {
		out, err := users.pipeline(r.Context(), p)
		if err != nil {
			writeUnavailable(w, r, "find pipeline user", err)
			return
		}
		page.Pipelines = append(page.Pipelines, out)
	}
	httpx.JSON(w, http.StatusOK, page)
}

// getPipeline answers GET …/pipelines/{id}.
func (h *Handler) getPipeline(w http.ResponseWriter, r *http.Request) {
	if p, ok := h.pipelineFor(w, r); ok {
		h.writePipeline(w, r, http.StatusOK, p)
	}
}

// cancelPipeline answers POST …/pipelines/{id}/cancel (write, FR-60).
// Running jobs may still show running until their runner stops them, within
// about 15 s; canceling a finished pipeline changes nothing.
func (h *Handler) cancelPipeline(w http.ResponseWriter, r *http.Request) {
	p, ok := h.pipelineFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.CancelPipeline(ctx, &civ1.CancelPipelineRequest{Id: p.GetId()})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	h.writePipeline(w, r, http.StatusOK, resp.GetPipeline())
}

type runPipelineBody struct {
	// Ref is the branch or tag to run, as a full ref name.
	Ref string `json:"ref"`
}

// runPipeline answers POST …/pipelines (write, FR-60): a manual pipeline
// for the newest commit of a branch or tag, started by the caller.
// dash-api reads that commit from git-svc first, since TriggerPipeline
// needs it. 201 with the pipeline, or 200 when the Idempotency-Key already
// made it.
func (h *Handler) runPipeline(w http.ResponseWriter, r *http.Request) {
	var body runPipelineBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.Ref) > maxRefLen || !isFullRef(body.Ref) {
		httpx.Error(w, http.StatusBadRequest, msgFullRef)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	repoID := repoFrom(r.Context()).ID.String()
	ctx, cancel := rpcContext(r)
	defer cancel()
	commits, err := h.deps.Commits.ListCommits(ctx, &gitv1.ListCommitsRequest{RepositoryId: repoID, Ref: body.Ref, PageSize: 1})
	switch code := status.Code(err); {
	case code == codes.NotFound || code == codes.InvalidArgument || (err == nil && len(commits.GetCommits()) == 0):
		httpx.Error(w, http.StatusBadRequest, "ref does not exist")
		return
	case err != nil:
		writeGitError(w, r, err)
		return
	}
	resp, err := h.deps.Pipelines.TriggerPipeline(ctx, &civ1.TriggerPipelineRequest{
		RepositoryId:   repoID,
		Ref:            body.Ref,
		CommitSha:      commits.GetCommits()[0].GetSha(),
		Trigger:        civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL,
		TriggeredById:  authsvc.UserID(r.Context()).String(),
		IdempotencyKey: key,
	})
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		httpx.Error(w, http.StatusConflict, "the commit has no .git2-ci.yml")
		return
	case codes.AlreadyExists:
		httpx.Error(w, http.StatusConflict, "Idempotency-Key was used for another request")
		return
	default:
		writeCIError(w, r, err)
		return
	}
	code := http.StatusOK
	if resp.GetCreated() {
		code = http.StatusCreated
	}
	h.writePipeline(w, r, code, resp.GetPipeline())
}

// retryPipeline answers POST …/pipelines/{id}/retry (write, FR-60): a new
// pipeline for the same ref and commit, started by the caller. ci.v1 has
// no pipeline retry; this is what it advises for running every job again.
// 201 with the new pipeline, or 200 when the Idempotency-Key already made
// it.
func (h *Handler) retryPipeline(w http.ResponseWriter, r *http.Request) {
	p, ok := h.pipelineFor(w, r)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.TriggerPipeline(ctx, &civ1.TriggerPipelineRequest{
		RepositoryId:   p.GetRepositoryId(),
		Ref:            p.GetRef(),
		CommitSha:      p.GetCommitSha(),
		Trigger:        civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL,
		TriggeredById:  authsvc.UserID(r.Context()).String(),
		IdempotencyKey: key,
	})
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		// The commit's .git2-ci.yml is gone: only possible for a pipeline
		// that failed before any job ran.
		httpx.Error(w, http.StatusConflict, "the commit has no .git2-ci.yml")
		return
	case codes.AlreadyExists:
		httpx.Error(w, http.StatusConflict, "Idempotency-Key was used for another request")
		return
	default:
		writeCIError(w, r, err)
		return
	}
	code := http.StatusOK
	if resp.GetCreated() {
		code = http.StatusCreated
	}
	h.writePipeline(w, r, code, resp.GetPipeline())
}

// getJob answers GET …/jobs/{id}: the job, any attempt, with a summary of
// its pipeline.
func (h *Handler) getJob(w http.ResponseWriter, r *http.Request) {
	job, p, ok := h.jobFor(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusOK, jobDetailJSON{jobJSON: toJob(job), Pipeline: toPipelineSummary(p)})
}

// retryJob answers POST …/jobs/{id}/retry (write, FR-60): a new attempt of
// the job, and of the later jobs that never ran. ci-svc refuses with
// FAILED_PRECONDITION (409) while the pipeline runs, for an attempt that is
// not the newest, or for a job that was skipped.
func (h *Handler) retryJob(w http.ResponseWriter, r *http.Request) {
	job, _, ok := h.jobFor(w, r)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.RetryJob(ctx, &civ1.RetryJobRequest{
		JobId:          job.GetId(),
		IdempotencyKey: key,
		TriggeredById:  authsvc.UserID(r.Context()).String(),
	})
	switch status.Code(err) {
	case codes.OK:
	case codes.AlreadyExists:
		httpx.Error(w, http.StatusConflict, "Idempotency-Key was used for another request")
		return
	default:
		writeCIError(w, r, err)
		return
	}
	code := http.StatusOK
	if resp.GetCreated() {
		code = http.StatusCreated
	}
	httpx.JSON(w, code, jobDetailJSON{jobJSON: toJob(resp.GetJob()), Pipeline: toPipelineSummary(resp.GetPipeline())})
}

// listArtifacts answers GET …/jobs/{id}/artifacts (FR-57): the files the
// job attempt kept and that have not expired. Often empty: a job keeps
// artifacts only when its script succeeded.
func (h *Handler) listArtifacts(w http.ResponseWriter, r *http.Request) {
	job, _, ok := h.jobFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.ListArtifacts(ctx, &civ1.ListArtifactsRequest{JobId: job.GetId()})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	out := struct {
		Artifacts []artifactJSON `json:"artifacts"`
	}{Artifacts: make([]artifactJSON, 0, len(resp.GetArtifacts()))}
	for _, a := range resp.GetArtifacts() {
		out.Artifacts = append(out.Artifacts, artifactJSON{
			Name:      a.GetName(),
			Size:      a.GetSizeBytes(),
			SHA256:    a.GetSha256(),
			CreatedAt: toTime(a.GetCreatedAt()),
			ExpiresAt: toTime(a.GetExpiresAt()),
		})
	}
	httpx.JSON(w, http.StatusOK, out)
}

// downloadArtifact answers GET …/jobs/{id}/artifacts/{name} with the
// artifact's bytes, as a download that cannot run as a page, like /raw.
// The size comes from ListArtifacts, so one over maxArtifactBytes is
// refused with 413 before anything is written. Once the 200 is sent, a
// failure cuts the response.
func (h *Handler) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	job, _, ok := h.jobFor(w, r)
	if !ok {
		return
	}
	listCtx, cancelList := rpcContext(r)
	defer cancelList()
	list, err := h.deps.Pipelines.ListArtifacts(listCtx, &civ1.ListArtifactsRequest{JobId: job.GetId()})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	var art *civ1.Artifact
	for _, a := range list.GetArtifacts() {
		if a.GetName() == name {
			art = a
			break
		}
	}
	if art == nil {
		httpx.Error(w, http.StatusNotFound, msgArtifactNotFound)
		return
	}
	size := art.GetSizeBytes()
	if size > maxArtifactBytes {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "artifact is larger than 10 MiB, more than Dash can download")
		return
	}

	// No rpcTimeout: the request's own deadline bounds the stream.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stream, err := h.deps.Pipelines.DownloadArtifact(ctx, &civ1.DownloadArtifactRequest{JobId: job.GetId(), Name: name})
	if err != nil {
		writeArtifactError(w, r, err)
		return
	}
	first, err := stream.Recv()
	switch {
	case errors.Is(err, io.EOF) && size == 0:
		first = &civ1.DownloadArtifactResponse{}
	case errors.Is(err, io.EOF):
		logFault(r, "DownloadArtifact", errors.New("stream ended before any data"))
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	case err != nil:
		writeArtifactError(w, r, err)
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Disposition", attachment(name))
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Cache-Control", "private")
	hdr.Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)

	written := int64(0)
	for msg := first; ; {
		data := msg.GetData()
		if written+int64(len(data)) > size {
			abort(r, fmt.Errorf("ci-svc sent more than the listed %d bytes", size))
		}
		if _, err := w.Write(data); err != nil {
			return // the client went away
		}
		written += int64(len(data))

		msg, err = stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			abort(r, fmt.Errorf("DownloadArtifact stream: %w", err))
		}
	}
	if written != size {
		abort(r, fmt.Errorf("ci-svc sent %d of the listed %d bytes", written, size))
	}
}

// writeArtifactError answers a DownloadArtifact that failed before any
// byte was sent. An instance without a bucket keeps no artifacts at all.
func writeArtifactError(w http.ResponseWriter, r *http.Request, err error) {
	switch status.Code(err) {
	case codes.NotFound:
		httpx.Error(w, http.StatusNotFound, msgArtifactNotFound)
	case codes.FailedPrecondition:
		logFault(r, "DownloadArtifact", err)
		httpx.Error(w, http.StatusServiceUnavailable, "artifact storage is not configured")
	default:
		writeCIError(w, r, err)
	}
}
