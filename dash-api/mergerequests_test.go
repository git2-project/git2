package dashapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// --- git-svc DiffService and OperationService fakes, over bufconn ---

type fakeDiffs struct {
	gitv1.UnimplementedDiffServiceServer
	mu      sync.Mutex
	compare func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error)
	calls   []*gitv1.CompareRefsRequest
}

func (f *fakeDiffs) CompareRefs(ctx context.Context, req *gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	fn := f.compare
	f.mu.Unlock()
	if fn == nil {
		return f.UnimplementedDiffServiceServer.CompareRefs(ctx, req)
	}
	return fn(req)
}

// last is the newest CompareRefs request; nil when there was none.
func (f *fakeDiffs) last() *gitv1.CompareRefsRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return nil
	}
	return f.calls[len(f.calls)-1]
}

type fakeOps struct {
	gitv1.UnimplementedOperationServiceServer
	mu     sync.Mutex
	check  func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error)
	merge  func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error)
	checks int
	merges []*gitv1.MergeBranchesRequest
}

func (f *fakeOps) CheckMerge(ctx context.Context, req *gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
	f.mu.Lock()
	f.checks++
	fn := f.check
	f.mu.Unlock()
	if fn == nil {
		return f.UnimplementedOperationServiceServer.CheckMerge(ctx, req)
	}
	return fn(req)
}

func (f *fakeOps) MergeBranches(ctx context.Context, req *gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) {
	f.mu.Lock()
	f.merges = append(f.merges, req)
	fn := f.merge
	f.mu.Unlock()
	if fn == nil {
		return f.UnimplementedOperationServiceServer.MergeBranches(ctx, req)
	}
	return fn(req)
}

func (f *fakeOps) mergeCalls() []*gitv1.MergeBranchesRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.merges)
}

func (f *fakeOps) checkCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks
}

// --- in-memory MRStore ---

// memMRStore is an in-memory MRStore with the semantics of PostgresStore;
// store_integration_test.go checks the real one against the same rules. It
// does not write repository rows: the harness's access rules do not need
// them.
type memMRStore struct {
	mu        sync.Mutex
	seq       map[uuid.UUID]int
	mrs       []MergeRequest
	approvals map[uuid.UUID][]Approval
	// fail, when set, is returned by every call; failFinish only by
	// FinishMerge.
	fail, failFinish error
}

func newMemMRStore() *memMRStore {
	return &memMRStore{seq: map[uuid.UUID]int{}, approvals: map[uuid.UUID][]Approval{}}
}

func (s *memMRStore) indexLocked(id uuid.UUID) int {
	return slices.IndexFunc(s.mrs, func(m MergeRequest) bool { return m.ID == id })
}

// openPairLocked reports whether another open merge request has mr's
// branches.
func (s *memMRStore) openPairLocked(mr MergeRequest) bool {
	return slices.ContainsFunc(s.mrs, func(o MergeRequest) bool {
		return o.ID != mr.ID && o.RepoID == mr.RepoID && o.State == mrOpen &&
			o.SourceBranch == mr.SourceBranch && o.TargetBranch == mr.TargetBranch
	})
}

func (s *memMRStore) CreateMergeRequest(_ context.Context, row RepoRow, mr MergeRequest) (MergeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return MergeRequest{}, s.fail
	}
	mr.RepoID, mr.State = row.ID, mrOpen
	if s.openPairLocked(mr) {
		return MergeRequest{}, ErrMergeRequestExists
	}
	s.seq[row.ID]++
	now := time.Now().UTC()
	mr.Number, mr.CreatedAt, mr.UpdatedAt = s.seq[row.ID], now, now
	s.mrs = append(s.mrs, mr)
	return mr, nil
}

func (s *memMRStore) GetMergeRequest(_ context.Context, repoID uuid.UUID, number int) (MergeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return MergeRequest{}, s.fail
	}
	for _, m := range s.mrs {
		if m.RepoID == repoID && m.Number == number {
			return m, nil
		}
	}
	return MergeRequest{}, ErrMergeRequestNotFound
}

func (s *memMRStore) ListMergeRequests(_ context.Context, repoID uuid.UUID, state string, before, limit int) ([]MergeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	var out []MergeRequest
	for _, m := range s.mrs {
		if m.RepoID == repoID && (state == "" || m.State == state) && (before == 0 || m.Number < before) {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b MergeRequest) int { return b.Number - a.Number })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// update changes the merge request id with fn and returns it.
func (s *memMRStore) update(id uuid.UUID, fn func(*MergeRequest) error) (MergeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return MergeRequest{}, s.fail
	}
	i := s.indexLocked(id)
	if i < 0 {
		return MergeRequest{}, ErrMergeRequestNotFound
	}
	next := s.mrs[i]
	if err := fn(&next); err != nil {
		return MergeRequest{}, err
	}
	s.mrs[i] = next
	return next, nil
}

func (s *memMRStore) EditMergeRequest(_ context.Context, id uuid.UUID, title, description *string) (MergeRequest, error) {
	return s.update(id, func(m *MergeRequest) error {
		if title != nil {
			m.Title = *title
		}
		if description != nil {
			m.Description = *description
		}
		m.UpdatedAt = time.Now().UTC()
		return nil
	})
}

func (s *memMRStore) SetMergeRequestState(_ context.Context, id uuid.UUID, from, to string, by uuid.UUID) (MergeRequest, error) {
	mr, err := s.update(id, func(m *MergeRequest) error {
		if m.State != from {
			return ErrMergeRequestState
		}
		next := *m
		next.State = to
		if to == mrOpen && s.openPairLocked(next) {
			return ErrMergeRequestExists
		}
		*m = next
		m.ClosedBy, m.ClosedAt = uuid.Nil, nil
		if to == mrClosed {
			now := time.Now().UTC()
			m.ClosedBy, m.ClosedAt = by, &now
		}
		m.UpdatedAt = time.Now().UTC()
		return nil
	})
	if errors.Is(err, ErrMergeRequestNotFound) {
		return MergeRequest{}, ErrMergeRequestState
	}
	return mr, err
}

