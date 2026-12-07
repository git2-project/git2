package dashapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// --- ci-svc SecretService fake, served over the harness's bufconn ---

type fakeSecrets struct {
	civ1.UnimplementedSecretServiceServer
	mu sync.Mutex
	// values by scope ID, then name.
	values map[string]map[string]string
	meta   map[string]map[string]*civ1.Secret
	// err, when set, is the answer to every call.
	err error
	// lastList is the last ListSecrets request.
	lastList *civ1.ListSecretsRequest
}

func newFakeSecrets() *fakeSecrets {
	return &fakeSecrets{values: map[string]map[string]string{}, meta: map[string]map[string]*civ1.Secret{}}
}

var secretTime = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func (f *fakeSecrets) SetSecret(_ context.Context, req *civ1.SetSecretRequest) (*civ1.SetSecretResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if req.GetScope() != civ1.SecretScope_SECRET_SCOPE_REPOSITORY {
		return nil, status.Error(codes.InvalidArgument, "scope: want repository")
	}
	if strings.HasPrefix(req.GetName(), "CI_") {
		return nil, status.Error(codes.InvalidArgument, `name: names starting with "CI_" or "GIT2_" are reserved for git2`)
	}
	if req.GetValue() == "" {
		return nil, status.Error(codes.InvalidArgument, "value: must not be empty")
	}
	id := req.GetScopeId()
	if f.values[id] == nil {
		f.values[id], f.meta[id] = map[string]string{}, map[string]*civ1.Secret{}
	}
	s, exists := f.meta[id][req.GetName()]
	if !exists {
		s = &civ1.Secret{Scope: req.GetScope(), ScopeId: id, Name: req.GetName(), CreatedAt: timestamppb.New(secretTime)}
		f.meta[id][req.GetName()] = s
	}
	s.UpdatedAt = timestamppb.New(secretTime.Add(time.Duration(len(f.values[id])) * time.Minute))
	f.values[id][req.GetName()] = req.GetValue()
	return &civ1.SetSecretResponse{Secret: s, Created: !exists}, nil
}

func (f *fakeSecrets) ListSecrets(_ context.Context, req *civ1.ListSecretsRequest) (*civ1.ListSecretsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastList = req
	if f.err != nil {
		return nil, f.err
	}
	var out []*civ1.Secret
	for _, s := range f.meta[req.GetScopeId()] {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GetName() < out[j].GetName() })
	return &civ1.ListSecretsResponse{Secrets: out, NextPageToken: req.GetPageToken() + "next"}, nil
}

func (f *fakeSecrets) DeleteSecret(_ context.Context, req *civ1.DeleteSecretRequest) (*civ1.DeleteSecretResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if _, ok := f.meta[req.GetScopeId()][req.GetName()]; !ok {
		return nil, status.Error(codes.NotFound, "no such secret")
	}
	delete(f.meta[req.GetScopeId()], req.GetName())
	delete(f.values[req.GetScopeId()], req.GetName())
	return &civ1.DeleteSecretResponse{}, nil
}

func (f *fakeSecrets) value(scopeID uuid.UUID, name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[scopeID.String()][name]
	return v, ok
}

// --- tests ---

