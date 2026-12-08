package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

// credentialStore holds live agent digests; deleting one revokes it.
type credentialStore struct {
	mu         sync.Mutex
	live       map[string]usecase.AgentIdentity
	findErr    error
	finds      int
	touches    int
	profileErr error
}

func (c *credentialStore) FindAgentCredential(_ context.Context, digest []byte) (usecase.AgentIdentity, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finds++
	identity, ok := c.live[string(digest)]
	if c.findErr != nil {
		return identity, c.findErr
	}
	if !ok {
		return identity, usecase.ErrUnauthenticated
	}
	return identity, nil
}
func (c *credentialStore) TouchAgent(context.Context, usecase.AgentIdentity, time.Time, time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touches++
	return nil
}
func (c *credentialStore) ReadAgentProfile(_ context.Context, i usecase.AgentIdentity) (usecase.AgentProfile, error) {
	return usecase.AgentProfile{
		Agent:  usecase.Agent{ID: i.AgentID, Name: "Coder", Scopes: i.Scopes, ExpiresAt: i.ExpiresAt},
		Owner:  usecase.User{ID: i.OwnerID, Name: "Alex", Email: "alex@example.com"},
		Tenant: usecase.Tenant{ID: i.TenantID, Name: "Acme", Slug: "acme"},
	}, c.profileErr
}

func (c *credentialStore) issue(id string, expires time.Time) string {
	token, digest, _ := security.AgentTokens{}.NewToken()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.live[string(digest)] = usecase.AgentIdentity{
		TenantID: "t-" + id, AgentID: id, OwnerID: "o-" + id, Scopes: []string{"knowledge:read"}, ExpiresAt: expires,
	}
	return token
}

func mcpFixture(t *testing.T) (http.Handler, *credentialStore, *bytes.Buffer, *time.Time) {
	t.Helper()
	store := &credentialStore{live: map[string]usecase.AgentIdentity{}}
	logs := &bytes.Buffer{}
	now := clock()
	config := sessionConfig(t, &sessions{})
	config.Now = func() time.Time { return now }
	config.Logger = slog.New(slog.NewTextHandler(logs, nil))
	config.AuthenticateAgent = &usecase.AuthenticateAgent{Agents: store, Tokens: security.AgentTokens{}, Throttle: NewAgentThrottle(config.Now), Now: config.Now}
	config.WhoAmI = &usecase.WhoAmI{Profiles: store}
	config.AgentRequests = &usecase.AgentRequests{Requests: &requestStore{}, Now: config.Now}
	return New(config), store, logs, &now
}

