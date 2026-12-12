package dashapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// --- ci-svc fake, served over the harness's bufconn ---

type fakePipelines struct {
	civ1.UnimplementedPipelineServiceServer
	mu        sync.Mutex
	pipelines map[string]*civ1.Pipeline
	jobs      map[string]*civ1.Job
	// err, when set, fails GetPipeline and GetJob.
	err error

	list      func(*civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error)
	cancel    func(*civ1.CancelPipelineRequest) (*civ1.CancelPipelineResponse, error)
	trigger   func(*civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error)
	retry     func(*civ1.RetryJobRequest) (*civ1.RetryJobResponse, error)
	log       func(*civ1.StreamJobLogRequest, grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error
	artifacts func(*civ1.ListArtifactsRequest) (*civ1.ListArtifactsResponse, error)
	download  func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error
}

func newFakePipelines() *fakePipelines {
	return &fakePipelines{pipelines: map[string]*civ1.Pipeline{}, jobs: map[string]*civ1.Job{}}
}

// add stores p and its jobs.
func (f *fakePipelines) add(p *civ1.Pipeline) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pipelines[p.GetId()] = p
	for _, s := range p.GetStages() {
		for _, j := range s.GetJobs() {
			f.jobs[j.GetId()] = j
		}
	}
}

func (f *fakePipelines) GetPipeline(_ context.Context, req *civ1.GetPipelineRequest) (*civ1.GetPipelineResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	p, ok := f.pipelines[req.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no pipeline has this ID")
	}
	return &civ1.GetPipelineResponse{Pipeline: p}, nil
}

func (f *fakePipelines) GetJob(_ context.Context, req *civ1.GetJobRequest) (*civ1.GetJobResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	j, ok := f.jobs[req.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no job has this ID")
	}
	return &civ1.GetJobResponse{Job: j}, nil
}

func (f *fakePipelines) ListPipelines(ctx context.Context, req *civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
	if f.list == nil {
		return f.UnimplementedPipelineServiceServer.ListPipelines(ctx, req)
	}
	return f.list(req)
}

func (f *fakePipelines) CancelPipeline(ctx context.Context, req *civ1.CancelPipelineRequest) (*civ1.CancelPipelineResponse, error) {
	if f.cancel == nil {
		return f.UnimplementedPipelineServiceServer.CancelPipeline(ctx, req)
	}
	return f.cancel(req)
}

func (f *fakePipelines) TriggerPipeline(ctx context.Context, req *civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
	if f.trigger == nil {
		return f.UnimplementedPipelineServiceServer.TriggerPipeline(ctx, req)
	}
	return f.trigger(req)
}

func (f *fakePipelines) RetryJob(ctx context.Context, req *civ1.RetryJobRequest) (*civ1.RetryJobResponse, error) {
	if f.retry == nil {
		return f.UnimplementedPipelineServiceServer.RetryJob(ctx, req)
	}
	return f.retry(req)
}

func (f *fakePipelines) StreamJobLog(req *civ1.StreamJobLogRequest, s grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
	if f.log == nil {
		return f.UnimplementedPipelineServiceServer.StreamJobLog(req, s)
	}
	return f.log(req, s)
}

func (f *fakePipelines) ListArtifacts(ctx context.Context, req *civ1.ListArtifactsRequest) (*civ1.ListArtifactsResponse, error) {
	if f.artifacts == nil {
		return f.UnimplementedPipelineServiceServer.ListArtifacts(ctx, req)
	}
	return f.artifacts(req)
}

func (f *fakePipelines) DownloadArtifact(req *civ1.DownloadArtifactRequest, s grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
	if f.download == nil {
		return f.UnimplementedPipelineServiceServer.DownloadArtifact(req, s)
	}
	return f.download(req, s)
}

// --- builders ---

