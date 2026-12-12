package dashapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Merge requests, part 1 (WBS-8.2, FR-38 to FR-44): open one with a diff
// preview, list them by state, close and reopen, approve, and merge with
// one of three strategies. Commits and diffs are read live from git-svc
// (DiffService, OperationService; git2-codeplane ADR 0017), so a push to
// the source shows at once (FR-39).
//
// git-svc does not decide who may merge: dash-api does, before it calls
// MergeBranches. In part 1 a merge needs write access; required approvals
// and allowed mergers come with branch rules (FR-36, WBS-7.1). A failed
// pipeline warns in Dash but does not block (FR-59).

const (
	msgMRNotFound = "merge request not found"

	maxTitleLen = 255
	// mrPageTokenPrefix marks the list's page token: the number of the
	// last merge request of the page.
	mrPageTokenPrefix = "m1."
)

var fullSHAPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// --- JSON shapes ---

type mergeRequestJSON struct {
	Number         int          `json:"number"`
	Title          string       `json:"title"`
	Description    string       `json:"description"`
	State          string       `json:"state"`
	Author         *userRefJSON `json:"author"`
	SourceBranch   string       `json:"source_branch"`
	TargetBranch   string       `json:"target_branch"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
	ClosedAt       *time.Time   `json:"closed_at"`
	ClosedBy       *userRefJSON `json:"closed_by"`
	MergedAt       *time.Time   `json:"merged_at"`
	MergedBy       *userRefJSON `json:"merged_by"`
	MergeStrategy  *string      `json:"merge_strategy"`
	MergeCommitSHA *string      `json:"merge_commit_sha"`
}

type approvalJSON struct {
	User      *userRefJSON `json:"user"`
	SHA       string       `json:"sha"`
	CreatedAt time.Time    `json:"created_at"`
}

// mergeStatusJSON is whether an open merge request can be merged now, and
// if not, why (FR-43).
type mergeStatusJSON struct {
	// clean, conflicts, already_merged, unrelated or missing_branch.
	Status             string   `json:"status"`
	Mergeable          bool     `json:"mergeable"`
	CanFastForward     bool     `json:"can_fast_forward"`
	SourceSHA          *string  `json:"source_sha"`
	TargetSHA          *string  `json:"target_sha"`
	Conflicts          []string `json:"conflicts"`
	ConflictsTruncated bool     `json:"conflicts_truncated"`
}

type mergeRequestDetailJSON struct {
	mergeRequestJSON
	Approvals []approvalJSON `json:"approvals"`
	// Null unless the merge request is open.
	MergeStatus *mergeStatusJSON `json:"merge_status"`
	// The newest pipeline of the source branch (FR-59); null without CI or
	// pipelines.
	Pipeline *pipelineSummaryJSON `json:"pipeline"`
}

type mergeRequestPage struct {
	MergeRequests []mergeRequestJSON `json:"merge_requests"`
	NextPageToken string             `json:"next_page_token,omitempty"`
}

// comparisonJSON is CompareRefs: what head brings to base.
type comparisonJSON struct {
	BaseSHA          string         `json:"base_sha"`
	HeadSHA          string         `json:"head_sha"`
	MergeBaseSHA     string         `json:"merge_base_sha"`
	AheadBy          int32          `json:"ahead_by"`
	BehindBy         int32          `json:"behind_by"`
	Commits          []commitJSON   `json:"commits"`
	CommitsTruncated bool           `json:"commits_truncated"`
	Stats            diffStatsJSON  `json:"stats"`
	Files            []fileDiffJSON `json:"files"`
	FilesTruncated   bool           `json:"files_truncated"`
}

var mergeStatuses = map[gitv1.MergeStatus]string{
	gitv1.MergeStatus_MERGE_STATUS_CLEAN:          "clean",
	gitv1.MergeStatus_MERGE_STATUS_CONFLICTS:      "conflicts",
	gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED: "already_merged",
	gitv1.MergeStatus_MERGE_STATUS_UNRELATED:      "unrelated",
}

var strategies = map[string]gitv1.MergeStrategy{
	"merge_commit": gitv1.MergeStrategy_MERGE_STRATEGY_MERGE_COMMIT,
	"squash":       gitv1.MergeStrategy_MERGE_STRATEGY_SQUASH,
	"fast_forward": gitv1.MergeStrategy_MERGE_STRATEGY_FAST_FORWARD,
}

// mergeRefusals are the reasons of a refused merge, with what Dash shows.
var mergeRefusals = map[gitv1.MergeErrorReason]struct{ reason, msg string }{
	gitv1.MergeErrorReason_MERGE_ERROR_REASON_CONFLICTS:               {"conflicts", "the branches have conflicts"},
	gitv1.MergeErrorReason_MERGE_ERROR_REASON_FAST_FORWARD_IMPOSSIBLE: {"fast_forward_impossible", "the target branch has commits the source branch does not have"},
	gitv1.MergeErrorReason_MERGE_ERROR_REASON_SOURCE_MOVED:            {"source_moved", "the source branch has new commits; review them first"},
	gitv1.MergeErrorReason_MERGE_ERROR_REASON_ALREADY_MERGED:          {"already_merged", "the target branch already has every change of the source branch"},
	gitv1.MergeErrorReason_MERGE_ERROR_REASON_UNRELATED:               {"unrelated", "the branches have no common history"},
}

// statusRefusal is the refusal that matches a CheckMerge status that is
// not clean.
var statusRefusal = map[gitv1.MergeStatus]gitv1.MergeErrorReason{
	gitv1.MergeStatus_MERGE_STATUS_CONFLICTS:      gitv1.MergeErrorReason_MERGE_ERROR_REASON_CONFLICTS,
	gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED: gitv1.MergeErrorReason_MERGE_ERROR_REASON_ALREADY_MERGED,
	gitv1.MergeStatus_MERGE_STATUS_UNRELATED:      gitv1.MergeErrorReason_MERGE_ERROR_REASON_UNRELATED,
}

func headRef(branch string) string { return "refs/heads/" + branch }

func (u *userRefs) byID(ctx context.Context, id uuid.UUID) (*userRefJSON, error) {
	if id == uuid.Nil {
		return nil, nil
	}
	return u.ref(ctx, id.String())
}

func (u *userRefs) mergeRequest(ctx context.Context, mr MergeRequest) (mergeRequestJSON, error) {
	out := mergeRequestJSON{
		Number:         mr.Number,
		Title:          mr.Title,
		Description:    mr.Description,
		State:          mr.State,
		SourceBranch:   mr.SourceBranch,
		TargetBranch:   mr.TargetBranch,
		CreatedAt:      mr.CreatedAt,
		UpdatedAt:      mr.UpdatedAt,
		ClosedAt:       mr.ClosedAt,
		MergedAt:       mr.MergedAt,
		MergeStrategy:  nonEmpty(mr.MergeStrategy),
		MergeCommitSHA: nonEmpty(mr.MergeCommitSHA),
	}
	var err error
	if out.Author, err = u.byID(ctx, mr.AuthorID); err != nil {
		return out, err
	}
	if out.ClosedBy, err = u.byID(ctx, mr.ClosedBy); err != nil {
		return out, err
	}
	if out.MergedBy, err = u.byID(ctx, mr.MergedBy); err != nil {
		return out, err
	}
	return out, nil
}

func (h *Handler) toComparison(ctx context.Context, resp *gitv1.CompareRefsResponse) (comparisonJSON, error) {
	users, err := h.commitUsers(ctx, resp.GetCommits()...)
	if err != nil {
		return comparisonJSON{}, err
	}
	out := comparisonJSON{
		BaseSHA:          resp.GetBaseSha(),
		HeadSHA:          resp.GetHeadSha(),
		MergeBaseSHA:     resp.GetMergeBaseSha(),
		AheadBy:          resp.GetAheadBy(),
		BehindBy:         resp.GetBehindBy(),
		Commits:          make([]commitJSON, 0, len(resp.GetCommits())),
		CommitsTruncated: resp.GetCommitsTruncated(),
		Stats: diffStatsJSON{
			Additions:    resp.GetStats().GetAdditions(),
			Deletions:    resp.GetStats().GetDeletions(),
			FilesChanged: resp.GetStats().GetFilesChanged(),
		},
		Files:          make([]fileDiffJSON, 0, len(resp.GetFiles())),
		FilesTruncated: resp.GetFilesTruncated(),
	}
	for _, c := range resp.GetCommits() {
		out.Commits = append(out.Commits, toCommit(c, users))
	}
	for _, f := range resp.GetFiles() {
		out.Files = append(out.Files, toFileDiff(f))
	}
	return out, nil
}

// --- lookups ---

// loadMergeRequest returns the merge request of the URL, or answers itself
// and returns false.
func (h *Handler) loadMergeRequest(w http.ResponseWriter, r *http.Request) (MergeRequest, bool) {
	n, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || n < 1 || n > 1<<31-1 {
		httpx.Error(w, http.StatusNotFound, msgMRNotFound)
		return MergeRequest{}, false
	}
	mr, err := h.deps.MergeRequests.GetMergeRequest(r.Context(), repoFrom(r.Context()).ID, n)
	switch {
	case errors.Is(err, ErrMergeRequestNotFound):
		httpx.Error(w, http.StatusNotFound, msgMRNotFound)
		return MergeRequest{}, false
	case err != nil:
		writeUnavailable(w, r, "get merge request", err)
		return MergeRequest{}, false
	}
	return mr, true
}

// checkMerge asks git-svc whether mr can be merged now. A missing branch
// is an answer (nil, nil, missing = true); a fault is an error.
func (h *Handler) checkMerge(ctx context.Context, repoID uuid.UUID, mr MergeRequest) (*gitv1.CheckMergeResponse, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	resp, err := h.deps.Operations.CheckMerge(ctx, &gitv1.CheckMergeRequest{
		RepositoryId: repoID.String(), SourceBranch: mr.SourceBranch, TargetBranch: mr.TargetBranch,
	})
	if status.Code(err) == codes.NotFound {
		return nil, true, nil
	}
	return resp, false, err
}

// latestPipeline is the newest pipeline of a branch, or nil without CI,
// without pipelines, or when ci-svc fails: a merge request must still load
// while ci-svc is down.
func (h *Handler) latestPipeline(r *http.Request, repoID uuid.UUID, branch string) *pipelineSummaryJSON {
	if h.deps.Pipelines == nil {
		return nil
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Pipelines.ListPipelines(ctx, &civ1.ListPipelinesRequest{
		RepositoryId: repoID.String(), Ref: headRef(branch), PageSize: 1,
	})
	if err != nil {
		logFault(r, "latest pipeline of a merge request", err)
		return nil
	}
	if len(resp.GetPipelines()) == 0 {
		return nil
	}
	p := toPipelineSummary(resp.GetPipelines()[0])
	return &p
}

// writeDetail answers with the merge request, its approvals, whether it
// can be merged and its source's newest pipeline.
//
// It also finishes a merge whose answer was lost: if dash-api asked
// git-svc to merge commit X (merging_sha) and git-svc now says the source,
// still at X, is already merged, that merge happened.
func (h *Handler) writeDetail(w http.ResponseWriter, r *http.Request, code int, mr MergeRequest) {
	ctx := r.Context()
	repoID := repoFrom(ctx).ID
	out := mergeRequestDetailJSON{Approvals: []approvalJSON{}}

	if mr.State == mrOpen {
		cm, missing, err := h.checkMerge(ctx, repoID, mr)
		if err != nil {
			writeGitError(w, r, err)
			return
		}
		switch {
		case missing:
			out.MergeStatus = &mergeStatusJSON{Status: "missing_branch", Conflicts: []string{}}
		case cm.GetStatus() == gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED && mr.MergingSHA != "" && cm.GetSourceSha() == mr.MergingSHA:
			healed, err := h.deps.MergeRequests.FinishMerge(ctx, mr.ID, MergeResult{
				Strategy: mr.MergingStrategy, By: mr.MergingBy, SourceSHA: mr.MergingSHA,
			})
			if err != nil {
				writeUnavailable(w, r, "finish an earlier merge", err)
				return
			}
			mr = healed
		default:
			out.MergeStatus = toMergeStatus(cm)
		}
	}

	users := h.newUserRefs()
	base, err := users.mergeRequest(ctx, mr)
	if err != nil {
		writeUnavailable(w, r, "find merge request users", err)
		return
	}
	out.mergeRequestJSON = base
	approvals, err := h.deps.MergeRequests.ListApprovals(ctx, mr.ID)
	if err != nil {
		writeUnavailable(w, r, "list approvals", err)
		return
	}
	for _, a := range approvals {
		u, err := users.byID(ctx, a.UserID)
		if err != nil {
			writeUnavailable(w, r, "find approvers", err)
			return
		}
		out.Approvals = append(out.Approvals, approvalJSON{User: u, SHA: a.SHA, CreatedAt: a.CreatedAt})
	}
	out.Pipeline = h.latestPipeline(r, repoID, mr.SourceBranch)
	httpx.JSON(w, code, out)
}

func toMergeStatus(cm *gitv1.CheckMergeResponse) *mergeStatusJSON {
	st, ok := mergeStatuses[cm.GetStatus()]
	if !ok {
		st = "conflicts" // a status this dash-api does not know never looks mergeable
	}
	out := &mergeStatusJSON{
		Status:             st,
		Mergeable:          st == "clean",
		CanFastForward:     cm.GetCanFastForward(),
		SourceSHA:          nonEmpty(cm.GetSourceSha()),
		TargetSHA:          nonEmpty(cm.GetTargetSha()),
		Conflicts:          make([]string, 0, len(cm.GetConflicts())),
		ConflictsTruncated: cm.GetConflictsTruncated(),
	}
	for _, c := range cm.GetConflicts() {
		out.Conflicts = append(out.Conflicts, c.GetPath())
	}
	return out
}

// --- routes ---

// compare answers GET …/compare?base=&head= (DiffService.CompareRefs): what
// head would bring to base, for the new merge request preview (FR-38).
func (h *Handler) compare(w http.ResponseWriter, r *http.Request) {
	base, ok := queryParam(w, r, "base", maxRefLen)
	if !ok {
		return
	}
	head, ok := queryParam(w, r, "head", maxRefLen)
	if !ok {
		return
	}
	if base == "" || head == "" {
		httpx.Error(w, http.StatusBadRequest, "base and head are required")
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Diffs.CompareRefs(ctx, &gitv1.CompareRefsRequest{
		RepositoryId: repoFrom(r.Context()).ID.String(), Base: base, Head: head,
	})
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	out, err := h.toComparison(r.Context(), resp)
	if err != nil {
		writeUnavailable(w, r, "find commit authors", err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// listMergeRequests answers GET …/merge-requests?state= (FR-44): open by
// default, newest first.
func (h *Handler) listMergeRequests(w http.ResponseWriter, r *http.Request) {
	size, ok := pageSize(w, r)
	if !ok {
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "":
		state = mrOpen
	case mrOpen, mrClosed, mrMerged:
	case "all":
		state = ""
	default:
		httpx.Error(w, http.StatusBadRequest, "state must be open, closed, merged or all")
		return
	}
	before := 0
	if tok := r.URL.Query().Get("page_token"); tok != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(tok, mrPageTokenPrefix))
		if !strings.HasPrefix(tok, mrPageTokenPrefix) || err != nil || n < 1 {
			httpx.Error(w, http.StatusBadRequest, "invalid page_token")
			return
		}
		before = n
	}
	rows, err := h.deps.MergeRequests.ListMergeRequests(r.Context(), repoFrom(r.Context()).ID, state, before, int(size)+1)
	if err != nil {
		writeUnavailable(w, r, "list merge requests", err)
		return
	}
	page := mergeRequestPage{MergeRequests: make([]mergeRequestJSON, 0, len(rows))}
	if len(rows) > int(size) {
		rows = rows[:size]
		page.NextPageToken = mrPageTokenPrefix + strconv.Itoa(rows[len(rows)-1].Number)
	}
	users := h.newUserRefs()
	for _, mr := range rows {
		out, err := users.mergeRequest(r.Context(), mr)
		if err != nil {
			writeUnavailable(w, r, "find merge request users", err)
			return
		}
		page.MergeRequests = append(page.MergeRequests, out)
	}
	httpx.JSON(w, http.StatusOK, page)
}

type createMergeRequestBody struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch"`
}