func (s *memMRStore) StartMerge(_ context.Context, id uuid.UUID, sha string, by uuid.UUID, strategy, diffBase string) error {
	_, err := s.update(id, func(m *MergeRequest) error {
		if m.State != mrOpen {
			return ErrMergeRequestState
		}
		m.MergingSHA, m.MergingBy, m.MergingStrategy, m.DiffBaseSHA = sha, by, strategy, diffBase
		return nil
	})
	if errors.Is(err, ErrMergeRequestNotFound) {
		return ErrMergeRequestState
	}
	return err
}

func (s *memMRStore) FinishMerge(_ context.Context, id uuid.UUID, res MergeResult) (MergeRequest, error) {
	s.mu.Lock()
	failFinish := s.failFinish
	s.mu.Unlock()
	if failFinish != nil {
		return MergeRequest{}, failFinish
	}
	return s.update(id, func(m *MergeRequest) error {
		if m.State != mrOpen {
			return nil
		}
		now := time.Now().UTC()
		m.State, m.MergeStrategy, m.MergedBy, m.MergedAt = mrMerged, res.Strategy, res.By, &now
		if res.DiffBaseSHA != "" {
			m.DiffBaseSHA = res.DiffBaseSHA
		}
		m.SourceSHA, m.MergeCommitSHA = res.SourceSHA, res.MergeCommitSHA
		m.MergingSHA, m.MergingBy, m.MergingStrategy = "", uuid.Nil, ""
		m.UpdatedAt = now
		return nil
	})
}

func (s *memMRStore) ClearMerge(_ context.Context, id uuid.UUID) error {
	_, err := s.update(id, func(m *MergeRequest) error {
		m.MergingSHA, m.MergingBy, m.MergingStrategy = "", uuid.Nil, ""
		return nil
	})
	return err
}

func (s *memMRStore) ListApprovals(_ context.Context, mrID uuid.UUID) ([]Approval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	return slices.Clone(s.approvals[mrID]), nil
}

func (s *memMRStore) Approve(_ context.Context, mrID, userID uuid.UUID, sha string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	list := slices.DeleteFunc(s.approvals[mrID], func(a Approval) bool { return a.UserID == userID })
	s.approvals[mrID] = append(list, Approval{UserID: userID, SHA: sha, CreatedAt: time.Now().UTC()})
	return nil
}

func (s *memMRStore) Unapprove(_ context.Context, mrID, userID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.approvals[mrID] = slices.DeleteFunc(s.approvals[mrID], func(a Approval) bool { return a.UserID == userID })
	return nil
}

func (s *memMRStore) setFail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = err
}

// mr returns merge request number of the harness repository.
func (h *harness) mr(number int) MergeRequest {
	h.t.Helper()
	mr, err := h.mrs.GetMergeRequest(context.Background(), h.repoID, number)
	if err != nil {
		h.t.Fatal(err)
	}
	return mr
}

// --- helpers ---

const (
	baseSHA      = "1111111111111111111111111111111111111111"
	mergeSHA     = "2222222222222222222222222222222222222222"
	msgWriteNeed = "write access to the repository is required"
)

// seedMR stores an open merge request of feature into main by author.
func (h *harness) seedMR(author uuid.UUID, source, target string) MergeRequest {
	h.t.Helper()
	mr, err := h.mrs.CreateMergeRequest(context.Background(),
		RepoRow{ID: h.repoID, OwnerID: h.ada.ID, LowerName: "billing-service"},
		MergeRequest{
			ID: uuid.Must(uuid.NewV7()), Title: "Add invoices", Description: "Invoices as PDF.",
			AuthorID: author, SourceBranch: source, TargetBranch: target,
		})
	if err != nil {
		h.t.Fatal(err)
	}
	return mr
}

// checkAnswers makes CheckMerge answer st, with the source at sha1 and the
// target at sha2.
func (h *harness) checkAnswers(st gitv1.MergeStatus, canFF bool) {
	h.ops.mu.Lock()
	defer h.ops.mu.Unlock()
	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return &gitv1.CheckMergeResponse{
			SourceSha: sha1, TargetSha: sha2, MergeBaseSha: baseSHA, Status: st, CanFastForward: canFF,
		}, nil
	}
}

// mergeRefusal is git-svc's FAILED_PRECONDITION with a MergeError.
func mergeRefusal(t *testing.T, reason gitv1.MergeErrorReason) error {
	t.Helper()
	st, err := status.New(codes.FailedPrecondition, "merge refused").WithDetails(&gitv1.MergeError{Reason: reason})
	if err != nil {
		t.Fatal(err)
	}
	return st.Err()
}

func comparison() *gitv1.CompareRefsResponse {
	return &gitv1.CompareRefsResponse{
		BaseSha: sha2, HeadSha: sha1, MergeBaseSha: baseSHA, AheadBy: 1, BehindBy: 2,
		Commits: []*gitv1.Commit{commit(sha1, "Add invoices")},
		Stats:   &gitv1.DiffStats{Additions: 10, Deletions: 2, FilesChanged: 1},
		Files: []*gitv1.FileDiff{{
			Status: gitv1.FileStatus_FILE_STATUS_MODIFIED, OldPath: "invoice.go", NewPath: "invoice.go",
			Additions: 10, Deletions: 2,
		}},
	}
}