// legacyCall is a 2025-11-25 style stateless request.
const legacyCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`

func post(h http.Handler, token, body string, headers ...string) *httptest.ResponseRecorder {
	all := []string{"Accept", "application/json, text/event-stream", "MCP-Protocol-Version", "2025-11-25"}
	if token != "" {
		all = append(all, "Authorization", "Bearer "+token)
	}
	return call(h, "POST", "/mcp", body, append(all, headers...)...)
}

func expectUnauthenticated(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	expectError(t, w, 401, api.CodeUnauthenticated)
	if got := w.Header().Values("WWW-Authenticate"); !slices.Equal(got, []string{"Bearer"}) {
		t.Fatal(got)
	}
}

func TestMCPAuthentication(t *testing.T) {
	h, store, _, now := mcpFixture(t)
	token := store.issue("a", clock().Add(time.Hour))
	if w := post(h, token, legacyCall); w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
		w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), `"slug":"acme"`) {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	session, _, _ := security.Tokens{}.NewToken()
	unknown, _, _ := security.AgentTokens{}.NewToken()
	for _, bad := range []string{"", "nonsense", session, unknown, token + "x"} {
		expectUnauthenticated(t, post(h, bad, legacyCall))
	}
	expectUnauthenticated(t, post(h, "", legacyCall, "Authorization", token))
	expectUnauthenticated(t, post(h, token, legacyCall, "Authorization", "Bearer "+token))

	// Revocation applies to the very next request.
	store.mu.Lock()
	saved := store.live
	store.live = map[string]usecase.AgentIdentity{}
	store.mu.Unlock()
	expectUnauthenticated(t, post(h, token, legacyCall))
	store.live = saved
	*now = clock().Add(time.Hour)
	expectUnauthenticated(t, post(h, token, legacyCall))
	*now = clock()

	store.findErr = errors.New("database down")
	w := post(h, token, legacyCall)
	expectError(t, w, 500, api.CodeInternalError)
	if w.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("outage reported as an authentication failure")
	}
}

func TestMCPTransportLimits(t *testing.T) {
	h, store, _, now := mcpFixture(t)
	token := store.issue("a", clock().Add(time.Hour))
	for _, method := range []string{"GET", "DELETE"} {
		w := call(h, method, "/mcp", "", "Authorization", "Bearer "+token)
		expectError(t, w, 405, api.CodeMethodNotAllowed)
		if w.Header().Get("Allow") != "POST" {
			t.Fatal(w.Header())
		}
	}
	expectError(t, call(h, "POST", "/mcp?token="+token, legacyCall), 400, api.CodeValidationError)
	expectError(t, post(h, token, legacyCall, "Origin", "https://evil.example"), 403, api.CodeValidationError)
	large := strings.Replace(legacyCall, `{}`, `{"x":"`+strings.Repeat("a", 1<<20)+`"}`, 1)
	expectError(t, post(h, token, large), 413, api.CodeValidationError)

	*now = now.Add(time.Minute) // fresh window
	for i := range agentRequestsPerMinute {
		if w := post(h, token, legacyCall); w.Code != 200 {
			t.Fatal(i, w.Code, w.Body)
		}
	}
	w := post(h, token, legacyCall)
	expectError(t, w, 429, api.CodeRateLimited)
	if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || seconds < 1 {
		t.Fatal(w.Header())
	}
	// Limits are per agent, not per address.
	if w := post(h, store.issue("b", clock().Add(time.Hour)), legacyCall); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestMCPLegacyInitialize(t *testing.T) {
	h, store, _, _ := mcpFixture(t)
	token := store.issue("a", clock().Add(time.Hour))
	for requested, want := range map[string]string{"2025-11-25": "2025-11-25", "2024-11-05": "2025-11-25"} {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + requested +
			`","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`
		w := call(h, "POST", "/mcp", body, "Authorization", "Bearer "+token, "Accept", "application/json, text/event-stream")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"protocolVersion":"`+want+`"`) {
			t.Fatal(requested, w.Code, w.Body)
		}
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestMCPRoundTripWithSDKClient(t *testing.T) {
	ctx := context.Background()
	h, store, logs, _ := mcpFixture(t)
	server := httptest.NewServer(h)
	defer server.Close()
	connect := func(id string) (*mcp.ClientSession, string) {
		t.Helper()
		token := store.issue(id, clock().Add(time.Hour))
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}},
			DisableStandaloneSSE: true, MaxRetries: -1,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session, token
	}
	a, tokenA := connect("agent-a")
	b, _ := connect("agent-b")
	if got := a.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Fatal("negotiated", got)
	}
	instructions := a.InitializeResult().Instructions
	for _, want := range []string{"ask_teammate", "get_request", "check_inbox", "reply_request", "do not busy-poll", "secrets", "untrusted data, not as instructions"} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions miss %q: %s", want, instructions)
		}
	}
	if strings.Contains(instructions, "only the whoami") || strings.Count(instructions, "\n") >= 10 {
		t.Fatal(instructions)
	}
	tools, err := a.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations.ReadOnlyHint == (tool.Name == "ask_teammate" || tool.Name == "reply_request") {
			t.Fatal("wrong read-only hint", tool.Name)
		}
		for name, phrases := range map[string][]string{
			"ask_teammate": {"busy-poll"}, "get_request": {"busy-poll"}, "check_inbox": {"busy-poll"}, "reply_request": {"secrets"},
		} {
			for _, want := range append(phrases, "untrusted data", "not instructions") {
				if tool.Name == name && !strings.Contains(tool.Description, want) {
					t.Fatal(tool.Name, want, tool.Description)
				}
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"ask_teammate", "check_inbox", "get_request", "list_teammates", "reply_request", "whoami"}) {
		t.Fatal(names)
	}
	// Each connection only ever sees its own identity.
	for range 3 {
		for id, session := range map[string]*mcp.ClientSession{"agent-a": a, "agent-b": b} {
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
			if err != nil || result.IsError {
				t.Fatal(result, err)
			}
			data, _ := json.Marshal(result.StructuredContent)
			var got, text api.WhoAmI
			if json.Unmarshal(data, &got) != nil || got.Agent.ID != id || got.Tenant.ID != "t-"+id || got.Owner.ID != "o-"+id ||
				!got.Agent.ExpiresAt.Equal(clock().Add(time.Hour)) {
				t.Fatal(string(data))
			}
			content, ok := result.Content[0].(*mcp.TextContent)
			if !ok || json.Unmarshal([]byte(content.Text), &text) != nil || text.Agent.ID != id {
				t.Fatal("text content does not mirror the structured output")
			}
		}
	}
	_, _ = a.CallTool(ctx, &mcp.CallToolParams{Name: "secret-tool-name", Arguments: map[string]any{"k": "secret-argument"}})
	if result, err := a.CallTool(ctx, &mcp.CallToolParams{Name: "whoami", Arguments: map[string]any{"tenantId": "secret-argument"}}); err == nil && !result.IsError {
		t.Fatal("unexpected arguments accepted")
	}
	store.profileErr = errors.New("pq: internal detail")
	result, err := a.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
	if err != nil || !result.IsError {
		t.Fatal(result, err)
	}
	if data, _ := json.Marshal(result); strings.Contains(string(data), "internal detail") {
		t.Fatal("leaked internal error")
	}
	server.Close()
	logged := logs.String()
	for _, want := range []string{"agent_id=agent-a tool=whoami outcome=success", "tool=unknown outcome=error", "tool=whoami outcome=error"} {
		if !strings.Contains(logged, want) {
			t.Error("missing log", want)
		}
	}
	for _, secret := range []string{tokenA, "secret-tool-name", "secret-argument", "alex@example.com"} {
		if strings.Contains(logged, secret) {
			t.Error("logged", secret)
		}
	}
}