func TestSecretsLifecycle(t *testing.T) {
	h := newHarness(t)

	rec := h.do(http.MethodPut, repoPath("/ci/secrets/DEPLOY_TOKEN"), h.adaToken, `{"value":"s3cr3t\nline 2"}`)
	wantStatus(t, rec, http.StatusCreated)
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"name": "DEPLOY_TOKEN", "created_at": "2026-12-07T12:00:00Z", "updated_at": "2026-12-07T12:00:00Z"}
	if !jsonEqual(got, want) {
		t.Fatalf("created = %v, want %v (and never a value)", got, want)
	}
	if v, _ := h.secrets.value(h.repoID, "DEPLOY_TOKEN"); v != "s3cr3t\nline 2" {
		t.Fatalf("ci-svc got value %q", v)
	}

	// The same name again replaces the value.
	wantStatus(t, h.do(http.MethodPut, repoPath("/ci/secrets/DEPLOY_TOKEN"), h.adaToken, `{"value":"new"}`), http.StatusOK)
	if v, _ := h.secrets.value(h.repoID, "DEPLOY_TOKEN"); v != "new" {
		t.Fatalf("replaced value = %q", v)
	}
	wantStatus(t, h.do(http.MethodPut, repoPath("/ci/secrets/API_KEY"), h.adaToken, `{"value":"k"}`), http.StatusCreated)

	rec = h.get(repoPath("/ci/secrets?page_size=10&page_token=p1"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "value") || strings.Contains(rec.Body.String(), "new") {
		t.Fatalf("list leaks a value: %s", rec.Body.String())
	}
	var page struct {
		Secrets []struct {
			Name string `json:"name"`
		} `json:"secrets"`
		NextPageToken string `json:"next_page_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Secrets) != 2 || page.Secrets[0].Name != "API_KEY" || page.Secrets[1].Name != "DEPLOY_TOKEN" || page.NextPageToken != "p1next" {
		t.Fatalf("list = %s", rec.Body.String())
	}
	if l := h.secrets.lastList; l.GetScope() != civ1.SecretScope_SECRET_SCOPE_REPOSITORY || l.GetScopeId() != h.repoID.String() || l.GetPageSize() != 10 {
		t.Fatalf("ListSecrets(%v)", l)
	}

	wantStatus(t, h.do(http.MethodDelete, repoPath("/ci/secrets/API_KEY"), h.adaToken, ""), http.StatusNoContent)
	if _, ok := h.secrets.value(h.repoID, "API_KEY"); ok {
		t.Fatal("API_KEY still in ci-svc")
	}
	wantError(t, h.do(http.MethodDelete, repoPath("/ci/secrets/API_KEY"), h.adaToken, ""), http.StatusNotFound, msgSecretNotFound)
}

func TestSecretsInput(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		name, path, body, msg string
	}{
		{"missing value", "/ci/secrets/TOKEN", `{}`, msgSecretValue},
		{"unknown field", "/ci/secrets/TOKEN", `{"value":"x","scope":"instance"}`, "invalid request body"},
		{"not JSON", "/ci/secrets/TOKEN", `value=x`, "invalid request body"},
		// ci-svc's own rules and messages reach the caller as they are.
		{"empty value", "/ci/secrets/TOKEN", `{"value":""}`, "value: must not be empty"},
		{"reserved name", "/ci/secrets/CI_TOKEN", `{"value":"x"}`, `name: names starting with "CI_" or "GIT2_" are reserved for git2`},
		{"oversized name", "/ci/secrets/" + strings.Repeat("A", 256), `{"value":"x"}`, "name: at most 100 characters"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, h.do(http.MethodPut, repoPath(c.path), h.adaToken, c.body), http.StatusBadRequest, c.msg)
		})
	}
	wantStatus(t, h.get(repoPath("/ci/secrets?page_size=0"), h.adaToken), http.StatusBadRequest)
}

// Secrets are repository settings: maintain for reading the names too.
func TestSecretsNeedMaintain(t *testing.T) {
	for _, level := range []Level{LevelRead, LevelWrite} {
		h := newHarness(t, withAccess(levelFunc(func(uuid.UUID, uuid.UUID, uuid.UUID) (Level, error) { return level, nil })))
		wantStatus(t, h.get(repoPath("/ci/secrets"), h.bobToken), http.StatusForbidden)
		wantStatus(t, h.do(http.MethodPut, repoPath("/ci/secrets/TOKEN"), h.bobToken, `{"value":"x"}`), http.StatusForbidden)
		wantStatus(t, h.do(http.MethodDelete, repoPath("/ci/secrets/TOKEN"), h.bobToken, ""), http.StatusForbidden)
		if _, ok := h.secrets.value(h.repoID, "TOKEN"); ok {
			t.Fatalf("a %v user set a secret", level)
		}
	}

	h := newHarness(t, withAccess(levelFunc(func(uuid.UUID, uuid.UUID, uuid.UUID) (Level, error) { return LevelMaintain, nil })))
	wantStatus(t, h.do(http.MethodPut, repoPath("/ci/secrets/TOKEN"), h.bobToken, `{"value":"x"}`), http.StatusCreated)

	// Someone who cannot read the repository learns nothing about it.
	h = newHarness(t)
	wantError(t, h.get(repoPath("/ci/secrets"), h.bobToken), http.StatusNotFound, msgRepoNotFound)
	wantStatus(t, h.get(repoPath("/ci/secrets"), ""), http.StatusUnauthorized)
}

func TestSecretsWithoutCI(t *testing.T) {
	h := newHarness(t, withoutCI())
	wantError(t, h.get(repoPath("/ci/secrets"), h.adaToken), http.StatusServiceUnavailable, msgCIOff)
	wantError(t, h.do(http.MethodPut, repoPath("/ci/secrets/TOKEN"), h.adaToken, `{"value":"x"}`), http.StatusServiceUnavailable, msgCIOff)
	wantError(t, h.get("/api/repos/ada/nope/ci/secrets", h.adaToken), http.StatusNotFound, msgRepoNotFound)
}

// A ci-svc fault is a 503, never a 401.
func TestSecretsCIFault(t *testing.T) {
	h := newHarness(t)
	h.secrets.err = status.Error(codes.Unavailable, "connection refused")
	wantStatus(t, h.get(repoPath("/ci/secrets"), h.adaToken), http.StatusServiceUnavailable)
	wantStatus(t, h.do(http.MethodPut, repoPath("/ci/secrets/TOKEN"), h.adaToken, `{"value":"x"}`), http.StatusServiceUnavailable)
	wantStatus(t, h.do(http.MethodDelete, repoPath("/ci/secrets/TOKEN"), h.adaToken, ""), http.StatusServiceUnavailable)
}