func decodeInto[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func wantRefusal(t *testing.T, rec *httptest.ResponseRecorder, reason string) {
	t.Helper()
	wantStatus(t, rec, http.StatusConflict)
	if got := decode(t, rec)["reason"]; got != reason {
		t.Fatalf("reason = %v, want %s (body %s)", got, reason, rec.Body.String())
	}
}

func mrPath(n string, rest string) string { return repoPath("/merge-requests/" + n + rest) }

// --- compare ---

func TestCompare(t *testing.T) {
	h := newHarness(t)
	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return comparison(), nil }

	wantError(t, h.get(repoPath("/compare?base=main"), h.adaToken), http.StatusBadRequest, "base and head are required")
	wantError(t, h.get(repoPath("/compare?head=x&base="+strings.Repeat("a", maxRefLen+1)), h.adaToken),
		http.StatusBadRequest, "base must be at most 255 bytes")

	rec := h.get(repoPath("/compare?base=main&head=feature"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	got := decodeInto[comparisonJSON](t, rec)
	if got.AheadBy != 1 || got.BehindBy != 2 || got.MergeBaseSHA != baseSHA || len(got.Commits) != 1 ||
		got.Commits[0].SHA != sha1 || len(got.Files) != 1 || got.Stats.Additions != 10 {
		t.Fatalf("comparison = %+v", got)
	}
	if req := h.diffs.last(); req.GetBase() != "main" || req.GetHead() != "feature" || req.GetRepositoryId() != h.repoID.String() {
		t.Fatalf("CompareRefs got %v", req)
	}

	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) {
		return nil, status.Error(codes.NotFound, "ref not found: nope")
	}
	wantError(t, h.get(repoPath("/compare?base=main&head=nope"), h.adaToken), http.StatusNotFound, "ref not found: nope")
}

// --- create and list ---

func TestCreateMergeRequest(t *testing.T) {
	h := newHarness(t)
	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return comparison(), nil }
	path := repoPath("/merge-requests")

	for _, tc := range []struct{ body, msg string }{
		{`{"title":"x","source_branch":"a","target_branch":"b","draft":true}`, "invalid request body"},
		{`{"title":"  ","source_branch":"a","target_branch":"b"}`, "title must be 1 to 255 characters"},
		{`{"title":"` + strings.Repeat("é", 256) + `","source_branch":"a","target_branch":"b"}`, "title must be 1 to 255 characters"},
		{`{"title":"x","source_branch":"a"}`, "source_branch and target_branch are required"},
		{`{"title":"x","source_branch":"refs/heads/a","target_branch":"b"}`, "source_branch and target_branch must be branch names"},
		{`{"title":"x","source_branch":"a","target_branch":"a"}`, "source_branch and target_branch must differ"},
	} {
		wantError(t, h.do(http.MethodPost, path, h.adaToken, tc.body), http.StatusBadRequest, tc.msg)
	}
	if h.diffs.last() != nil {
		t.Fatal("git-svc was asked about an invalid merge request")
	}

	body := `{"title":"  Add invoices ","description":"Invoices as PDF.","source_branch":"feature","target_branch":"main"}`
	rec := h.do(http.MethodPost, path, h.adaToken, body)
	wantStatus(t, rec, http.StatusCreated)
	got := decodeInto[mergeRequestJSON](t, rec)
	if got.Number != 1 || got.Title != "Add invoices" || got.State != mrOpen || got.Author == nil ||
		got.Author.Username != "ada" || got.SourceBranch != "feature" || got.TargetBranch != "main" ||
		got.MergedAt != nil || got.MergeStrategy != nil {
		t.Fatalf("created %+v", got)
	}
	if req := h.diffs.last(); req.GetBase() != "refs/heads/main" || req.GetHead() != "refs/heads/feature" {
		t.Fatalf("CompareRefs got %v", req)
	}

	// One open merge request per pair of branches; another pair is fine.
	wantError(t, h.do(http.MethodPost, path, h.adaToken, body), http.StatusConflict, "an open merge request for these branches exists")
	rec = h.do(http.MethodPost, path, h.adaToken, `{"title":"Fix","source_branch":"fix","target_branch":"main"}`)
	wantStatus(t, rec, http.StatusCreated)
	if n := decodeInto[mergeRequestJSON](t, rec).Number; n != 2 {
		t.Fatalf("second number = %d, want 2", n)
	}

	other := `{"title":"x","source_branch":"x","target_branch":"main"}`
	for _, tc := range []struct {
		err  error
		resp *gitv1.CompareRefsResponse
		code int
		msg  string
	}{
		{status.Error(codes.NotFound, "ref not found"), nil, http.StatusBadRequest, "source_branch or target_branch does not exist"},
		{status.Error(codes.InvalidArgument, "bad ref"), nil, http.StatusBadRequest, "source_branch or target_branch does not exist"},
		{status.Error(codes.FailedPrecondition, "no merge base"), nil, http.StatusConflict, "the branches have no common history"},
		{nil, &gitv1.CompareRefsResponse{AheadBy: 0, BehindBy: 3}, http.StatusConflict, "the source branch has no commits that the target branch lacks"},
		{status.Error(codes.Unavailable, "down"), nil, http.StatusServiceUnavailable, "git service unavailable"},
	} {
		h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return tc.resp, tc.err }
		wantError(t, h.do(http.MethodPost, path, h.adaToken, other), tc.code, tc.msg)
	}

	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return comparison(), nil }
	h.mrs.setFail(errors.New("database down"))
	wantError(t, h.do(http.MethodPost, path, h.adaToken, other), http.StatusServiceUnavailable, "service unavailable, try again")
}

