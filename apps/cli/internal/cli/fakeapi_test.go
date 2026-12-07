package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/credentials"
)

const (
	tenantID = "8bc90df0-1d16-46a3-8beb-60d76eb45ec7"
	userID   = "7359953b-97d8-41fd-a0c6-9b02f9b47229"
	agentID  = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"
	password = "correct-horse-battery"
	session  = "session-secret-token"
)

func tokenN(n int) string { return "mma_" + strings.Repeat(string(rune('A'+n)), 43) }

// fakeAPI implements just enough of the Mindmesh API for CLI tests.
type fakeAPI struct {
	mu        sync.Mutex
	t         *testing.T
	agents    map[string]api.Agent
	issued    int
	logins    int
	logouts   int
	revoked   []string
	failAgent bool
}

func newFakeAPI(t *testing.T) (*fakeAPI, *httptest.Server) {
	f := &fakeAPI{t: t, agents: map[string]api.Agent{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(api.ErrorResponse{Error: api.ErrorDetail{Code: code, Message: code}})
	}
	if r.URL.Path == "/v1/auth/login" {
		var in api.LoginRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Password != password || in.TenantSlug != "acme" {
			fail(401, api.CodeInvalidCredentials)
			return
		}
		f.logins++
		s := testSession()
		_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: session, User: s.User, Tenant: s.Tenant, ExpiresAt: s.ExpiresAt})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+session {
		fail(401, api.CodeUnauthenticated)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/logout":
		f.logouts++
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/agents":
		if f.failAgent {
			fail(409, api.CodeAgentLimitReached)
			return
		}
		var in api.CreateAgentRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		created := time.Now().UTC().Truncate(time.Second)
		agent := api.Agent{ID: agentID, TenantID: tenantID, OwnerID: userID, Name: in.Name,
			Scopes: in.Scopes, CreatedAt: created, ExpiresAt: created.Add(90 * 24 * time.Hour)}
		f.agents[agentID] = agent
		f.issued++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(api.AgentCredential{Agent: agent, Token: tokenN(f.issued)})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/agents":
		items := []api.Agent{}
		for _, a := range f.agents {
			items = append(items, a)
		}
		_ = json.NewEncoder(w).Encode(api.AgentList{Items: items})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/agents/"+agentID+"/credential":
		agent, ok := f.agents[agentID]
		if !ok {
			fail(404, api.CodeNotFound)
			return
		}
		f.issued++
		_ = json.NewEncoder(w).Encode(api.AgentCredential{Agent: agent, Token: tokenN(f.issued)})
	case r.Method == http.MethodDelete && r.URL.Path == "/v1/agents/"+agentID:
		if _, ok := f.agents[agentID]; !ok {
			fail(404, api.CodeNotFound)
			return
		}
		delete(f.agents, agentID)
		f.revoked = append(f.revoked, agentID)
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(404, api.CodeNotFound)
	}
}

func testSession() api.Session {
	return api.Session{
		User:      api.User{ID: userID, TenantID: tenantID, Name: "Iago", Email: "iago@acme.example", Role: "admin"},
		Tenant:    api.Tenant{ID: tenantID, Name: "Acme", Slug: "acme"},
		ExpiresAt: time.Now().Add(24 * time.Hour).UTC(),
	}
}

type harness struct {
	env            Env
	stdout, stderr *bytes.Buffer
	store          credentials.Store
	prompts        int
}

func newHarness(t *testing.T, typed string) *harness {
	h := &harness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
		store: credentials.Store{Root: filepath.Join(t.TempDir(), "credentials")}}
	h.env = Env{
		Stdin: strings.NewReader(""), Stdout: h.stdout, Stderr: h.stderr,
		Password:   func(string) (string, error) { h.prompts++; return typed, nil },
		Store:      func() (credentials.Store, error) { return h.store, nil },
		Getenv:     func(string) string { return "" },
		Executable: func() (string, error) { return "/usr/local/bin/mindmesh", nil },
		Now:        time.Now,
	}
	return h
}

func (h *harness) run(args ...string) (int, string) {
	code := Main(context.Background(), args, h.env)
	return code, h.stdout.String() + h.stderr.String()
}
