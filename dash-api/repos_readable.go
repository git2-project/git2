package dashapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// readableTokenPrefix marks dash-api's own page tokens, so a git-svc token
// sent to another owner's list is refused instead of misread.
const readableTokenPrefix = "r1."

// maxLowerNameLen bounds the name a page token may carry; git-svc's names
// are far shorter.
const maxLowerNameLen = 255

// gitLookups is how many GetRepository calls one page makes at once.
const gitLookups = 8

// readableToken is the cursor of another owner's list: the lower-cased name
// of the last repository of the page. The caller could read that repository,
// so the token tells them nothing new; a forged one only moves the start,
// since every row still passes the access rule.
type readableToken struct {
	After string `json:"a"`
}

func encodeReadableToken(after string) string {
	b, _ := json.Marshal(readableToken{After: after})
	return readableTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeReadableToken(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	rest, ok := strings.CutPrefix(s, readableTokenPrefix)
	if !ok {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	var t readableToken
	if err != nil || json.Unmarshal(b, &t) != nil || t.After == "" || len(t.After) > maxLowerNameLen {
		return "", false
	}
	return t.After, true
}

// listReadable answers GET /repos?owner=… for an owner other than the
// caller: the owner's repositories the caller can read, from dash_api, with
// the access rule in the query (RepoStore.ListReadable). git-svc fills in
// each repository. A row git-svc does not know, or knows under another
// owner, is left out of the page and logged, so a page may be shorter than
// page_size while next_page_token is still set. The row and its grants
// stay: a leftover row is harmless (see forgetRepository), and a wrong
// NOT_FOUND from git-svc must not cost the repository its grants.
func (h *Handler) listReadable(w http.ResponseWriter, r *http.Request, me, owner authsvc.User, size int32) {
	after, ok := decodeReadableToken(r.URL.Query().Get("page_token"))
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "page_token is invalid")
		return
	}
	teams, err := teamIDs(r.Context(), h.deps.Teams, me.ID)
	if err != nil {
		writeUnavailable(w, r, "list repositories", err)
		return
	}
	rows, err := h.deps.Store.ListReadable(r.Context(), ReadableQuery{
		OwnerID: owner.ID, UserID: me.ID, TeamIDs: teams, After: after, Limit: int(size) + 1,
	})
	if err != nil {
		writeUnavailable(w, r, "list repositories", err)
		return
	}
	page := repositoryPageJSON{Repositories: []repositoryJSON{}}
	if len(rows) > int(size) {
		rows = rows[:size]
		page.NextPageToken = encodeReadableToken(rows[len(rows)-1].LowerName)
	}

	repos, err := h.getRepositories(r, rows)
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	for i, repo := range repos {
		if repo == nil {
			slog.WarnContext(r.Context(), "list repositories: git-svc does not know a dash_api row under this owner; skipped",
				"repo_id", rows[i].ID, "owner_id", rows[i].OwnerID)
			continue
		}
		ra := RepoAccess{Visibility: rows[i].Visibility, Grant: rows[i].Grant}
		page.Repositories = append(page.Repositories, toRepository(repo, userOwner(owner), h.deps.ExternalURL, ra.Visibility, CapByScopes(r.Context(), ra.Level())))
	}
	httpx.JSON(w, http.StatusOK, page)
}

// getRepositories asks git-svc for each row's repository, a few at a time,
// in the rows' order. A repository git-svc does not know is nil; any other
// error stops the page.
func (h *Handler) getRepositories(r *http.Request, rows []ReadableRow) ([]*gitv1.Repository, error) {
	ctx, cancel := rpcContext(r)
	defer cancel()
	repos := make([]*gitv1.Repository, len(rows))
	errs := make([]error, len(rows))
	sem := make(chan struct{}, gitLookups)
	var wg sync.WaitGroup
	for i, row := range rows {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			repos[i], errs[i] = h.lookupRepository(ctx, row)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return repos, nil
}

func (h *Handler) lookupRepository(ctx context.Context, row ReadableRow) (*gitv1.Repository, error) {
	resp, err := h.deps.Repos.GetRepository(ctx, &gitv1.GetRepositoryRequest{Id: row.ID.String()})
	switch status.Code(err) {
	case codes.OK:
		// git-svc is the source of truth for the owner too.
		if resp.GetRepository().GetOwnerId() != row.OwnerID.String() {
			return nil, nil
		}
		return resp.GetRepository(), nil
	case codes.NotFound:
		return nil, nil
	default:
		return nil, err
	}
}