func TestListMergeRequests(t *testing.T) {
	h := newHarness(t)
	h.seedMR(h.ada.ID, "a", "main")
	second := h.seedMR(h.bob.ID, "b", "main")
	h.seedMR(h.ada.ID, "c", "main")
	if _, err := h.mrs.SetMergeRequestState(context.Background(), second.ID, mrOpen, mrClosed, h.ada.ID); err != nil {
		t.Fatal(err)
	}

	numbers := func(query string) ([]int, string) {
		t.Helper()
		rec := h.get(repoPath("/merge-requests"+query), h.adaToken)
		wantStatus(t, rec, http.StatusOK)
		page := decodeInto[mergeRequestPage](t, rec)
		var out []int
		for _, mr := range page.MergeRequests {
			out = append(out, mr.Number)
		}
		return out, page.NextPageToken
	}
	for query, want := range map[string][]int{
		"":              {3, 1},
		"?state=open":   {3, 1},
		"?state=closed": {2},
		"?state=merged": nil,
		"?state=all":    {3, 2, 1},
	} {
		if got, next := numbers(query); !slices.Equal(got, want) || next != "" {
			t.Errorf("%q: numbers %v next %q, want %v", query, got, next, want)
		}
	}

	got, next := numbers("?state=all&page_size=2")
	if !slices.Equal(got, []int{3, 2}) || next != "m1.2" {
		t.Fatalf("first page %v next %q", got, next)
	}
	if got, next = numbers("?state=all&page_size=2&page_token=" + next); !slices.Equal(got, []int{1}) || next != "" {
		t.Fatalf("second page %v next %q", got, next)
	}

	// The author is resolved; a closed one has who closed it.
	rec := h.get(repoPath("/merge-requests?state=closed"), h.adaToken)
	closed := decodeInto[mergeRequestPage](t, rec).MergeRequests[0]
	if closed.Author.Username != "bob" || closed.ClosedBy == nil || closed.ClosedBy.Username != "ada" || closed.ClosedAt == nil {
		t.Fatalf("closed = %+v", closed)
	}

	wantError(t, h.get(repoPath("/merge-requests?state=draft"), h.adaToken), http.StatusBadRequest, "state must be open, closed, merged or all")
	for _, tok := range []string{"3", "m1.x", "m1.0", "m2.3"} {
		wantError(t, h.get(repoPath("/merge-requests?page_token="+tok), h.adaToken), http.StatusBadRequest, "invalid page_token")
	}
	wantError(t, h.get(repoPath("/merge-requests?page_size=101"), h.adaToken), http.StatusBadRequest, "page_size must be between 1 and 100")

	h.mrs.setFail(errors.New("database down"))
	wantError(t, h.get(repoPath("/merge-requests"), h.adaToken), http.StatusServiceUnavailable, "service unavailable, try again")
}

// --- detail ---

