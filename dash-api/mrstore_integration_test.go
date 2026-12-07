package dashapi

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// The Postgres MRStore against the rules memMRStore follows (migration 014).

func (f *pgFixture) createMR(row RepoRow, source, target string) MergeRequest {
	f.t.Helper()
	mr, err := f.store.CreateMergeRequest(f.t.Context(), row, MergeRequest{
		ID: uuid.Must(uuid.NewV7()), Title: "Add " + source, AuthorID: f.owner, SourceBranch: source, TargetBranch: target,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return mr
}

func TestPostgresMergeRequests(t *testing.T) {
	f := newPGFixture(t)
	ctx := t.Context()
	// No row yet: creating the first merge request writes it, private.
	row := RepoRow{ID: uuid.Must(uuid.NewV7()), OwnerID: f.owner, LowerName: "billing", Visibility: VisibilityInternal}

	a := f.createMR(row, "a", "main")
	if a.Number != 1 || a.State != mrOpen || a.RepoID != row.ID || a.CreatedAt.IsZero() || a.MergedAt != nil {
		t.Fatalf("created %+v", a)
	}
	vis, err := f.store.Visibilities(ctx, []uuid.UUID{row.ID})
	if err != nil || vis[row.ID] != VisibilityPrivate {
		t.Fatalf("repository row: %v, %v", vis, err)
	}
	b := f.createMR(row, "b", "main")
	if b.Number != 2 {
		t.Fatalf("second number = %d", b.Number)
	}

	// One open merge request per pair; a refused one uses no number.
	_, err = f.store.CreateMergeRequest(ctx, row, MergeRequest{
		ID: uuid.Must(uuid.NewV7()), Title: "again", AuthorID: f.owner, SourceBranch: "a", TargetBranch: "main",
	})
	if !errors.Is(err, ErrMergeRequestExists) {
		t.Fatalf("duplicate pair: %v", err)
	}
	if c := f.createMR(row, "c", "main"); c.Number != 3 {
		t.Fatalf("number after a refusal = %d, want 3", c.Number)
	}

	got, err := f.store.GetMergeRequest(ctx, row.ID, 2)
	if err != nil || got.ID != b.ID {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if _, err := f.store.GetMergeRequest(ctx, row.ID, 9); !errors.Is(err, ErrMergeRequestNotFound) {
		t.Fatalf("get missing: %v", err)
	}

	// Close b, then list.
	closed, err := f.store.SetMergeRequestState(ctx, b.ID, mrOpen, mrClosed, f.owner)
	if err != nil || closed.State != mrClosed || closed.ClosedBy != f.owner || closed.ClosedAt == nil {
		t.Fatalf("close: %+v, %v", closed, err)
	}
	if _, err := f.store.SetMergeRequestState(ctx, b.ID, mrOpen, mrClosed, f.owner); !errors.Is(err, ErrMergeRequestState) {
		t.Fatalf("close twice: %v", err)
	}
	numbers := func(state string, before, limit int) []int {
		t.Helper()
		list, err := f.store.ListMergeRequests(ctx, row.ID, state, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, mr := range list {
			out = append(out, mr.Number)
		}
		return out
	}
	for _, tc := range []struct {
		state         string
		before, limit int
		want          []int
	}{
		{"", 0, 10, []int{3, 2, 1}},
		{mrOpen, 0, 10, []int{3, 1}},
		{mrClosed, 0, 10, []int{2}},
		{"", 0, 2, []int{3, 2}},
		{"", 2, 10, []int{1}},
		{mrMerged, 0, 10, nil},
	} {
		if got := numbers(tc.state, tc.before, tc.limit); !slices.Equal(got, tc.want) {
			t.Errorf("list(%q, %d, %d) = %v, want %v", tc.state, tc.before, tc.limit, got, tc.want)
		}
	}

	// Reopening is refused while another open one has the same branches.
	f.createMR(row, "b", "main")
	if _, err := f.store.SetMergeRequestState(ctx, b.ID, mrClosed, mrOpen, f.owner); !errors.Is(err, ErrMergeRequestExists) {
		t.Fatalf("reopen a duplicate: %v", err)
	}

	title, desc := "Add a, v2", "Now with tests."
	edited, err := f.store.EditMergeRequest(ctx, a.ID, &title, nil)
	if err != nil || edited.Title != title || edited.Description != "" {
		t.Fatalf("edit title: %+v, %v", edited, err)
	}
	if edited, err = f.store.EditMergeRequest(ctx, a.ID, nil, &desc); err != nil || edited.Title != title || edited.Description != desc {
		t.Fatalf("edit description: %+v, %v", edited, err)
	}
}

func TestPostgresMergeRequestMerge(t *testing.T) {
	f := newPGFixture(t)
	ctx := t.Context()
	row := RepoRow{ID: f.repo("billing", VisibilityPrivate), OwnerID: f.owner, LowerName: "billing"}
	mr := f.createMR(row, "feature", "main")
	merger := uuid.Must(uuid.NewV7())

	if err := f.store.StartMerge(ctx, mr.ID, sha1, merger, "squash", baseSHA); err != nil {
		t.Fatal(err)
	}
	got, _ := f.store.GetMergeRequest(ctx, row.ID, 1)
	if got.MergingSHA != sha1 || got.MergingBy != merger || got.MergingStrategy != "squash" || got.DiffBaseSHA != baseSHA {
		t.Fatalf("attempt: %+v", got)
	}
	if err := f.store.ClearMerge(ctx, mr.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.store.GetMergeRequest(ctx, row.ID, 1); got.MergingSHA != "" || got.MergingBy != uuid.Nil || got.MergingStrategy != "" {
		t.Fatalf("cleared: %+v", got)
	}

	// An empty diff base keeps the one StartMerge stored.
	if err := f.store.StartMerge(ctx, mr.ID, sha1, merger, "squash", baseSHA); err != nil {
		t.Fatal(err)
	}
	done, err := f.store.FinishMerge(ctx, mr.ID, MergeResult{Strategy: "squash", By: merger, SourceSHA: sha1})
	if err != nil || done.State != mrMerged || done.MergedBy != merger || done.MergedAt == nil || done.DiffBaseSHA != baseSHA ||
		done.SourceSHA != sha1 || done.MergeCommitSHA != "" || done.MergingSHA != "" {
		t.Fatalf("finish: %+v, %v", done, err)
	}

	// Finishing again changes nothing; starting or closing is refused.
	again, err := f.store.FinishMerge(ctx, mr.ID, MergeResult{Strategy: "merge_commit", By: f.owner, DiffBaseSHA: sha2, SourceSHA: sha2})
	if err != nil || again.MergeStrategy != "squash" || again.SourceSHA != sha1 || !again.MergedAt.Equal(*done.MergedAt) {
		t.Fatalf("finish twice: %+v, %v", again, err)
	}
	if err := f.store.StartMerge(ctx, mr.ID, sha1, merger, "squash", baseSHA); !errors.Is(err, ErrMergeRequestState) {
		t.Fatalf("start on merged: %v", err)
	}
	if _, err := f.store.SetMergeRequestState(ctx, mr.ID, mrOpen, mrClosed, f.owner); !errors.Is(err, ErrMergeRequestState) {
		t.Fatalf("close merged: %v", err)
	}

	// A merge with a result commit and its own diff base.
	other := f.createMR(row, "fix", "main")
	done, err = f.store.FinishMerge(ctx, other.ID, MergeResult{
		Strategy: "merge_commit", By: merger, DiffBaseSHA: sha2, SourceSHA: sha1, MergeCommitSHA: mergeSHA,
	})
	if err != nil || done.DiffBaseSHA != sha2 || done.MergeCommitSHA != mergeSHA {
		t.Fatalf("finish with a commit: %+v, %v", done, err)
	}

	// The schema keeps a merged row whole.
	if _, err := f.db.Exec(ctx, `UPDATE dash_api.merge_requests SET merged_at = NULL WHERE id = $1`, other.ID); err == nil {
		t.Fatal("a merged merge request without merged_at was stored")
	}
}

func TestPostgresApprovals(t *testing.T) {
	f := newPGFixture(t)
	ctx := t.Context()
	row := RepoRow{ID: f.repo("billing", VisibilityPrivate), OwnerID: f.owner, LowerName: "billing"}
	mr := f.createMR(row, "feature", "main")
	bob, cem := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())

	list := func() []Approval {
		t.Helper()
		out, err := f.store.ListApprovals(ctx, mr.ID)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("approvals = %+v", got)
	}
	for _, a := range []struct {
		user uuid.UUID
		sha  string
	}{{bob, sha1}, {cem, sha1}, {bob, sha2}} {
		if err := f.store.Approve(ctx, mr.ID, a.user, a.sha); err != nil {
			t.Fatal(err)
		}
	}
	got := list()
	if len(got) != 2 || got[0].UserID != cem || got[1].UserID != bob || got[1].SHA != sha2 {
		t.Fatalf("approvals = %+v", got)
	}
	if err := f.store.Unapprove(ctx, mr.ID, bob); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Unapprove(ctx, mr.ID, bob); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 1 || got[0].UserID != cem {
		t.Fatalf("after withdrawing = %+v", got)
	}

	// Deleting the repository row takes its merge requests and approvals.
	if err := f.store.DeleteRepository(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetMergeRequest(ctx, row.ID, 1); !errors.Is(err, ErrMergeRequestNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("approvals after delete = %+v", got)
	}
}