// validTitle trims a title and checks its length.
func validTitle(w http.ResponseWriter, title string) (string, bool) {
	t := strings.TrimSpace(title)
	if t == "" || utf8.RuneCountInString(t) > maxTitleLen {
		httpx.Error(w, http.StatusBadRequest, "title must be 1 to 255 characters")
		return "", false
	}
	return t, true
}

// createMergeRequest answers POST …/merge-requests (write, FR-38). The
// source must have commits the target lacks, and only one open merge
// request may exist for a pair of branches.
func (h *Handler) createMergeRequest(w http.ResponseWriter, r *http.Request) {
	var body createMergeRequestBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	title, ok := validTitle(w, body.Title)
	if !ok {
		return
	}
	src, dst := body.SourceBranch, body.TargetBranch
	switch {
	case src == "" || dst == "":
		httpx.Error(w, http.StatusBadRequest, "source_branch and target_branch are required")
		return
	case len(src) > maxRefLen || len(dst) > maxRefLen || strings.HasPrefix(src, "refs/") || strings.HasPrefix(dst, "refs/"):
		httpx.Error(w, http.StatusBadRequest, "source_branch and target_branch must be branch names")
		return
	case src == dst:
		httpx.Error(w, http.StatusBadRequest, "source_branch and target_branch must differ")
		return
	}

	info := repoFrom(r.Context())
	ctx, cancel := rpcContext(r)
	defer cancel()
	cmp, err := h.deps.Diffs.CompareRefs(ctx, &gitv1.CompareRefsRequest{
		RepositoryId: info.ID.String(), Base: headRef(dst), Head: headRef(src),
	})
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound, codes.InvalidArgument:
		httpx.Error(w, http.StatusBadRequest, "source_branch or target_branch does not exist")
		return
	case codes.FailedPrecondition:
		httpx.Error(w, http.StatusConflict, "the branches have no common history")
		return
	default:
		writeGitError(w, r, err)
		return
	}
	if cmp.GetAheadBy() == 0 {
		httpx.Error(w, http.StatusConflict, "the source branch has no commits that the target branch lacks")
		return
	}

	mr, err := h.deps.MergeRequests.CreateMergeRequest(r.Context(), repoRow(info, VisibilityPrivate), MergeRequest{
		ID:           uuid.Must(uuid.NewV7()),
		Title:        title,
		Description:  body.Description,
		AuthorID:     authsvc.UserID(r.Context()),
		SourceBranch: src,
		TargetBranch: dst,
	})
	switch {
	case errors.Is(err, ErrMergeRequestExists):
		httpx.Error(w, http.StatusConflict, "an open merge request for these branches exists")
		return
	case err != nil:
		writeUnavailable(w, r, "create merge request", err)
		return
	}
	out, err := h.newUserRefs().mergeRequest(r.Context(), mr)
	if err != nil {
		writeUnavailable(w, r, "find merge request users", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

// getMergeRequest answers GET …/merge-requests/{number}.
func (h *Handler) getMergeRequest(w http.ResponseWriter, r *http.Request) {
	if mr, ok := h.loadMergeRequest(w, r); ok {
		h.writeDetail(w, r, http.StatusOK, mr)
	}
}

type updateMergeRequestBody struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	State       *string `json:"state"`
}

// updateMergeRequest answers PATCH …/merge-requests/{number} (write):
// title, description, and state open or closed (FR-38). A merged merge
// request keeps its state.
func (h *Handler) updateMergeRequest(w http.ResponseWriter, r *http.Request) {
	var body updateMergeRequestBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	mr, ok := h.loadMergeRequest(w, r)
	if !ok {
		return
	}
	if body.Title != nil {
		t, ok := validTitle(w, *body.Title)
		if !ok {
			return
		}
		body.Title = &t
	}
	if body.State != nil && *body.State != mrOpen && *body.State != mrClosed {
		httpx.Error(w, http.StatusBadRequest, "state must be open or closed")
		return
	}
	if body.State != nil && *body.State != mr.State {
		if mr.State == mrMerged {
			httpx.Error(w, http.StatusConflict, "a merged merge request cannot be closed or reopened")
			return
		}
		next, err := h.deps.MergeRequests.SetMergeRequestState(r.Context(), mr.ID, mr.State, *body.State, authsvc.UserID(r.Context()))
		switch {
		case errors.Is(err, ErrMergeRequestExists):
			httpx.Error(w, http.StatusConflict, "another open merge request has the same branches")
			return
		case errors.Is(err, ErrMergeRequestState):
			httpx.Error(w, http.StatusConflict, "the merge request changed meanwhile; reload it")
			return
		case err != nil:
			writeUnavailable(w, r, "change merge request state", err)
			return
		}
		mr = next
	}
	if body.Title != nil || body.Description != nil {
		next, err := h.deps.MergeRequests.EditMergeRequest(r.Context(), mr.ID, body.Title, body.Description)
		if err != nil {
			writeUnavailable(w, r, "edit merge request", err)
			return
		}
		mr = next
	}
	h.writeDetail(w, r, http.StatusOK, mr)
}

// getMergeRequestDiff answers GET …/merge-requests/{number}/diff: the
// commits and changes the merge request brings. An open or closed one is
// read from its branches now; a merged one from the commits saved at the
// merge, so it survives the source branch's deletion.
func (h *Handler) getMergeRequestDiff(w http.ResponseWriter, r *http.Request) {
	mr, ok := h.loadMergeRequest(w, r)
	if !ok {
		return
	}
	base, head := headRef(mr.TargetBranch), headRef(mr.SourceBranch)
	if mr.State == mrMerged && mr.DiffBaseSHA != "" {
		base, head = mr.DiffBaseSHA, mr.SourceSHA
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Diffs.CompareRefs(ctx, &gitv1.CompareRefsRequest{
		RepositoryId: repoFrom(r.Context()).ID.String(), Base: base, Head: head,
	})
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		httpx.Error(w, http.StatusNotFound, "a branch of this merge request no longer exists")
		return
	default:
		writeGitError(w, r, err)
		return
	}
	out, err := h.toComparison(r.Context(), resp)
	if err != nil {
		writeUnavailable(w, r, "find commit authors", err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// approve answers POST …/merge-requests/{number}/approvals (write,
// FR-41): the caller approves the source's current commit. Authors cannot
// approve their own merge request.
func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	mr, ok := h.loadMergeRequest(w, r)
	if !ok {
		return
	}
	me := authsvc.UserID(r.Context())
	if mr.State != mrOpen {
		httpx.Error(w, http.StatusConflict, "only an open merge request can be approved")
		return
	}
	if me == mr.AuthorID {
		httpx.Error(w, http.StatusForbidden, "you cannot approve your own merge request")
		return
	}
	cm, missing, err := h.checkMerge(r.Context(), repoFrom(r.Context()).ID, mr)
	switch {
	case err != nil:
		writeGitError(w, r, err)
		return
	case missing:
		httpx.Error(w, http.StatusConflict, "a branch of this merge request no longer exists")
		return
	}
	if err := h.deps.MergeRequests.Approve(r.Context(), mr.ID, me, cm.GetSourceSha()); err != nil {
		writeUnavailable(w, r, "approve", err)
		return
	}
	h.writeDetail(w, r, http.StatusOK, mr)
}

// unapprove answers DELETE …/merge-requests/{number}/approvals (write):
// the caller withdraws their approval.
func (h *Handler) unapprove(w http.ResponseWriter, r *http.Request) {
	mr, ok := h.loadMergeRequest(w, r)
	if !ok {
		return
	}
	if err := h.deps.MergeRequests.Unapprove(r.Context(), mr.ID, authsvc.UserID(r.Context())); err != nil {
		writeUnavailable(w, r, "unapprove", err)
		return
	}
	h.writeDetail(w, r, http.StatusOK, mr)
}

type mergeBody struct {
	Strategy string `json:"strategy"`
	// SHA is the source commit the user saw: the merge fails when the
	// source has moved since.
	SHA string `json:"sha"`
	// Message replaces the default commit message; ignored for
	// fast_forward.
	Message string `json:"message"`
}

// mergeRefused answers 409 with a reason Dash can show (FR-43).
func mergeRefused(w http.ResponseWriter, reason, msg string) {
	httpx.JSON(w, http.StatusConflict, struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
	}{msg, reason})
}

// merge answers POST …/merge-requests/{number}/merge (write, FR-42).
//
// It checks first (CheckMerge), records the attempt (StartMerge), then asks
// git-svc to merge. If the answer is lost, the attempt stays recorded and
// the next read of the merge request finishes it (see writeDetail). git-svc
// never merges twice: a repeated call answers ALREADY_MERGED. A repeat after
// the merge request is merged answers 200 if it names the merged source
// commit, and not_open otherwise.
func (h *Handler) merge(w http.ResponseWriter, r *http.Request) {
	var body mergeBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	strategy, ok := strategies[body.Strategy]
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "strategy must be merge_commit, squash or fast_forward")
		return
	}
	if !fullSHAPattern.MatchString(body.SHA) {
		httpx.Error(w, http.StatusBadRequest, "sha must be the full SHA of the source commit")
		return
	}
	mr, ok := h.loadMergeRequest(w, r)
	if !ok {
		return
	}
	if mr.State == mrMerged && mr.SourceSHA == body.SHA {
		// The same merge again: it finished, but its answer was lost on
		// the way back. A repeat is safe, so it answers as the first did.
		h.writeDetail(w, r, http.StatusOK, mr)
		return
	}
	if mr.State != mrOpen {
		mergeRefused(w, "not_open", "only an open merge request can be merged")
		return
	}
	ctx := r.Context()
	info := repoFrom(ctx)
	me := authsvc.UserID(ctx)

	cm, missing, err := h.checkMerge(ctx, info.ID, mr)
	switch {
	case err != nil:
		writeGitError(w, r, err)
		return
	case missing:
		mergeRefused(w, "missing_branch", "a branch of this merge request no longer exists")
		return
	case cm.GetSourceSha() != body.SHA:
		mergeRefused(w, "source_moved", mergeRefusals[gitv1.MergeErrorReason_MERGE_ERROR_REASON_SOURCE_MOVED].msg)
		return
	case cm.GetStatus() == gitv1.MergeStatus_MERGE_STATUS_ALREADY_MERGED && mr.MergingSHA == body.SHA:
		// An earlier attempt merged and its answer was lost.
		h.finishMerge(w, r, mr, MergeResult{Strategy: mr.MergingStrategy, By: mr.MergingBy, SourceSHA: body.SHA})
		return
	case cm.GetStatus() != gitv1.MergeStatus_MERGE_STATUS_CLEAN:
		refusal := mergeRefusals[statusRefusal[cm.GetStatus()]]
		if refusal.reason == "" {
			refusal = mergeRefusals[gitv1.MergeErrorReason_MERGE_ERROR_REASON_CONFLICTS]
		}
		mergeRefused(w, refusal.reason, refusal.msg)
		return
	case body.Strategy == "fast_forward" && !cm.GetCanFastForward():
		refusal := mergeRefusals[gitv1.MergeErrorReason_MERGE_ERROR_REASON_FAST_FORWARD_IMPOSSIBLE]
		mergeRefused(w, refusal.reason, refusal.msg)
		return
	}

	author, committer, err := h.identities(ctx, mr, me, body.Strategy)
	if err != nil {
		writeUnavailable(w, r, "find merge identities", err)
		return
	}
	if err := h.deps.MergeRequests.StartMerge(ctx, mr.ID, body.SHA, me, body.Strategy, cm.GetMergeBaseSha()); err != nil {
		if errors.Is(err, ErrMergeRequestState) {
			mergeRefused(w, "not_open", "only an open merge request can be merged")
			return
		}
		writeUnavailable(w, r, "start merge", err)
		return
	}

	msg := body.Message
	if strings.TrimSpace(msg) == "" {
		msg = defaultMergeMessage(mr, body.Strategy)
	}
	rpcCtx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Operations.MergeBranches(rpcCtx, &gitv1.MergeBranchesRequest{
		RepositoryId:      info.ID.String(),
		SourceBranch:      mr.SourceBranch,
		TargetBranch:      mr.TargetBranch,
		Strategy:          strategy,
		ExpectedSourceSha: body.SHA,
		Message:           msg,
		Author:            author,
		Committer:         committer,
		MergerId:          me.String(),
	})
	if err == nil {
		h.finishMerge(w, r, mr, MergeResult{
			Strategy: body.Strategy, By: me, DiffBaseSHA: resp.GetOldTargetSha(),
			SourceSHA: body.SHA, MergeCommitSHA: resp.GetNewTargetSha(),
		})
		return
	}

	st := status.Convert(err)
	switch st.Code() {
	case codes.Unavailable, codes.DeadlineExceeded:
		// It may have merged: keep the attempt, so the next read can tell.
		writeGitError(w, r, err)
		return
	case codes.FailedPrecondition:
		reason := mergeErrorReason(st)
		if reason == gitv1.MergeErrorReason_MERGE_ERROR_REASON_ALREADY_MERGED {
			// A merge of this commit happened meanwhile, perhaps from
			// another tab: the merge request is merged.
			h.finishMerge(w, r, mr, MergeResult{Strategy: body.Strategy, By: me, SourceSHA: body.SHA})
			return
		}
		h.clearMerge(r, mr.ID)
		refusal, ok := mergeRefusals[reason]
		if !ok {
			refusal = struct{ reason, msg string }{"conflicts", orDefault(st.Message(), "the merge is not possible")}
		}
		mergeRefused(w, refusal.reason, refusal.msg)
	case codes.Aborted:
		h.clearMerge(r, mr.ID)
		mergeRefused(w, "target_moved", "the target branch kept moving; try again")
	case codes.NotFound:
		h.clearMerge(r, mr.ID)
		mergeRefused(w, "missing_branch", "a branch of this merge request no longer exists")
	default:
		h.clearMerge(r, mr.ID)
		writeGitError(w, r, err)
	}
}

