package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/shared/api"
)

type agentBearer string

func (token agentBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// whoami connects as an MCP client and calls the only tool.
func whoami(address, token string) (api.WhoAmI, error) {
	ctx := context.Background()
	var out api.WhoAmI
	session, err := mcp.NewClient(&mcp.Implementation{Name: "acceptance", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: "http://" + address + "/mcp", HTTPClient: &http.Client{Transport: agentBearer(token)},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		return out, err
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
	if err != nil {
		return out, err
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}

func TestAgentsOverRealHTTPAndPostgres(t *testing.T) {
	db := pgtest.New(t)
	c, address, stop := startServer(t, map[string]string{"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true"})
	defer stop()
	ctx := context.Background()
	register := func(slug string) api.AuthResponse {
		t.Helper()
		auth, err := c.Register(ctx, api.RegisterRequest{TenantName: slug, TenantSlug: slug, Name: "Alex", Email: "alex@example.com", Password: slug + "-only-password"})
		if err != nil {
			t.Fatal(err)
		}
		return auth
	}
	a, b := register("alpha"), register("bravo")
	created, err := c.CreateAgent(ctx, a.Token, api.CreateAgentRequest{Name: "Coder", Scopes: []string{"requests:read", "knowledge:read"}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Agent.ID
	got, err := whoami(address, created.Token)
	if err != nil || got.Agent.ID != id || got.Tenant != a.Tenant || got.Owner.ID != a.User.ID || got.Owner.Email != "alex@example.com" {
		t.Fatal(got, err)
	}
	list, err := c.ListAgents(ctx, a.Token)
	if err != nil || len(list.Items) != 1 || list.Items[0].LastUsedAt == nil {
		t.Fatal(list, err)
	}
	if foreign, err := c.ListAgents(ctx, b.Token); err != nil || len(foreign.Items) != 0 {
		t.Fatal(foreign, err)
	}
	if _, err := c.RotateAgentCredential(ctx, b.Token, id); code(err) != api.CodeNotFound {
		t.Fatal(err)
	}
	if err := c.RevokeAgent(ctx, b.Token, id); code(err) != api.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := c.ListAgents(ctx, created.Token); code(err) != api.CodeUnauthenticated {
		t.Fatal("agent token accepted on /v1", err)
	}
	if _, err := whoami(address, a.Token); err == nil {
		t.Fatal("session token accepted on /mcp")
	}
	rotated, err := c.RotateAgentCredential(ctx, a.Token, id)
	if err != nil || rotated.Token == created.Token {
		t.Fatal(err)
	}
	if _, err := whoami(address, created.Token); err == nil {
		t.Fatal("rotated-out token accepted")
	}
	if got, err := whoami(address, rotated.Token); err != nil || got.Agent.ID != id {
		t.Fatal(got, err)
	}
	// Logging the user out does not disconnect their agents.
	if err := c.Logout(ctx, a.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := whoami(address, rotated.Token); err != nil {
		t.Fatal(err)
	}
	again, err := c.Login(ctx, api.LoginRequest{TenantSlug: "alpha", Email: "alex@example.com", Password: "alpha-only-password"})
	if err != nil {
		t.Fatal(err)
	}
	for range 19 {
		if _, err := c.CreateAgent(ctx, again.Token, api.CreateAgentRequest{Name: "more", Scopes: []string{"knowledge:read"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.CreateAgent(ctx, again.Token, api.CreateAgentRequest{Name: "21st", Scopes: []string{"knowledge:read"}}); code(err) != api.CodeAgentLimitReached {
		t.Fatal(err)
	}
	if err := c.RevokeAgent(ctx, again.Token, id); err != nil {
		t.Fatal(err)
	}
	if _, err := whoami(address, rotated.Token); err == nil {
		t.Fatal("revoked token accepted")
	}
}