func TestGetMergeRequest(t *testing.T) {
	h := newHarness(t)
	mr := h.seedMR(h.bob.ID, "feature", "main")
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	if err := h.mrs.Approve(context.Background(), mr.ID, h.ada.ID, sha1); err != nil {
		t.Fatal(err)
	}
	p := testPipeline(h.repoID, "")
	var listed *civ1.ListPipelinesRequest
	h.ci.list = func(req *civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
		listed = req
		return &civ1.ListPipelinesResponse{Pipelines: []*civ1.Pipeline{p}}, nil
	}

	rec := h.get(mrPath("1", ""), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	got := decodeInto[mergeRequestDetailJSON](t, rec)
	ms := got.MergeStatus
	if got.Number != 1 || got.Author.Username != "bob" || ms == nil || ms.Status != "clean" || !ms.Mergeable ||
		!ms.CanFastForward || *ms.SourceSHA != sha1 || *ms.TargetSHA != sha2 || len(ms.Conflicts) != 0 {
		t.Fatalf("detail = %+v, merge status %+v", got, ms)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].User.Username != "ada" || got.Approvals[0].SHA != sha1 {
		t.Fatalf("approvals = %+v", got.Approvals)
	}
	if got.Pipeline == nil || got.Pipeline.ID != p.GetId() || got.Pipeline.Status != "failed" {
		t.Fatalf("pipeline = %+v", got.Pipeline)
	}
	if listed.GetRef() != "refs/heads/feature" || listed.GetPageSize() != 1 || listed.GetRepositoryId() != h.repoID.String() {
		t.Fatalf("ListPipelines got %v", listed)
	}

	// ci-svc down: the merge request still loads, without a pipeline.
	h.ci.list = func(*civ1.ListPipelinesRequest) (*civ1.ListPipelinesResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	rec = h.get(mrPath("1", ""), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if decodeInto[mergeRequestDetailJSON](t, rec).Pipeline != nil {
		t.Fatal("pipeline without ci-svc")
	}

	// Conflicts, and a branch that is gone.
	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return &gitv1.CheckMergeResponse{
			SourceSha: sha1, TargetSha: sha2, Status: gitv1.MergeStatus_MERGE_STATUS_CONFLICTS,
			Conflicts: []*gitv1.ConflictFile{{Path: "invoice.go"}}, ConflictsTruncated: true,
		}, nil
	}
	ms = decodeInto[mergeRequestDetailJSON](t, h.get(mrPath("1", ""), h.adaToken)).MergeStatus
	if ms.Status != "conflicts" || ms.Mergeable || !slices.Equal(ms.Conflicts, []string{"invoice.go"}) || !ms.ConflictsTruncated {
		t.Fatalf("merge status = %+v", ms)
	}
	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return nil, status.Error(codes.NotFound, "branch not found: feature")
	}
	ms = decodeInto[mergeRequestDetailJSON](t, h.get(mrPath("1", ""), h.adaToken)).MergeStatus
	if ms.Status != "missing_branch" || ms.Mergeable || ms.SourceSHA != nil {
		t.Fatalf("merge status = %+v", ms)
	}
	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	wantError(t, h.get(mrPath("1", ""), h.adaToken), http.StatusServiceUnavailable, "git service unavailable")

	// A closed merge request is not checked.
	if _, err := h.mrs.SetMergeRequestState(context.Background(), mr.ID, mrOpen, mrClosed, h.ada.ID); err != nil {
		t.Fatal(err)
	}
	before := h.ops.checkCalls()
	rec = h.get(mrPath("1", ""), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if decodeInto[mergeRequestDetailJSON](t, rec).MergeStatus != nil || h.ops.checkCalls() != before {
		t.Fatal("a closed merge request was checked")
	}

	for _, n := range []string{"2", "0", "-1", "abc", "99999999999"} {
		wantError(t, h.get(mrPath(n, ""), h.adaToken), http.StatusNotFound, msgMRNotFound)
	}
	h.mrs.setFail(errors.New("database down"))
	wantError(t, h.get(mrPath("1", ""), h.adaToken), http.StatusServiceUnavailable, "service unavailable, try again")
}

// A merge whose answer was lost is finished by the next read, but only
// when dash-api recorded it and the source is still at the recorded commit.
func TestGetMergeRequestFinishesLostMerge(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED, false)

	// No recorded attempt: already merged is only why it cannot merge.
	h.seedMR(h.ada.ID, "a", "main")
	got := decodeInto[mergeRequestDetailJSON](t, h.get(mrPath("1", ""), h.adaToken))
	if got.State != mrOpen || got.MergeStatus.Status != "already_merged" || got.MergeStatus.Mergeable {
		t.Fatalf("without an attempt: %+v %+v", got.mergeRequestJSON, got.MergeStatus)
	}

	// An attempt at another commit: the source moved since.
	moved := h.seedMR(h.ada.ID, "b", "main")
	if err := h.mrs.StartMerge(ctx, moved.ID, sha2, h.bob.ID, "squash", baseSHA); err != nil {
		t.Fatal(err)
	}
	if got := decodeInto[mergeRequestDetailJSON](t, h.get(mrPath("2", ""), h.adaToken)); got.State != mrOpen {
		t.Fatalf("an attempt at another commit finished: %+v", got.mergeRequestJSON)
	}

	lost := h.seedMR(h.ada.ID, "c", "main")
	if err := h.mrs.StartMerge(ctx, lost.ID, sha1, h.bob.ID, "squash", baseSHA); err != nil {
		t.Fatal(err)
	}
	rec := h.get(mrPath("3", ""), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	got = decodeInto[mergeRequestDetailJSON](t, rec)
	if got.State != mrMerged || got.MergedBy == nil || got.MergedBy.Username != "bob" || got.MergeStrategy == nil ||
		*got.MergeStrategy != "squash" || got.MergeStatus != nil {
		t.Fatalf("finished: %+v", got.mergeRequestJSON)
	}
	stored := h.mr(3)
	if stored.DiffBaseSHA != baseSHA || stored.SourceSHA != sha1 || stored.MergingSHA != "" {
		t.Fatalf("stored: %+v", stored)
	}
}

// --- changes ---

func TestUpdateMergeRequest(t *testing.T) {
	h := newHarness(t)
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, false)
	h.seedMR(h.ada.ID, "feature", "main")
	path := mrPath("1", "")

	rec := h.do(http.MethodPatch, path, h.adaToken, `{"title":" Add invoices v2 ","description":"PDF and CSV."}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[mergeRequestDetailJSON](t, rec); got.Title != "Add invoices v2" || got.Description != "PDF and CSV." {
		t.Fatalf("edited: %+v", got.mergeRequestJSON)
	}

	rec = h.do(http.MethodPatch, path, h.adaToken, `{"state":"closed"}`)
	wantStatus(t, rec, http.StatusOK)
	got := decodeInto[mergeRequestDetailJSON](t, rec)
	if got.State != mrClosed || got.ClosedBy == nil || got.ClosedBy.Username != "ada" || got.ClosedAt == nil || got.MergeStatus != nil {
		t.Fatalf("closed: %+v", got.mergeRequestJSON)
	}
	// Closing again changes nothing.
	wantStatus(t, h.do(http.MethodPatch, path, h.adaToken, `{"state":"closed"}`), http.StatusOK)

	// Reopening is refused while another open one has the same branches.
	h.seedMR(h.ada.ID, "feature", "main")
	wantError(t, h.do(http.MethodPatch, path, h.adaToken, `{"state":"open"}`), http.StatusConflict,
		"another open merge request has the same branches")
	if _, err := h.mrs.SetMergeRequestState(context.Background(), h.mr(2).ID, mrOpen, mrClosed, h.ada.ID); err != nil {
		t.Fatal(err)
	}
	rec = h.do(http.MethodPatch, path, h.adaToken, `{"state":"open"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[mergeRequestDetailJSON](t, rec); got.State != mrOpen || got.ClosedBy != nil || got.MergeStatus == nil {
		t.Fatalf("reopened: %+v", got.mergeRequestJSON)
	}

	for _, tc := range []struct{ body, msg string }{
		{`{"title":""}`, "title must be 1 to 255 characters"},
		{`{"state":"merged"}`, "state must be open or closed"},
		{`{"labels":[]}`, "invalid request body"},
	} {
		wantError(t, h.do(http.MethodPatch, path, h.adaToken, tc.body), http.StatusBadRequest, tc.msg)
	}
	wantError(t, h.do(http.MethodPatch, mrPath("9", ""), h.adaToken, `{"state":"closed"}`), http.StatusNotFound, msgMRNotFound)

	// A merged merge request keeps its state.
	if _, err := h.mrs.FinishMerge(context.Background(), h.mr(1).ID, MergeResult{Strategy: "merge_commit", By: h.ada.ID, SourceSHA: sha1}); err != nil {
		t.Fatal(err)
	}
	wantError(t, h.do(http.MethodPatch, path, h.adaToken, `{"state":"closed"}`), http.StatusConflict,
		"a merged merge request cannot be closed or reopened")
}

func TestMergeRequestDiff(t *testing.T) {
	h := newHarness(t)
	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return comparison(), nil }
	h.seedMR(h.ada.ID, "feature", "main")

	rec := h.get(mrPath("1", "/diff"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[comparisonJSON](t, rec); len(got.Commits) != 1 || len(got.Files) != 1 {
		t.Fatalf("diff = %+v", got)
	}
	if req := h.diffs.last(); req.GetBase() != "refs/heads/main" || req.GetHead() != "refs/heads/feature" {
		t.Fatalf("open: CompareRefs got %v", req)
	}

	// Once merged, the saved commits: the source branch may be gone.
	if _, err := h.mrs.FinishMerge(context.Background(), h.mr(1).ID, MergeResult{
		Strategy: "merge_commit", By: h.ada.ID, DiffBaseSHA: sha2, SourceSHA: sha1, MergeCommitSHA: mergeSHA,
	}); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.get(mrPath("1", "/diff"), h.adaToken), http.StatusOK)
	if req := h.diffs.last(); req.GetBase() != sha2 || req.GetHead() != sha1 {
		t.Fatalf("merged: CompareRefs got %v", req)
	}

	h.seedMR(h.ada.ID, "gone", "main")
	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) {
		return nil, status.Error(codes.NotFound, "ref not found")
	}
	wantError(t, h.get(mrPath("2", "/diff"), h.adaToken), http.StatusNotFound, "a branch of this merge request no longer exists")
}

func TestApprovals(t *testing.T) {
	h := newHarness(t, withRealAccess())
	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, false)
	h.seedMR(h.ada.ID, "feature", "main")
	path := mrPath("1", "/approvals")

	wantError(t, h.do(http.MethodPost, path, h.adaToken, ""), http.StatusForbidden, "you cannot approve your own merge request")

	rec := h.do(http.MethodPost, path, h.bobToken, "")
	wantStatus(t, rec, http.StatusOK)
	got := decodeInto[mergeRequestDetailJSON](t, rec).Approvals
	if len(got) != 1 || got[0].User.Username != "bob" || got[0].SHA != sha1 {
		t.Fatalf("approvals = %+v", got)
	}

	// Approving again after a push moves the approval to the new commit.
	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return &gitv1.CheckMergeResponse{SourceSha: mergeSHA, TargetSha: sha2, Status: gitv1.MergeStatus_MERGE_STATUS_CLEAN}, nil
	}
	got = decodeInto[mergeRequestDetailJSON](t, h.do(http.MethodPost, path, h.bobToken, "")).Approvals
	if len(got) != 1 || got[0].SHA != mergeSHA {
		t.Fatalf("approvals after a push = %+v", got)
	}

	rec = h.do(http.MethodDelete, path, h.bobToken, "")
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[mergeRequestDetailJSON](t, rec).Approvals; len(got) != 0 {
		t.Fatalf("approvals after withdrawing = %+v", got)
	}
	// Withdrawing nothing is fine.
	wantStatus(t, h.do(http.MethodDelete, path, h.bobToken, ""), http.StatusOK)

	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return nil, status.Error(codes.NotFound, "branch not found")
	}
	wantError(t, h.do(http.MethodPost, path, h.bobToken, ""), http.StatusConflict, "a branch of this merge request no longer exists")

	if _, err := h.mrs.SetMergeRequestState(context.Background(), h.mr(1).ID, mrOpen, mrClosed, h.ada.ID); err != nil {
		t.Fatal(err)
	}
	wantError(t, h.do(http.MethodPost, path, h.bobToken, ""), http.StatusConflict, "only an open merge request can be approved")
}

