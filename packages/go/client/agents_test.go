package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

const testAgentID = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"

func agentFixture() api.Agent {
	created := time.Now().UTC().Truncate(time.Second)
	return api.Agent{
		ID: testAgentID, TenantID: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
		OwnerID: "7359953b-97d8-41fd-a0c6-9b02f9b47229", Name: "Iago's coding agent",
		Scopes:    []string{api.ScopeKnowledgeRead, api.ScopeRequestsCreate, api.ScopeRequestsRespond},
		CreatedAt: created, ExpiresAt: created.Add(90 * 24 * time.Hour),
	}
}

var validAgentToken = "mma_" + strings.Repeat("A", 43)

func TestAgentEndpoints(t *testing.T) {
	agent := agentFixture()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer session-secret" {
			t.Error("missing session bearer token")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/agents":
			var input api.CreateAgentRequest
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Name == "" {
				t.Error("invalid create payload")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.AgentCredential{Agent: agent, Token: validAgentToken})
		case "GET /v1/agents":
			_ = json.NewEncoder(w).Encode(api.AgentList{Items: []api.Agent{agent}})
		case "POST /v1/agents/" + testAgentID + "/credential":
			if r.ContentLength > 0 {
				t.Error("rotate must send no body")
			}
			_ = json.NewEncoder(w).Encode(api.AgentCredential{Agent: agent, Token: validAgentToken})
		case "DELETE /v1/agents/" + testAgentID:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, _ := New(server.URL)
	ctx := context.Background()
	created, err := c.CreateAgent(ctx, "session-secret", api.CreateAgentRequest{Name: agent.Name, Scopes: agent.Scopes})
	if err != nil || created.Token != validAgentToken || created.Agent.ID != testAgentID {
		t.Fatalf("create: %v", err)
	}
	list, err := c.ListAgents(ctx, "session-secret")
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("list: %v", err)
	}
	if _, err := c.RotateAgentCredential(ctx, "session-secret", testAgentID); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if err := c.RevokeAgent(ctx, "session-secret", testAgentID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
}

func TestRejectInvalidAgentResponses(t *testing.T) {
	changes := map[string]func(*api.AgentCredential){
		"session-style-token": func(a *api.AgentCredential) { a.Token = "opaque-session-token" },
		"short-token":         func(a *api.AgentCredential) { a.Token = "mma_short" },
		"unknown-scope":       func(a *api.AgentCredential) { a.Agent.Scopes = []string{"admin:all"} },
		"no-scopes":           func(a *api.AgentCredential) { a.Agent.Scopes = []string{} },
		"duplicate-scope":     func(a *api.AgentCredential) { a.Agent.Scopes = []string{"knowledge:read", "knowledge:read"} },
		"unsorted-scopes":     func(a *api.AgentCredential) { a.Agent.Scopes = []string{"requests:read", "knowledge:read"} },
		"invalid-owner":       func(a *api.AgentCredential) { a.Agent.OwnerID = "not-a-uuid" },
		"missing-name":        func(a *api.AgentCredential) { a.Agent.Name = " " },
		"expiry-before-issue": func(a *api.AgentCredential) { a.Agent.ExpiresAt = a.Agent.CreatedAt },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			fixture := api.AgentCredential{Agent: agentFixture(), Token: validAgentToken}
			change(&fixture)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(fixture)
			}))
			defer server.Close()
			c, _ := New(server.URL)
			result, err := c.CreateAgent(context.Background(), "session-secret", api.CreateAgentRequest{})
			if err == nil || result.Token != "" {
				t.Fatal("accepted invalid agent credential or returned a partial secret")
			}
		})
	}
}

func TestRejectAgentPathInjectionAndMismatch(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		other := agentFixture()
		other.ID = "4e6825fb-f4ca-4a89-8fc0-a3d235087d63"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.AgentCredential{Agent: other, Token: validAgentToken})
	}))
	defer server.Close()
	c, _ := New(server.URL)
	ctx := context.Background()
	for _, id := range []string{"", "../agents", testAgentID + "/../x", "1C7A4C1E-7A51-4B35-9D33-5F3F43A9A0A1"} {
		if _, err := c.RotateAgentCredential(ctx, "s", id); err == nil {
			t.Fatalf("rotate accepted ID %q", id)
		}
		if err := c.RevokeAgent(ctx, "s", id); err == nil {
			t.Fatalf("revoke accepted ID %q", id)
		}
	}
	if reached {
		t.Fatal("invalid IDs reached the server")
	}
	if result, err := c.RotateAgentCredential(ctx, "s", testAgentID); err == nil || result.Token != "" {
		t.Fatal("accepted a credential for a different agent")
	}
}
