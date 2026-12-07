package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/credentials"
)

// fakeMCP serves a whoami tool like the Mindmesh API, behind a bearer check.
func fakeMCP(t *testing.T, token string) (*httptest.Server, *atomic.Int32) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-mindmesh", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "whoami", Description: "Identify the calling agent"},
		func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, api.WhoAmI, error) {
			s := testSession()
			return nil, api.WhoAmI{
				Agent:  api.WhoAmIAgent{ID: agentID, Name: "Iago's agent", Scopes: []string{"knowledge:read"}, ExpiresAt: s.ExpiresAt},
				Owner:  api.WhoAmIOwner{ID: userID, Name: "Iago", Email: "iago@acme.example"},
				Tenant: s.Tenant,
			}, nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var rejected atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			rejected.Add(1)
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &rejected
}

func TestBridgeForwardsWhoAmI(t *testing.T) {
	token := tokenN(1)
	srv, _ := fakeMCP(t, token)
	h := newHarness(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- serveBridge(ctx, srv.URL, token, serverSide, h.env) }()

	agentClient := mcp.NewClient(&mcp.Implementation{Name: "coding-agent", Version: "test"}, nil)
	session, err := agentClient.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "whoami" {
		t.Fatalf("tools: %v %+v", err, tools)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
	if err != nil || result.IsError {
		t.Fatalf("call: %v %+v", err, result)
	}
	data, _ := json.Marshal(result.StructuredContent)
	var who api.WhoAmI
	if err := json.Unmarshal(data, &who); err != nil || who.Agent.ID != agentID || who.Tenant.Slug != "acme" {
		t.Fatalf("whoami: %v %s", err, data)
	}
	session.Close()
	cancel()
	<-done
	if strings.Contains(h.stderr.String(), token) {
		t.Fatal("bridge logged the token")
	}
}

func TestBridgeRejectedTokenFailsClearly(t *testing.T) {
	srv, rejected := fakeMCP(t, tokenN(1))
	h := newHarness(t, "")
	serverSide, _ := mcp.NewInMemoryTransports()
	err := serveBridge(context.Background(), srv.URL, tokenN(2), serverSide, h.env)
	if err == nil || !strings.Contains(err.Error(), "agent rotate") {
		t.Fatalf("expected a rotate hint, got %v", err)
	}
	if strings.Contains(err.Error(), tokenN(2)) {
		t.Fatal("error contains the token")
	}
	if rejected.Load() == 0 {
		t.Fatal("server was never asked")
	}
}

func TestBridgeNeverSendsTokenElsewhere(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
	}))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	serverSide, _ := mcp.NewInMemoryTransports()
	if err := serveBridge(context.Background(), redirector.URL, tokenN(1), serverSide, newHarness(t, "").env); err == nil {
		t.Fatal("bridge followed a redirect")
	}
	if leaked.Load() {
		t.Fatal("token was sent to another origin")
	}
	// Even without a redirect, the transport must not send the token to a
	// different origin (here: the other live server).
	redirectorURL, _ := url.Parse(redirector.URL)
	transport := &bearerTransport{base: http.DefaultTransport, token: tokenN(1), host: redirectorURL.Host, scheme: redirectorURL.Scheme}
	req, _ := http.NewRequest(http.MethodPost, other.URL+"/mcp", nil)
	if resp, err := transport.RoundTrip(req); err == nil {
		resp.Body.Close()
		t.Fatal("transport sent a request to another origin")
	}
	if leaked.Load() {
		t.Fatal("token was sent to another origin")
	}
}

func TestBridgeRejectsInsecureStoredServer(t *testing.T) {
	serverSide, _ := mcp.NewInMemoryTransports()
	err := serveBridge(context.Background(), "http://mindmesh.example.com", tokenN(1), serverSide, newHarness(t, "").env)
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected an HTTPS error, got %v", err)
	}
}

func TestMCPCommandChecksLocalCredential(t *testing.T) {
	h := newHarness(t, "")
	code, out := h.run("mcp", "--agent", agentID)
	if code != 1 || !strings.Contains(out, "no token for agent") {
		t.Fatalf("exit %d: %s", code, out)
	}
	meta := credentials.Metadata{Server: "https://mindmesh.example", TenantSlug: "acme", AgentID: agentID,
		Name: "a", Scopes: []string{"knowledge:read"}, ExpiresAt: time.Now().Add(-time.Hour)}
	if err := h.store.Save(meta, tokenN(1)); err != nil {
		t.Fatal(err)
	}
	h.stderr.Reset()
	code, out = h.run("mcp", "--agent", agentID)
	if code != 1 || !strings.Contains(out, "expired") || strings.Contains(out, tokenN(1)) {
		t.Fatalf("exit %d: %s", code, out)
	}
	if code, out := h.run("mcp"); code != 2 {
		t.Fatalf("missing --agent should be a usage error, got %d: %s", code, out)
	}
}