// --- merge ---

func TestMergeRefusals(t *testing.T) {
	h := newHarness(t)
	h.seedMR(h.ada.ID, "feature", "main")
	path := mrPath("1", "/merge")
	body := `{"strategy":"merge_commit","sha":"` + sha1 + `"}`

	for _, tc := range []struct{ body, msg string }{
		{`{"strategy":"rebase","sha":"` + sha1 + `"}`, "strategy must be merge_commit, squash or fast_forward"},
		{`{"strategy":"squash","sha":"4bdc553"}`, "sha must be the full SHA of the source commit"},
		{`{"strategy":"squash","sha":"` + strings.ToUpper(sha1) + `"}`, "sha must be the full SHA of the source commit"},
		{`{"strategy":"squash","sha":"` + sha1 + `","delete_source":true}`, "invalid request body"},
	} {
		wantError(t, h.do(http.MethodPost, path, h.adaToken, tc.body), http.StatusBadRequest, tc.msg)
	}

	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return nil, status.Error(codes.NotFound, "branch not found")
	}
	wantRefusal(t, h.do(http.MethodPost, path, h.adaToken, body), "missing_branch")

	// The user saw sha2; the source is at sha1 now.
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	wantRefusal(t, h.do(http.MethodPost, path, h.adaToken, `{"strategy":"merge_commit","sha":"`+sha2+`"}`), "source_moved")

	for st, reason := range map[gitv1.MergeStatus]string{
		gitv1.MergeStatus_MERGE_STATUS_CONFLICTS:      "conflicts",
		gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED: "already_merged",
		gitv1.MergeStatus_MERGE_STATUS_UNRELATED:      "unrelated",
		gitv1.MergeStatus(99):                         "conflicts",
	} {
		h.checkAnswers(st, false)
		wantRefusal(t, h.do(http.MethodPost, path, h.adaToken, body), reason)
	}

	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, false)
	wantRefusal(t, h.do(http.MethodPost, path, h.adaToken, `{"strategy":"fast_forward","sha":"`+sha1+`"}`), "fast_forward_impossible")

	h.ops.check = func(*gitv1.CheckMergeRequest) (*gitv1.CheckMergeResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	wantError(t, h.do(http.MethodPost, path, h.adaToken, body), http.StatusServiceUnavailable, "git service unavailable")

	if len(h.ops.mergeCalls()) != 0 {
		t.Fatal("git-svc was asked to merge a refused merge request")
	}
	if mr := h.mr(1); mr.State != mrOpen || mr.MergingSHA != "" {
		t.Fatalf("after refusals: %+v", mr)
	}

	if _, err := h.mrs.SetMergeRequestState(context.Background(), h.mr(1).ID, mrOpen, mrClosed, h.ada.ID); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, h.do(http.MethodPost, path, h.adaToken, body), "not_open")
	wantError(t, h.do(http.MethodPost, mrPath("7", "/merge"), h.adaToken, body), http.StatusNotFound, msgMRNotFound)
}