// testPipeline is a failed pipeline of repoID on main: build succeeded,
// test failed with exit code 2, deploy was skipped.
func testPipeline(repoID uuid.UUID, by string) *civ1.Pipeline {
	id := uuid.Must(uuid.NewV7()).String()
	job := func(name, stage string, st civ1.JobStatus) *civ1.Job {
		return &civ1.Job{
			Id: uuid.Must(uuid.NewV7()).String(), PipelineId: id, Name: name, Stage: stage, Status: st,
			Image: "golang:1.26", Attempt: 1, CreatedAt: timestamppb.New(testTime),
		}
	}
	build := job("build", "build", civ1.JobStatus_JOB_STATUS_SUCCESS)
	build.StartedAt, build.FinishedAt = timestamppb.New(testTime), timestamppb.New(testTime.Add(time.Minute))
	build.ExitCode, build.LogSize = proto.Int32(0), 1200
	test := job("test", "test", civ1.JobStatus_JOB_STATUS_FAILED)
	test.FailureReason, test.ExitCode = civ1.JobFailureReason_JOB_FAILURE_REASON_SCRIPT_FAILURE, proto.Int32(2)
	deploy := job("deploy", "deploy", civ1.JobStatus_JOB_STATUS_SKIPPED)
	return &civ1.Pipeline{
		Id: id, RepositoryId: repoID.String(), Ref: "refs/heads/main", CommitSha: sha1,
		Status: civ1.PipelineStatus_PIPELINE_STATUS_FAILED, Trigger: civ1.PipelineTrigger_PIPELINE_TRIGGER_PUSH,
		TriggeredById: by,
		Stages: []*civ1.Stage{
			{Name: "build", Jobs: []*civ1.Job{build}},
			{Name: "test", Jobs: []*civ1.Job{test}},
			{Name: "deploy", Jobs: []*civ1.Job{deploy}},
		},
		CreatedAt: timestamppb.New(testTime), StartedAt: timestamppb.New(testTime),
		FinishedAt: timestamppb.New(testTime.Add(2 * time.Minute)), UpdatedAt: timestamppb.New(testTime.Add(2 * time.Minute)),
	}
}

func firstJob(p *civ1.Pipeline, stage int) *civ1.Job { return p.GetStages()[stage].GetJobs()[0] }

// --- tests ---