// finishMerge records the merge and answers with the merged request. If
// the save fails, the attempt stays recorded and the next read finishes it.
func (h *Handler) finishMerge(w http.ResponseWriter, r *http.Request, mr MergeRequest, res MergeResult) {
	done, err := h.deps.MergeRequests.FinishMerge(r.Context(), mr.ID, res)
	if err != nil {
		writeUnavailable(w, r, "record merge", err)
		return
	}
	h.writeDetail(w, r, http.StatusOK, done)
}

func (h *Handler) clearMerge(r *http.Request, id uuid.UUID) {
	if err := h.deps.MergeRequests.ClearMerge(r.Context(), id); err != nil {
		logFault(r, "clear merge attempt", err)
	}
}

func mergeErrorReason(st *status.Status) gitv1.MergeErrorReason {
	for _, d := range st.Details() {
		if me, ok := d.(*gitv1.MergeError); ok {
			return me.GetReason()
		}
	}
	return gitv1.MergeErrorReason_MERGE_ERROR_REASON_UNSPECIFIED
}

// identities are the author and committer of a merge or squash commit:
// the merging user, except that a squash keeps the merge request's author
// as author. auth-svc has no display names, so the username is the name.
func (h *Handler) identities(ctx context.Context, mr MergeRequest, me uuid.UUID, strategy string) (author, committer *gitv1.CommitIdentity, err error) {
	if strategy == "fast_forward" {
		return nil, nil, nil
	}
	merger, err := h.deps.Users.FindByID(ctx, me)
	if err != nil {
		return nil, nil, err
	}
	committer = &gitv1.CommitIdentity{Name: merger.Username, Email: merger.Email}
	if strategy != "squash" || mr.AuthorID == me {
		return committer, nil, nil
	}
	owner, err := h.deps.Users.FindByID(ctx, mr.AuthorID)
	switch {
	case errors.Is(err, authsvc.ErrNotFound):
		return committer, nil, nil
	case err != nil:
		return nil, nil, err
	}
	return &gitv1.CommitIdentity{Name: owner.Username, Email: owner.Email}, committer, nil
}

func defaultMergeMessage(mr MergeRequest, strategy string) string {
	ref := "!" + strconv.Itoa(mr.Number)
	if strategy == "squash" {
		msg := mr.Title + " (" + ref + ")"
		if d := strings.TrimSpace(mr.Description); d != "" {
			msg += "\n\n" + d
		}
		return msg
	}
	return "Merge branch '" + mr.SourceBranch + "' into '" + mr.TargetBranch + "'\n\n" + mr.Title + "\n\nMerge request " + ref
}