func TestMerge(t *testing.T) {
	for _, tc := range []struct {
		name, strategy, message string
		by                      func(h *harness) (string, uuid.UUID)
		author, committer       string // usernames; "" for none
		wantMessage             string
		wantStrategy            gitv1.MergeStrategy
	}{
		{
			name: "merge commit", strategy: "merge_commit", author: "ada",
			wantMessage:  "Merge branch 'feature' into 'main'\n\nAdd invoices\n\nMerge request !1",
			wantStrategy: gitv1.MergeStrategy_MERGE_STRATEGY_MERGE_COMMIT,
		},
		{
			name: "squash by another user", strategy: "squash", author: "ada", committer: "bob",
			by:           func(h *harness) (string, uuid.UUID) { return h.bobToken, h.bob.ID },
			wantMessage:  "Add invoices (!1)\n\nInvoices as PDF.",
			wantStrategy: gitv1.MergeStrategy_MERGE_STRATEGY_SQUASH,
		},
		{
			name: "squash with a message", strategy: "squash", message: "Invoices", author: "ada",
			wantMessage:  "Invoices",
			wantStrategy: gitv1.MergeStrategy_MERGE_STRATEGY_SQUASH,
		},
		{
			name: "fast forward", strategy: "fast_forward",
			wantMessage:  "Merge branch 'feature' into 'main'\n\nAdd invoices\n\nMerge request !1",
			wantStrategy: gitv1.MergeStrategy_MERGE_STRATEGY_FAST_FORWARD,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, withAccess(levelFunc(func(uuid.UUID, uuid.UUID, uuid.UUID) (Level, error) { return LevelWrite, nil })))
			h.seedMR(h.ada.ID, "feature", "main")
			h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
			h.ops.merge = func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) {
				// The attempt is recorded before git-svc merges.
				if mr, _ := h.mrs.GetMergeRequest(context.Background(), h.repoID, 1); mr.MergingSHA != sha1 || mr.MergingStrategy != tc.strategy || mr.DiffBaseSHA != baseSHA {
					t.Errorf("attempt not recorded: %+v", mr)
				}
				return &gitv1.MergeBranchesResponse{OldTargetSha: sha2, NewTargetSha: mergeSHA}, nil
			}
			token, me := h.adaToken, h.ada.ID
			if tc.by != nil {
				token, me = tc.by(h)
			}
			body, _ := json.Marshal(map[string]string{"strategy": tc.strategy, "sha": sha1, "message": tc.message})

			rec := h.do(http.MethodPost, mrPath("1", "/merge"), token, string(body))
			wantStatus(t, rec, http.StatusOK)
			got := decodeInto[mergeRequestDetailJSON](t, rec)
			if got.State != mrMerged || got.MergedBy == nil || got.MergedBy.ID != me || *got.MergeStrategy != tc.strategy ||
				*got.MergeCommitSHA != mergeSHA || got.MergeStatus != nil {
				t.Fatalf("merged: %+v", got.mergeRequestJSON)
			}
			stored := h.mr(1)
			if stored.DiffBaseSHA != sha2 || stored.SourceSHA != sha1 || stored.MergingSHA != "" {
				t.Fatalf("stored: %+v", stored)
			}

			calls := h.ops.mergeCalls()
			if len(calls) != 1 {
				t.Fatalf("%d merges", len(calls))
			}
			req := calls[0]
			if req.GetSourceBranch() != "feature" || req.GetTargetBranch() != "main" || req.GetStrategy() != tc.wantStrategy ||
				req.GetExpectedSourceSha() != sha1 || req.GetMergerId() != me.String() || req.GetMessage() != tc.wantMessage ||
				req.GetRepositoryId() != h.repoID.String() {
				t.Fatalf("MergeBranches got %v", req)
			}
			if got := req.GetAuthor().GetName(); got != tc.author {
				t.Errorf("author = %q, want %q", got, tc.author)
			}
			if tc.author != "" && req.GetAuthor().GetEmail() != tc.author+"@example.com" {
				t.Errorf("author email = %q", req.GetAuthor().GetEmail())
			}
			if got := req.GetCommitter().GetName(); got != tc.committer {
				t.Errorf("committer = %q, want %q", got, tc.committer)
			}
		})
	}
}

func TestMergeFailures(t *testing.T) {
	body := `{"strategy":"merge_commit","sha":"` + sha1 + `"}`
	for _, tc := range []struct {
		name       string
		err        error
		reason     string // the 409's reason; "" for another answer
		code       int
		keepsTry   bool
		wantMerged bool
	}{
		{name: "conflicts", err: mergeRefusal(t, gitv1.MergeErrorReason_MERGE_ERROR_REASON_CONFLICTS), reason: "conflicts"},
		{name: "source moved", err: mergeRefusal(t, gitv1.MergeErrorReason_MERGE_ERROR_REASON_SOURCE_MOVED), reason: "source_moved"},
		{name: "no detail", err: status.Error(codes.FailedPrecondition, "cannot merge"), reason: "conflicts"},
		{name: "target moved", err: status.Error(codes.Aborted, "target moved"), reason: "target_moved"},
		{name: "branch deleted", err: status.Error(codes.NotFound, "branch not found"), reason: "missing_branch"},
		{name: "invalid", err: status.Error(codes.InvalidArgument, "bad message"), code: http.StatusBadRequest},
		{name: "already merged", err: mergeRefusal(t, gitv1.MergeErrorReason_MERGE_ERROR_REASON_ALREADY_MERGED), code: http.StatusOK, wantMerged: true},
		{name: "unavailable", err: status.Error(codes.Unavailable, "down"), code: http.StatusServiceUnavailable, keepsTry: true},
		{name: "deadline", err: status.Error(codes.DeadlineExceeded, "slow"), code: http.StatusServiceUnavailable, keepsTry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.seedMR(h.ada.ID, "feature", "main")
			h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
			h.ops.merge = func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) { return nil, tc.err }

			rec := h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, body)
			if tc.reason != "" {
				wantRefusal(t, rec, tc.reason)
			} else {
				wantStatus(t, rec, tc.code)
			}
			mr := h.mr(1)
			if (mr.State == mrMerged) != tc.wantMerged {
				t.Fatalf("state = %s", mr.State)
			}
			if kept := mr.MergingSHA == sha1; kept != tc.keepsTry {
				t.Fatalf("attempt kept = %v, want %v", kept, tc.keepsTry)
			}
		})
	}
}