func TestListPipelines(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, h.ada.ID.String())
	var got *civ1.ListPipelinesRequest
	h.ci.list = func(req *civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
		got = req
		return &civ1.ListPipelinesResponse{Pipelines: []*civ1.Pipeline{p}, NextPageToken: "next"}, nil
	}
	rec := h.get(repoPath("/pipelines?ref=refs/heads/main&page_size=10&page_token=tok"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got.GetRepositoryId() != h.repoID.String() || got.GetRef() != "refs/heads/main" || got.GetPageSize() != 10 || got.GetPageToken() != "tok" {
		t.Fatalf("request = %v", got)
	}
	body := decode(t, rec)
	if body["next_page_token"] != "next" {
		t.Fatalf("next_page_token = %v", body["next_page_token"])
	}
	pl := body["pipelines"].([]any)[0].(map[string]any)
	want := map[string]any{
		"id": p.GetId(), "ref": "refs/heads/main", "commit_sha": sha1, "status": "failed", "trigger": "push",
		"triggered_by":  map[string]any{"id": h.ada.ID.String(), "username": "ada"},
		"error_message": nil,
		"created_at":    "2026-11-12T16:40:00Z", "started_at": "2026-11-12T16:40:00Z",
		"finished_at": "2026-11-12T16:42:00Z", "updated_at": "2026-11-12T16:42:00Z",
	}
	for k, v := range want {
		if !jsonEqual(pl[k], v) {
			t.Errorf("%s = %v, want %v", k, pl[k], v)
		}
	}
	stages := pl["stages"].([]any)
	if len(stages) != 3 {
		t.Fatalf("stages = %v", stages)
	}
	test := stages[1].(map[string]any)["jobs"].([]any)[0].(map[string]any)
	wantJob := map[string]any{
		"id": firstJob(p, 1).GetId(), "pipeline_id": p.GetId(), "name": "test", "stage": "test", "status": "failed",
		"failure_reason": "script_failure", "exit_code": float64(2), "image": "golang:1.26", "log_size": float64(0),
		"attempt": float64(1), "retry_of_id": nil, "started_at": nil, "finished_at": nil,
	}
	for k, v := range wantJob {
		if !jsonEqual(test[k], v) {
			t.Errorf("job %s = %v, want %v", k, test[k], v)
		}
	}
	deploy := stages[2].(map[string]any)["jobs"].([]any)[0].(map[string]any)
	if deploy["status"] != "skipped" || deploy["failure_reason"] != nil || deploy["exit_code"] != nil {
		t.Errorf("skipped job = %v", deploy)
	}
}

func TestListPipelinesDefaultsAndLimits(t *testing.T) {
	h := newHarness(t)
	var got *civ1.ListPipelinesRequest
	h.ci.list = func(req *civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
		got = req
		return &civ1.ListPipelinesResponse{}, nil
	}
	rec := h.get(repoPath("/pipelines"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got.GetPageSize() != defaultPageSize || got.GetRef() != "" {
		t.Fatalf("request = %v", got)
	}
	if body := decode(t, rec); !jsonEqual(body["pipelines"], []any{}) || body["next_page_token"] != nil {
		t.Fatalf("empty page = %v", body)
	}

	wantError(t, h.get(repoPath("/pipelines?ref=main"), h.adaToken), http.StatusBadRequest,
		"ref must be a full ref name, such as refs/heads/main")
	wantStatus(t, h.get(repoPath("/pipelines?ref=refs/heads/"+strings.Repeat("a", maxRefLen)), h.adaToken), http.StatusBadRequest)
	wantStatus(t, h.get(repoPath("/pipelines?page_size=101"), h.adaToken), http.StatusBadRequest)

	h.ci.list = func(*civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
		return nil, status.Error(codes.InvalidArgument, "page_token was issued for another repository_id or ref")
	}
	wantError(t, h.get(repoPath("/pipelines?page_token=x"), h.adaToken), http.StatusBadRequest,
		"page_token was issued for another repository_id or ref")
}

// A deleted user, or one ci-svc does not know, shows as null; a fault in
// auth-svc is a 503.
func TestPipelineUsers(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, uuid.Must(uuid.NewV7()).String())
	h.ci.add(p)
	if by := decode(t, h.get(repoPath("/pipelines/"+p.GetId()), h.adaToken))["triggered_by"]; by != nil {
		t.Fatalf("unknown user = %v", by)
	}
	p.TriggeredById = ""
	if by := decode(t, h.get(repoPath("/pipelines/"+p.GetId()), h.adaToken))["triggered_by"]; by != nil {
		t.Fatalf("no user = %v", by)
	}
	p.TriggeredById = h.bob.ID.String()
	h.users.setFail(io.ErrUnexpectedEOF)
	rec := h.get(repoPath("/pipelines/"+p.GetId()), h.adaToken)
	h.users.setFail(nil)
	wantStatus(t, rec, http.StatusServiceUnavailable)
}

// ci-svc checks nothing, so a pipeline or job of another repository must
// look like one that does not exist.
func TestPipelinesOfAnotherRepository(t *testing.T) {
	h := newHarness(t)
	other := testPipeline(uuid.Must(uuid.NewV7()), "")
	h.ci.add(other)
	job := firstJob(other, 0).GetId()
	called := false
	h.ci.cancel = func(*civ1.CancelPipelineRequest) (*civ1.CancelPipelineResponse, error) {
		called = true
		return &civ1.CancelPipelineResponse{Pipeline: other}, nil
	}
	h.ci.log = func(*civ1.StreamJobLogRequest, grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
		called = true
		return nil
	}

	for _, tc := range []struct{ method, path, msg string }{
		{http.MethodGet, "/pipelines/" + other.GetId(), msgPipelineNotFound},
		{http.MethodPost, "/pipelines/" + other.GetId() + "/cancel", msgPipelineNotFound},
		{http.MethodPost, "/pipelines/" + other.GetId() + "/retry", msgPipelineNotFound},
		{http.MethodGet, "/jobs/" + job, msgJobNotFound},
		{http.MethodPost, "/jobs/" + job + "/retry", msgJobNotFound},
		{http.MethodGet, "/jobs/" + job + "/log", msgJobNotFound},
		{http.MethodGet, "/jobs/" + job + "/artifacts", msgJobNotFound},
		{http.MethodGet, "/jobs/" + job + "/artifacts/artifacts.tar.gz", msgJobNotFound},
		// Unknown and malformed IDs answer the same.
		{http.MethodGet, "/pipelines/" + uuid.Must(uuid.NewV7()).String(), msgPipelineNotFound},
		{http.MethodGet, "/pipelines/not-a-uuid", msgPipelineNotFound},
		{http.MethodGet, "/jobs/" + uuid.Must(uuid.NewV7()).String(), msgJobNotFound},
		{http.MethodGet, "/jobs/42/log", msgJobNotFound},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			wantError(t, h.do(tc.method, repoPath(tc.path), h.adaToken, ""), http.StatusNotFound, tc.msg)
		})
	}
	if called {
		t.Fatal("ci-svc was asked to act on another repository's pipeline")
	}
}

func TestPipelineLevels(t *testing.T) {
	h := newHarness(t, withRealAccess())
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	h.ci.cancel = func(*civ1.CancelPipelineRequest) (*civ1.CancelPipelineResponse, error) {
		return &civ1.CancelPipelineResponse{Pipeline: p}, nil
	}
	cancelPath := repoPath("/pipelines/" + p.GetId() + "/cancel")

	// No access: the repository does not exist for bob.
	wantError(t, h.get(repoPath("/pipelines/"+p.GetId()), h.bobToken), http.StatusNotFound, msgRepoNotFound)

	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelRead)
	wantStatus(t, h.get(repoPath("/pipelines/"+p.GetId()), h.bobToken), http.StatusOK)
	wantError(t, h.do(http.MethodPost, cancelPath, h.bobToken, ""), http.StatusForbidden, "write access to the repository is required")
	wantError(t, h.do(http.MethodPost, repoPath("/jobs/"+firstJob(p, 1).GetId()+"/retry"), h.bobToken, ""),
		http.StatusForbidden, "write access to the repository is required")

	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
	wantStatus(t, h.do(http.MethodPost, cancelPath, h.bobToken, ""), http.StatusOK)
}