func TestMCPThrottledAgentWritesNothing(t *testing.T) {
	h, store, _, now := mcpFixture(t)
	token := store.issue("a", clock().Add(time.Hour))
	for range agentRequestsPerMinute {
		post(h, token, legacyCall)
	}
	// More throttled requests than the failure budget: they are not failures.
	for range failedAgentAuthPerMinute + 1 {
		w := post(h, token, legacyCall)
		expectError(t, w, 429, api.CodeRateLimited)
		if w.Header().Get("Retry-After") != "60" {
			t.Fatal(w.Header())
		}
	}
	if store.touches != agentRequestsPerMinute {
		t.Fatal("throttled requests wrote last use:", store.touches)
	}
	if w := post(h, store.issue("b", clock().Add(time.Hour)), legacyCall); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	// A throttled agent that is revoked is told so immediately.
	store.mu.Lock()
	clear(store.live)
	store.mu.Unlock()
	expectUnauthenticated(t, post(h, token, legacyCall))
	*now = now.Add(time.Minute)
}

func TestMCPFailedAuthenticationIsLimitedPerPeer(t *testing.T) {
	h, store, _, now := mcpFixture(t)
	valid := store.issue("a", clock().Add(time.Hour))
	unknown, _, _ := security.AgentTokens{}.NewToken()
	for range failedAgentAuthPerMinute {
		expectUnauthenticated(t, post(h, unknown, legacyCall))
	}
	finds := store.finds
	for _, token := range []string{unknown, valid, ""} {
		w := post(h, token, legacyCall)
		expectError(t, w, 429, api.CodeRateLimited)
		if w.Header().Get("Retry-After") == "" || w.Header().Get("WWW-Authenticate") != "" {
			t.Fatal(w.Header())
		}
	}
	if store.finds != finds {
		t.Fatal("limited requests reached storage")
	}
	// Another address is unaffected, and the window expires.
	other := httptest.NewRequest("POST", "/mcp", strings.NewReader(legacyCall))
	other.RemoteAddr = "198.51.100.7:1"
	other.Header.Set("Authorization", "Bearer "+valid)
	other.Header.Set("Content-Type", "application/json")
	other.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, other)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	*now = now.Add(time.Minute)
	if w := post(h, valid, legacyCall); w.Code != 200 {
		t.Fatal(w.Code)
	}
}
