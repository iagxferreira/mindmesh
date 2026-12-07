package httpapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

const agentID = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"

// agentStore knows one agent, owned by the empty owner of the fake session.
type agentStore struct {
	err    error
	writes int
}

func (a *agentStore) CreateAgent(_ context.Context, n usecase.NewAgent, _ int) (usecase.Agent, error) {
	a.writes++
	return usecase.Agent{ID: agentID, Name: n.Name, Scopes: n.Scopes, CreatedAt: n.CreatedAt, ExpiresAt: n.ExpiresAt}, a.err
}
func (a *agentStore) ListAgents(context.Context, string, string) ([]usecase.Agent, error) {
	return nil, a.err
}
func (a *agentStore) RotateAgent(_ context.Context, _, _, id string, _ []byte, expires time.Time) (usecase.Agent, error) {
	if id != agentID {
		return usecase.Agent{}, usecase.ErrNotFound
	}
	return usecase.Agent{ID: id, Scopes: []string{"knowledge:read"}, CreatedAt: clock(), ExpiresAt: expires}, a.err
}
func (a *agentStore) DeleteAgent(_ context.Context, _, _, id string) error {
	if id != agentID {
		return usecase.ErrNotFound
	}
	a.writes++
	return a.err
}

func agentConfig(t *testing.T, store *agentStore) Config {
	t.Helper()
	config := sessionConfig(t, &sessions{})
	config.Agents = Agents{
		Create: &usecase.CreateAgent{Sessions: config.Session, Agents: store, Tokens: security.AgentTokens{}, Now: clock},
		List:   &usecase.ListAgents{Sessions: config.Session, Agents: store},
		Rotate: &usecase.RotateAgentCredential{Sessions: config.Session, Agents: store, Tokens: security.AgentTokens{}, Now: clock},
		Revoke: &usecase.RevokeAgent{Sessions: config.Session, Agents: store},
	}
	return config
}

const createBody = `{"name":"Coder","scopes":["requests:read","knowledge:read"]}`

func TestAgentEndpoints(t *testing.T) {
	store := &agentStore{}
	h := New(agentConfig(t, store))
	session, _, _ := security.Tokens{}.NewToken()
	auth := []string{"Authorization", "Bearer " + session}

	w := call(h, "POST", "/v1/agents", createBody, auth...)
	prefix := `{"agent":{"id":"` + agentID + `","tenantId":"","ownerId":"","name":"Coder","scopes":["knowledge:read","requests:read"],` +
		`"createdAt":"2026-12-07T12:00:00Z","expiresAt":"2027-03-07T12:00:00Z","lastUsedAt":null},"token":"mma_`
	if w.Code != 201 || !strings.HasPrefix(w.Body.String(), prefix) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(h, "GET", "/v1/agents", "", auth...); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(h, "POST", "/v1/agents/"+agentID+"/credential", "", auth...); w.Code != 200 || !strings.Contains(w.Body.String(), `"token":"mma_`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(h, "DELETE", "/v1/agents/"+agentID, "", auth...); w.Code != 204 || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body)
	}
	// Foreign, unknown, and malformed IDs are indistinguishable.
	for _, id := range []string{"00000000-0000-0000-0000-000000000001", "nope", "%27%20OR%201%3D1"} {
		for _, w := range []string{"credential", ""} {
			method, path := "DELETE", "/v1/agents/"+id
			if w != "" {
				method, path = "POST", path+"/"+w
			}
			response := call(h, method, path, "", auth...)
			expectError(t, response, 404, api.CodeNotFound)
			if strings.TrimSpace(response.Body.String()) != `{"error":{"code":"NOT_FOUND","message":"Not found."}}` {
				t.Fatal(response.Body)
			}
		}
	}

	writes := store.writes
	for _, body := range []string{`{"name":"a","scopes":["x"]}`, `{"name":"a"}`, `{"name":"a","scopes":null}`, `{"name":"a","scopes":[null]}`} {
		problem := expectError(t, call(h, "POST", "/v1/agents", body, auth...), 400, api.CodeValidationError)
		if problem.Fields["scopes"] == "" {
			t.Fatal(body, problem)
		}
	}
	for _, body := range []string{`{"name":"a","scopes":"knowledge:read"}`, `{"name":"a","scopes":["knowledge:read"],"ownerId":"x"}`} {
		expectError(t, call(h, "POST", "/v1/agents", body, auth...), 400, api.CodeValidationError)
	}
	expectError(t, call(h, "GET", "/v1/agents?ownerId=x", "", auth...), 400, api.CodeValidationError)
	expectError(t, call(h, "DELETE", "/v1/agents/"+agentID, "{}", auth...), 400, api.CodeValidationError)
	expectError(t, call(h, "GET", "/v1/agents/"+agentID, "", auth...), 405, api.CodeMethodNotAllowed)

	agentToken, _, _ := security.AgentTokens{}.NewToken()
	routes := [][3]string{
		{"POST", "/v1/agents", createBody}, {"GET", "/v1/agents", ""},
		{"POST", "/v1/agents/" + agentID + "/credential", ""}, {"DELETE", "/v1/agents/" + agentID, ""},
		{"GET", "/v1/auth/session", ""}, {"POST", "/v1/auth/logout", ""}, {"GET", "/v1/fast-track/requests", ""},
	}
	for _, route := range routes {
		expectError(t, call(h, route[0], route[1], route[2]), 401, api.CodeUnauthenticated)
		expectError(t, call(h, route[0], route[1], route[2], "Authorization", "Bearer "+agentToken), 401, api.CodeUnauthenticated)
	}
	if store.writes != writes {
		t.Fatal("rejected request wrote data")
	}
	store.err = usecase.ErrAgentLimit
	expectError(t, call(h, "POST", "/v1/agents", createBody, auth...), 409, api.CodeAgentLimitReached)
}

func TestKnownScopesMatchTheSharedContract(t *testing.T) {
	if !slices.Equal(usecase.Scopes, api.AgentScopes) {
		t.Fatal(usecase.Scopes, api.AgentScopes)
	}
}

func TestAgentRoutesAuthenticateBeforeInspectingRequests(t *testing.T) {
	for _, failure := range []error{usecase.ErrUnauthenticated, errors.New("database unavailable")} {
		store := &agentStore{}
		config := agentConfig(t, store)
		config.Session.Sessions = &sessions{err: failure}
		h := New(config)
		token, _, _ := security.Tokens{}.NewToken()
		agentToken, _, _ := security.AgentTokens{}.NewToken()
		for _, route := range [][2]string{
			{"POST", "/v1/agents"},
			{"GET", "/v1/agents"},
			{"POST", "/v1/agents/malformed/credential"},
			{"DELETE", "/v1/agents/malformed"},
		} {
			for _, query := range []string{"", "?ownerId=foreign"} {
				for _, body := range []string{"{", strings.Repeat("x", maxBodyBytes+1)} {
					for _, bearerToken := range []string{"", agentToken, token} {
						status, code := 401, api.CodeUnauthenticated
						if bearerToken == token && failure != usecase.ErrUnauthenticated {
							status, code = 500, api.CodeInternalError
						}
						w := call(h, route[0], route[1]+query, body, "Authorization", "Bearer "+bearerToken)
						expectError(t, w, status, code)
					}
				}
			}
		}
		if store.writes != 0 {
			t.Fatal("unauthenticated request reached agent storage")
		}
	}
}