func TestCIOff(t *testing.T) {
	h := newHarness(t, withoutCI())
	for _, path := range []string{"/pipelines", "/pipelines/" + uuid.Must(uuid.NewV7()).String(), "/jobs/x/log"} {
		wantError(t, h.get(repoPath(path), h.adaToken), http.StatusServiceUnavailable, msgCIOff)
	}
	// The repository check still comes first.
	wantError(t, h.get("/api/repos/ada/nope/pipelines", h.adaToken), http.StatusNotFound, msgRepoNotFound)
}

// A ci-svc fault is a 503, never a 401: clients drop their tokens on a 401.
func TestCIFaults(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.Unauthenticated, codes.PermissionDenied} {
		h.ci.err = status.Error(code, "secret detail")
		wantError(t, h.get(repoPath("/pipelines/"+p.GetId()), h.adaToken), http.StatusServiceUnavailable, "ci service unavailable")
		wantError(t, h.get(repoPath("/jobs/"+firstJob(p, 0).GetId()), h.adaToken), http.StatusServiceUnavailable, "ci service unavailable")
	}
	h.ci.err = status.Error(codes.Internal, "secret detail")
	wantError(t, h.get(repoPath("/pipelines/"+p.GetId()), h.adaToken), http.StatusInternalServerError, "internal error")
}

func TestCancelPipeline(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	var got *civ1.CancelPipelineRequest
	h.ci.cancel = func(req *civ1.CancelPipelineRequest) (*civ1.CancelPipelineResponse, error) {
		got = req
		c := proto.Clone(p).(*civ1.Pipeline)
		c.Status = civ1.PipelineStatus_PIPELINE_STATUS_CANCELED
		return &civ1.CancelPipelineResponse{Pipeline: c}, nil
	}
	rec := h.do(http.MethodPost, repoPath("/pipelines/"+p.GetId()+"/cancel"), h.adaToken, "")
	wantStatus(t, rec, http.StatusOK)
	if got.GetId() != p.GetId() {
		t.Fatalf("request = %v", got)
	}
	if st := decode(t, rec)["status"]; st != "canceled" {
		t.Fatalf("status = %v", st)
	}
}

func TestRetryPipeline(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	var got []*civ1.TriggerPipelineRequest
	created := true
	h.ci.trigger = func(req *civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
		got = append(got, req)
		n := testPipeline(h.repoID, req.GetTriggeredById())
		n.Trigger, n.Status, n.Stages = civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL, civ1.PipelineStatus_PIPELINE_STATUS_PENDING, nil
		return &civ1.TriggerPipelineResponse{Pipeline: n, Created: created}, nil
	}
	path := repoPath("/pipelines/" + p.GetId() + "/retry")

	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("Authorization", "Bearer "+h.adaToken)
	req.Header.Set("Idempotency-Key", "click-1")
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusCreated)
	r := got[0]
	if r.GetRepositoryId() != h.repoID.String() || r.GetRef() != "refs/heads/main" || r.GetCommitSha() != sha1 ||
		r.GetTrigger() != civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL || r.GetTriggeredById() != h.ada.ID.String() ||
		r.GetIdempotencyKey() != "dash-api:"+h.ada.ID.String()+":click-1" {
		t.Fatalf("request = %v", r)
	}
	body := decode(t, rec)
	if body["trigger"] != "manual" || body["status"] != "pending" || !jsonEqual(body["stages"], []any{}) {
		t.Fatalf("pipeline = %v", body)
	}

	// The same click again: the pipeline it made, 200.
	created = false
	rec = httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusOK)

	// Without the header each request gets its own key.
	wantStatus(t, h.do(http.MethodPost, path, h.adaToken, ""), http.StatusOK)
	wantStatus(t, h.do(http.MethodPost, path, h.adaToken, ""), http.StatusOK)
	if got[2].GetIdempotencyKey() == got[3].GetIdempotencyKey() {
		t.Fatal("two requests without Idempotency-Key share a key")
	}

	req.Header.Set("Idempotency-Key", "has space")
	rec = httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusBadRequest)

	h.ci.trigger = func(*civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
		return nil, status.Error(codes.AlreadyExists, "idempotency_key was used before")
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, ""), http.StatusConflict, "Idempotency-Key was used for another request")
	h.ci.trigger = func(*civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
		return nil, status.Error(codes.NotFound, "the commit has no .git2-ci.yml")
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, ""), http.StatusConflict, "the commit has no .git2-ci.yml")
}

