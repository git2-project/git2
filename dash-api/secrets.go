package dashapi

import (
	"net/http"
	"time"

	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A repository's CI secrets (FR-62) live in ci-svc's SecretService (ci.v1,
// SECRET_SCOPE_REPOSITORY), keyed by the repository's ID. ci-svc checks no
// permissions, so these routes need maintain, like the repository's other
// settings. Values are write-only: ci-svc never returns one, and neither
// does dash-api. ci-svc checks names and values; its INVALID_ARGUMENT
// messages name the field and the rule and are safe to show.

const (
	msgSecretNotFound = "secret not found"
	msgSecretValue    = "value is required"

	// maxSecretNameLen bounds {name} before it reaches ci-svc, which allows
	// 100 characters and says so itself.
	maxSecretNameLen = 255
)

type secretJSON struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type secretPage struct {
	Secrets       []secretJSON `json:"secrets"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

type putSecretRequest struct {
	// A pointer, so that a missing value and an empty one get their own
	// answers: dash-api's for the first, ci-svc's for the second.
	Value *string `json:"value"`
}

func toSecretJSON(s *civ1.Secret) secretJSON {
	return secretJSON{Name: s.GetName(), CreatedAt: s.GetCreatedAt().AsTime(), UpdatedAt: s.GetUpdatedAt().AsTime()}
}

// requireSecrets answers 503 when the instance has no ci-svc.
func (h *Handler) requireSecrets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.deps.Secrets == nil {
			httpx.Error(w, http.StatusServiceUnavailable, msgCIOff)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listSecrets answers GET …/ci/secrets: names and dates, sorted by name.
func (h *Handler) listSecrets(w http.ResponseWriter, r *http.Request) {
	size, ok := pageSize(w, r)
	if !ok {
		return
	}
	token, ok := queryParam(w, r, "page_token", maxPageTokenLen)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Secrets.ListSecrets(ctx, &civ1.ListSecretsRequest{
		Scope:     civ1.SecretScope_SECRET_SCOPE_REPOSITORY,
		ScopeId:   repoFrom(r.Context()).ID.String(),
		PageSize:  size,
		PageToken: token,
	})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	page := secretPage{Secrets: make([]secretJSON, 0, len(resp.GetSecrets())), NextPageToken: resp.GetNextPageToken()}
	for _, s := range resp.GetSecrets() {
		page.Secrets = append(page.Secrets, toSecretJSON(s))
	}
	httpx.JSON(w, http.StatusOK, page)
}

// putSecret answers PUT …/ci/secrets/{name}: 201 when the secret is new,
// 200 when its value was replaced. Jobs that start afterwards get the new
// value; running ones keep theirs.
func (h *Handler) putSecret(w http.ResponseWriter, r *http.Request) {
	name, ok := secretName(w, r)
	if !ok {
		return
	}
	var body putSecretRequest
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Value == nil {
		httpx.Error(w, http.StatusBadRequest, msgSecretValue)
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Secrets.SetSecret(ctx, &civ1.SetSecretRequest{
		Scope:   civ1.SecretScope_SECRET_SCOPE_REPOSITORY,
		ScopeId: repoFrom(r.Context()).ID.String(),
		Name:    name,
		Value:   *body.Value,
	})
	if err != nil {
		writeCIError(w, r, err)
		return
	}
	code := http.StatusOK
	if resp.GetCreated() {
		code = http.StatusCreated
	}
	httpx.JSON(w, code, toSecretJSON(resp.GetSecret()))
}

// deleteSecret answers DELETE …/ci/secrets/{name}.
func (h *Handler) deleteSecret(w http.ResponseWriter, r *http.Request) {
	name, ok := secretName(w, r)
	if !ok {
		return
	}
	ctx, cancel := rpcContext(r)
	defer cancel()
	_, err := h.deps.Secrets.DeleteSecret(ctx, &civ1.DeleteSecretRequest{
		Scope:   civ1.SecretScope_SECRET_SCOPE_REPOSITORY,
		ScopeId: repoFrom(r.Context()).ID.String(),
		Name:    name,
	})
	switch {
	case status.Code(err) == codes.NotFound:
		httpx.Error(w, http.StatusNotFound, msgSecretNotFound)
	case err != nil:
		writeCIError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// secretName reads {name}, or answers 400 and returns false. ci-svc checks
// the rules (A-Z, 0-9 and _, not CI_ or GIT2_); this only stops oversized
// input.
func secretName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := chi.URLParam(r, "name")
	if len(name) > maxSecretNameLen {
		httpx.Error(w, http.StatusBadRequest, "name: at most 100 characters")
		return "", false
	}
	return name, true
}