// After a lost answer, a repeated merge of the same commit finishes the
// merge request instead of refusing it as already merged.
func TestMergeRepeatedAfterLostAnswer(t *testing.T) {
	h := newHarness(t)
	h.seedMR(h.ada.ID, "feature", "main")
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	h.ops.merge = func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) {
		return nil, status.Error(codes.Unavailable, "connection reset")
	}
	body := `{"strategy":"squash","sha":"` + sha1 + `"}`
	wantStatus(t, h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, body), http.StatusServiceUnavailable)

	// git-svc did merge.
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED, false)
	rec := h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, body)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[mergeRequestDetailJSON](t, rec); got.State != mrMerged || *got.MergeStrategy != "squash" {
		t.Fatalf("merged: %+v", got.mergeRequestJSON)
	}
	if n := len(h.ops.mergeCalls()); n != 1 {
		t.Fatalf("%d merges, want 1", n)
	}
}

// A repeat after a merge that finished, whose answer the client never got,
// answers 200 with the merged merge request and does not merge again. A
// different source commit is still refused.
func TestMergeRepeatedAfterMerged(t *testing.T) {
	h := newHarness(t)
	h.seedMR(h.ada.ID, "feature", "main")
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	h.ops.merge = func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) {
		return &gitv1.MergeBranchesResponse{OldTargetSha: sha2, NewTargetSha: mergeSHA}, nil
	}
	body := `{"strategy":"merge_commit","sha":"` + sha1 + `"}`
	wantStatus(t, h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, body), http.StatusOK)

	rec := h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, body)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeInto[mergeRequestDetailJSON](t, rec); got.State != mrMerged || *got.MergeCommitSHA != mergeSHA {
		t.Fatalf("repeat: %+v", got.mergeRequestJSON)
	}
	if n := len(h.ops.mergeCalls()); n != 1 {
		t.Fatalf("%d merges, want 1", n)
	}
	wantRefusal(t, h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, `{"strategy":"merge_commit","sha":"`+sha2+`"}`), "not_open")
}

// If recording the merge fails, the attempt stays for the next read.
func TestMergeSaveFails(t *testing.T) {
	h := newHarness(t)
	h.seedMR(h.ada.ID, "feature", "main")
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	h.ops.merge = func(*gitv1.MergeBranchesRequest) (*gitv1.MergeBranchesResponse, error) {
		return &gitv1.MergeBranchesResponse{OldTargetSha: sha2, NewTargetSha: mergeSHA}, nil
	}
	h.mrs.failFinish = errors.New("database down")
	wantError(t, h.do(http.MethodPost, mrPath("1", "/merge"), h.adaToken, `{"strategy":"merge_commit","sha":"`+sha1+`"}`),
		http.StatusServiceUnavailable, "service unavailable, try again")
	if mr := h.mr(1); mr.State != mrOpen || mr.MergingSHA != sha1 {
		t.Fatalf("after a failed save: %+v", mr)
	}

	h.mrs.failFinish = nil
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED, false)
	if got := decodeInto[mergeRequestDetailJSON](t, h.get(mrPath("1", ""), h.adaToken)); got.State != mrMerged {
		t.Fatalf("not finished on read: %+v", got.mergeRequestJSON)
	}
}

func TestMergeRequestLevels(t *testing.T) {
	h := newHarness(t, withRealAccess())
	h.diffs.compare = func(*gitv1.CompareRefsRequest) (*gitv1.CompareRefsResponse, error) { return comparison(), nil }
	h.checkAnswers(gitv1.MergeStatus_MERGE_STATUS_CLEAN, true)
	h.seedMR(h.ada.ID, "feature", "main")

	wantError(t, h.get(repoPath("/merge-requests"), h.bobToken), http.StatusNotFound, msgRepoNotFound)

	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelRead)
	for _, path := range []string{"/compare?base=main&head=feature", "/merge-requests", "/merge-requests/1", "/merge-requests/1/diff"} {
		wantStatus(t, h.get(repoPath(path), h.bobToken), http.StatusOK)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/merge-requests", `{"title":"x","source_branch":"x","target_branch":"main"}`},
		{http.MethodPatch, "/merge-requests/1", `{"state":"closed"}`},
		{http.MethodPost, "/merge-requests/1/approvals", ""},
		{http.MethodDelete, "/merge-requests/1/approvals", ""},
		{http.MethodPost, "/merge-requests/1/merge", `{"strategy":"squash","sha":"` + sha1 + `"}`},
	} {
		wantError(t, h.do(tc.method, repoPath(tc.path), h.bobToken, tc.body), http.StatusForbidden, msgWriteNeed)
	}
	if h.mr(1).State != mrOpen || len(h.ops.mergeCalls()) != 0 {
		t.Fatal("a reader changed the merge request")
	}
}

func TestDefaultMergeMessage(t *testing.T) {
	mr := MergeRequest{Number: 12, Title: "Add invoices", Description: "  ", SourceBranch: "feature", TargetBranch: "main"}
	if got := defaultMergeMessage(mr, "squash"); got != "Add invoices (!12)" {
		t.Errorf("squash without a description = %q", got)
	}
	if got := defaultMergeMessage(mr, "merge_commit"); got != "Merge branch 'feature' into 'main'\n\nAdd invoices\n\nMerge request !12" {
		t.Errorf("merge commit = %q", got)
	}
}