func TestRunPipeline(t *testing.T) {
	h := newHarness(t)
	var listed *gitv1.ListCommitsRequest
	h.commits.listCommits = func(req *gitv1.ListCommitsRequest) (*gitv1.ListCommitsResponse, error) {
		listed = req
		if req.GetRef() == "refs/heads/gone" {
			return nil, status.Error(codes.NotFound, "ref not found")
		}
		return &gitv1.ListCommitsResponse{Commits: []*gitv1.Commit{commit(sha2, "Add invoices")}}, nil
	}
	var got *civ1.TriggerPipelineRequest
	h.ci.trigger = func(req *civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
		got = req
		n := testPipeline(h.repoID, req.GetTriggeredById())
		n.Trigger, n.Status, n.Stages, n.CommitSha = civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL, civ1.PipelineStatus_PIPELINE_STATUS_PENDING, nil, req.GetCommitSha()
		return &civ1.TriggerPipelineResponse{Pipeline: n, Created: true}, nil
	}
	path := repoPath("/pipelines")

	rec := h.do(http.MethodPost, path, h.adaToken, `{"ref":"refs/heads/main"}`)
	wantStatus(t, rec, http.StatusCreated)
	if listed.GetRef() != "refs/heads/main" || listed.GetPageSize() != 1 || listed.GetRepositoryId() != h.repoID.String() {
		t.Fatalf("ListCommits got %v", listed)
	}
	if got.GetRef() != "refs/heads/main" || got.GetCommitSha() != sha2 || got.GetTrigger() != civ1.PipelineTrigger_PIPELINE_TRIGGER_MANUAL ||
		got.GetTriggeredById() != h.ada.ID.String() || !strings.HasPrefix(got.GetIdempotencyKey(), "dash-api:"+h.ada.ID.String()+":") {
		t.Fatalf("TriggerPipeline got %v", got)
	}
	if body := decode(t, rec); body["commit_sha"] != sha2 || body["trigger"] != "manual" {
		t.Fatalf("pipeline = %v", body)
	}

	for _, tc := range []struct{ body, msg string }{
		{`{"ref":"main"}`, msgFullRef},
		{`{}`, msgFullRef},
		{`{"ref":"refs/heads/main","sha":"x"}`, "invalid request body"},
		{`{"ref":"refs/heads/gone"}`, "ref does not exist"},
	} {
		wantError(t, h.do(http.MethodPost, path, h.adaToken, tc.body), http.StatusBadRequest, tc.msg)
	}

	// An empty branch, a commit without .git2-ci.yml, git-svc down.
	h.commits.listCommits = func(*gitv1.ListCommitsRequest) (*gitv1.ListCommitsResponse, error) {
		return &gitv1.ListCommitsResponse{}, nil
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, `{"ref":"refs/heads/main"}`), http.StatusBadRequest, "ref does not exist")
	h.commits.listCommits = func(*gitv1.ListCommitsRequest) (*gitv1.ListCommitsResponse, error) {
		return &gitv1.ListCommitsResponse{Commits: []*gitv1.Commit{commit(sha2, "x")}}, nil
	}
	h.ci.trigger = func(*civ1.TriggerPipelineRequest) (*civ1.TriggerPipelineResponse, error) {
		return nil, status.Error(codes.NotFound, "no .git2-ci.yml")
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, `{"ref":"refs/tags/v1.0.0"}`), http.StatusConflict, "the commit has no .git2-ci.yml")
	h.commits.listCommits = func(*gitv1.ListCommitsRequest) (*gitv1.ListCommitsResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, `{"ref":"refs/heads/main"}`), http.StatusServiceUnavailable, "git service unavailable")
}

func TestRunPipelineNeedsWrite(t *testing.T) {
	h := newHarness(t, withRealAccess())
	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelRead)
	wantError(t, h.do(http.MethodPost, repoPath("/pipelines"), h.bobToken, `{"ref":"refs/heads/main"}`),
		http.StatusForbidden, "write access to the repository is required")
}

func TestGetAndRetryJob(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	test := firstJob(p, 1)

	rec := h.get(repoPath("/jobs/"+test.GetId()), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	body := decode(t, rec)
	if body["name"] != "test" || body["failure_reason"] != "script_failure" {
		t.Fatalf("job = %v", body)
	}
	wantPipeline := map[string]any{"id": p.GetId(), "ref": "refs/heads/main", "commit_sha": sha1, "status": "failed"}
	if !jsonEqual(body["pipeline"], wantPipeline) {
		t.Fatalf("pipeline = %v", body["pipeline"])
	}

	var got *civ1.RetryJobRequest
	h.ci.retry = func(req *civ1.RetryJobRequest) (*civ1.RetryJobResponse, error) {
		got = req
		n := proto.Clone(test).(*civ1.Job)
		n.Id, n.Attempt, n.RetryOfId, n.Status = uuid.Must(uuid.NewV7()).String(), 2, test.GetId(), civ1.JobStatus_JOB_STATUS_PENDING
		n.FailureReason, n.ExitCode = 0, nil
		rp := proto.Clone(p).(*civ1.Pipeline)
		rp.Status = civ1.PipelineStatus_PIPELINE_STATUS_PENDING
		return &civ1.RetryJobResponse{Job: n, Pipeline: rp, Created: true}, nil
	}
	rec = h.do(http.MethodPost, repoPath("/jobs/"+test.GetId()+"/retry"), h.adaToken, "")
	wantStatus(t, rec, http.StatusCreated)
	if got.GetJobId() != test.GetId() || got.GetTriggeredById() != h.ada.ID.String() ||
		!strings.HasPrefix(got.GetIdempotencyKey(), "dash-api:"+h.ada.ID.String()+":") {
		t.Fatalf("request = %v", got)
	}
	body = decode(t, rec)
	if body["attempt"] != float64(2) || body["retry_of_id"] != test.GetId() || body["failure_reason"] != nil ||
		body["pipeline"].(map[string]any)["status"] != "pending" {
		t.Fatalf("new attempt = %v", body)
	}

	h.ci.retry = func(*civ1.RetryJobRequest) (*civ1.RetryJobResponse, error) {
		return nil, status.Error(codes.FailedPrecondition, "the pipeline has not finished")
	}
	wantError(t, h.do(http.MethodPost, repoPath("/jobs/"+test.GetId()+"/retry"), h.adaToken, ""),
		http.StatusConflict, "the pipeline has not finished")
}

// --- job log ---

type sseEvent struct {
	event, id, data string
}

func readEvents(t *testing.T, body io.Reader) []sseEvent {
	t.Helper()
	var out []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur != (sseEvent{}) {
				out = append(out, cur)
			}
			cur = sseEvent{}
		case strings.HasPrefix(line, "event: "):
			cur.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "id: "):
			cur.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		default:
			t.Fatalf("unexpected line %q", line)
		}
	}
	return out
}

func logChunks(chunks ...*civ1.StreamJobLogResponse) func(*civ1.StreamJobLogRequest, grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
	return func(_ *civ1.StreamJobLogRequest, s grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
		for _, c := range chunks {
			if err := s.Send(c); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestStreamJobLog(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	job := firstJob(p, 0)
	var got *civ1.StreamJobLogRequest
	// "é" is split across two pieces, as ci-svc may send it.
	send := logChunks(
		&civ1.StreamJobLogResponse{Offset: 5, Data: []byte("\x1b[32mok\x1b[0m \xc3")},
		&civ1.StreamJobLogResponse{Offset: 18, Data: []byte("\xa9\n")},
	)
	h.ci.log = func(req *civ1.StreamJobLogRequest, s grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
		got = req
		return send(req, s)
	}
	rec := h.get(repoPath("/jobs/"+job.GetId()+"/log?offset=5"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got.GetJobId() != job.GetId() || got.GetOffset() != 5 || !got.GetFollow() {
		t.Fatalf("request = %v", got)
	}
	for k, v := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-store", "X-Accel-Buffering": "no"} {
		if g := rec.Header().Get(k); g != v {
			t.Errorf("%s = %q, want %q", k, g, v)
		}
	}
	events := readEvents(t, rec.Body)
	if len(events) != 3 || events[0].event != "log" || events[0].id != "18" || events[1].id != "20" ||
		events[2] != (sseEvent{"end", "20", "{}"}) {
		t.Fatalf("events = %v", events)
	}
	var log []byte
	for _, e := range events[:2] {
		b, err := base64.StdEncoding.DecodeString(e.data)
		if err != nil {
			t.Fatal(err)
		}
		log = append(log, b...)
	}
	if string(log) != "\x1b[32mok\x1b[0m é\n" {
		t.Fatalf("log = %q", log)
	}
}

// Bytes before the offset the client asked for are dropped; a gap ends the
// window with an error event that resumes from the last byte sent.
func TestStreamJobLogOverlapAndGap(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	path := repoPath("/jobs/" + firstJob(p, 0).GetId() + "/log?offset=4")

	h.ci.log = logChunks(
		&civ1.StreamJobLogResponse{Offset: 0, Data: []byte("abc")},    // all before 4
		&civ1.StreamJobLogResponse{Offset: 2, Data: []byte("cdefgh")}, // "gh" is new
		&civ1.StreamJobLogResponse{Offset: 10, Data: []byte("XY")},    // 8 and 9 missing
	)
	events := readEvents(t, h.get(path, h.adaToken).Body)
	if len(events) != 2 || events[0].id != "8" || events[1].event != "error" || events[1].id != "8" {
		t.Fatalf("events = %v", events)
	}
	if b, _ := base64.StdEncoding.DecodeString(events[0].data); string(b) != "efgh" {
		t.Fatalf("data = %q", b)
	}
}

func TestStreamJobLogErrors(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	path := repoPath("/jobs/" + firstJob(p, 0).GetId() + "/log")

	for _, q := range []string{"?offset=-1", "?offset=x"} {
		wantError(t, h.get(path+q, h.adaToken), http.StatusBadRequest, "offset must be a byte offset, 0 or more")
	}

	h.ci.log = func(_ *civ1.StreamJobLogRequest, s grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
		_ = s.Send(&civ1.StreamJobLogResponse{Offset: 0, Data: []byte("abc")})
		return status.Error(codes.Unavailable, "database down")
	}
	events := readEvents(t, h.get(path, h.adaToken).Body)
	if len(events) != 2 || events[1] != (sseEvent{"error", "3", `{"error":"ci service unavailable"}`}) {
		t.Fatalf("events = %v", events)
	}
}

// A job that prints nothing for a whole window gets "more", sent before
// the request's own deadline, so the client asks again from the same
// offset.
func TestStreamJobLogWindow(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	h.ci.log = func(_ *civ1.StreamJobLogRequest, s grpc.ServerStreamingServer[civ1.StreamJobLogResponse]) error {
		if err := s.Send(&civ1.StreamJobLogResponse{Offset: 7, Data: []byte("x")}); err != nil {
			return err
		}
		<-s.Context().Done()
		return s.Context().Err()
	}
	// The router's Timeout would give 30 s; this request has logMargin
	// plus 300 ms, so the window is 300 ms.
	ctx, cancel := context.WithTimeout(context.Background(), logMargin+300*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, repoPath("/jobs/"+firstJob(p, 0).GetId()+"/log?offset=7"), nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+h.adaToken)
	rec := httptest.NewRecorder()
	start := time.Now()
	h.router.ServeHTTP(rec, req)
	if d := time.Since(start); d > logMargin {
		t.Fatalf("the window took %v", d)
	}
	events := readEvents(t, rec.Body)
	if len(events) != 2 || events[0].id != "8" || events[1] != (sseEvent{"more", "8", "{}"}) {
		t.Fatalf("events = %v", events)
	}
}

// --- artifacts ---

func artifactList(jobID string, size int64) func(*civ1.ListArtifactsRequest) (*civ1.ListArtifactsResponse, error) {
	return func(req *civ1.ListArtifactsRequest) (*civ1.ListArtifactsResponse, error) {
		if req.GetJobId() != jobID {
			return &civ1.ListArtifactsResponse{}, nil
		}
		return &civ1.ListArtifactsResponse{Artifacts: []*civ1.Artifact{{
			JobId: jobID, Name: "artifacts.tar.gz", SizeBytes: size, Sha256: "ab12",
			CreatedAt: timestamppb.New(testTime), ExpiresAt: timestamppb.New(testTime.Add(30 * 24 * time.Hour)),
		}}}, nil
	}
}

func artifactBytes(data []byte) func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
	return func(_ *civ1.DownloadArtifactRequest, s grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		for len(data) > 0 {
			n := min(len(data), 64<<10)
			if err := s.Send(&civ1.DownloadArtifactResponse{Data: data[:n]}); err != nil {
				return err
			}
			data = data[n:]
		}
		return nil
	}
}

func TestArtifacts(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	job := firstJob(p, 0).GetId()
	data := bytes.Repeat([]byte("tarball!"), 20000) // several pieces
	h.ci.artifacts = artifactList(job, int64(len(data)))
	var got *civ1.DownloadArtifactRequest
	send := artifactBytes(data)
	h.ci.download = func(req *civ1.DownloadArtifactRequest, s grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		got = req
		return send(req, s)
	}

	rec := h.get(repoPath("/jobs/"+job+"/artifacts"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	want := []any{map[string]any{
		"name": "artifacts.tar.gz", "size": float64(len(data)), "sha256": "ab12",
		"created_at": "2026-11-12T16:40:00Z", "expires_at": "2026-12-12T16:40:00Z",
	}}
	if a := decode(t, rec)["artifacts"]; !jsonEqual(a, want) {
		t.Fatalf("artifacts = %v", a)
	}

	rec = h.get(repoPath("/jobs/"+job+"/artifacts/artifacts.tar.gz"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got.GetJobId() != job || got.GetName() != "artifacts.tar.gz" {
		t.Fatalf("request = %v", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("body has %d bytes, want %d", rec.Body.Len(), len(data))
	}
	for k, v := range map[string]string{
		"Content-Type":            "application/octet-stream",
		"Content-Disposition":     "attachment; filename=artifacts.tar.gz",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private",
		"Content-Length":          "160000",
	} {
		if g := rec.Header().Get(k); g != v {
			t.Errorf("%s = %q, want %q", k, g, v)
		}
	}

	wantError(t, h.get(repoPath("/jobs/"+job+"/artifacts/other.zip"), h.adaToken), http.StatusNotFound, msgArtifactNotFound)
	// A job without artifacts lists none.
	if a := decode(t, h.get(repoPath("/jobs/"+firstJob(p, 1).GetId()+"/artifacts"), h.adaToken))["artifacts"]; !jsonEqual(a, []any{}) {
		t.Fatalf("artifacts = %v", a)
	}
}

func TestArtifactLimitsAndErrors(t *testing.T) {
	h := newHarness(t)
	p := testPipeline(h.repoID, "")
	h.ci.add(p)
	job := firstJob(p, 0).GetId()
	path := repoPath("/jobs/" + job + "/artifacts/artifacts.tar.gz")
	called := false
	h.ci.download = func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		called = true
		return nil
	}

	h.ci.artifacts = artifactList(job, maxArtifactBytes+1)
	wantError(t, h.get(path, h.adaToken), http.StatusRequestEntityTooLarge, "artifact is larger than 10 MiB, more than Dash can download")
	if called {
		t.Fatal("an artifact over the limit was downloaded")
	}

	h.ci.artifacts = artifactList(job, 10)
	h.ci.download = func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		return status.Error(codes.NotFound, "artifact expired")
	}
	wantError(t, h.get(path, h.adaToken), http.StatusNotFound, msgArtifactNotFound)
	h.ci.download = func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		return status.Error(codes.FailedPrecondition, "no bucket")
	}
	wantError(t, h.get(path, h.adaToken), http.StatusServiceUnavailable, "artifact storage is not configured")
	h.ci.download = func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
		return status.Error(codes.Unavailable, "bucket down")
	}
	wantError(t, h.get(path, h.adaToken), http.StatusServiceUnavailable, "ci service unavailable")

	// An empty artifact is an empty download.
	h.ci.artifacts = artifactList(job, 0)
	h.ci.download = artifactBytes(nil)
	rec := h.get(path, h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "0" {
		t.Fatalf("empty artifact: %d bytes, Content-Length %q", rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
}

// A stream that does not match the listed size cuts the response.
func TestArtifactAbortsMidStream(t *testing.T) {
	cases := map[string]func(*civ1.DownloadArtifactRequest, grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error{
		"stream error": func(_ *civ1.DownloadArtifactRequest, s grpc.ServerStreamingServer[civ1.DownloadArtifactResponse]) error {
			_ = s.Send(&civ1.DownloadArtifactResponse{Data: make([]byte, 100)})
			return status.Error(codes.Unavailable, "bucket read failed")
		},
		"short stream": artifactBytes(make([]byte, 100)),
		"long stream":  artifactBytes(make([]byte, 2000)),
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			p := testPipeline(h.repoID, "")
			h.ci.add(p)
			job := firstJob(p, 0).GetId()
			h.ci.artifacts = artifactList(job, 1000)
			h.ci.download = fn
			srv := httptest.NewServer(h.router)
			t.Cleanup(srv.Close)
			req, _ := http.NewRequest(http.MethodGet, srv.URL+repoPath("/jobs/"+job+"/artifacts/artifacts.tar.gz"), nil)
			req.Header.Set("Authorization", "Bearer "+h.adaToken)
			resp, err := srv.Client().Do(req)
			if err != nil {
				return // cut before the headers arrived: also an error for the client
			}
			defer resp.Body.Close()
			if _, err := io.ReadAll(resp.Body); err == nil {
				t.Fatalf("read the body without an error, status %d", resp.StatusCode)
			}
		})
	}
}
