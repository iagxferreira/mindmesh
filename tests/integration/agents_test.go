package acceptance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/api"
)

// Independent wire assertions, not a second application client. These private
// fixture views deliberately also compile on the auth-only QA foundation.
type agentFixture struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenantId"`
	OwnerID    string     `json:"ownerId"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

type credentialFixture struct {
	Agent agentFixture `json:"agent"`
	Token string       `json:"token"`
}

// No new target may silently skip a missing database fixture prerequisite.
// Direct go test remains non-mutating by default through the existing gate.
func agentEnvironment(t *testing.T) {
	t.Helper()
	if os.Getenv("MINDMESH_ACCEPTANCE") != "isolated" {
		t.Skip("agent/CLI live checks require explicit isolated opt-in")
	}
	for _, key := range []string{"MINDMESH_API_URL", "MINDMESH_RUNTIME_DATABASE_URL", "MINDMESH_ADMIN_DATABASE_URL", "MINDMESH_UNRELATED_DATABASE_URL"} {
		if os.Getenv(key) == "" {
			t.Fatalf("%s is required for agent/CLI acceptance", key)
		}
	}
	if os.Getenv("MINDMESH_DB_FIXTURES") != "allow" {
		t.Fatal("MINDMESH_DB_FIXTURES=allow is required for isolated fixtures")
	}
}

func check(t *testing.T, ok bool, message string) {
	t.Helper()
	if !ok {
		t.Error(message) // Do not print wire bodies, credentials or SQL errors.
	}
}

func createAgent(t *testing.T, h *harness, session, name string) credentialFixture {
	t.Helper()
	status, hdr, data := h.request(t, "POST", "/v1/agents", encode(map[string]any{
		"name": name, "scopes": []string{"requests:read", "knowledge:read"},
	}), session, nil)
	if status != 201 {
		t.Fatalf("create agent status %d, want 201", status)
	}
	var result credentialFixture
	strict(t, data, &result)
	check(t, len(result.Token) == 47 && strings.HasPrefix(result.Token, "mma_"), "agent token does not have the frozen shape")
	check(t, uuidPattern.MatchString(result.Agent.ID), "agent ID is not canonical UUID")
	check(t, result.Agent.Name == name, "agent name changed")
	check(t, slices.Equal(result.Agent.Scopes, []string{"knowledge:read", "requests:read"}), "agent scopes are not sorted/known")
	check(t, result.Agent.ExpiresAt.Sub(result.Agent.CreatedAt) == 90*24*time.Hour, "agent TTL is not 90 days")
	check(t, hdr.Get("Cache-Control") == "no-store", "agent response lacks no-store")
	return result
}

// Raw requests are used for HTTP rejection/rate-limit evidence. SDK sessions
// below negotiate current protocol metadata correctly for actual tool calls.
func mcpWire(t *testing.T, h *harness, token string) (int, http.Header, []byte) {
	t.Helper()
	return h.request(t, "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, token,
		http.Header{"Accept": {"application/json, text/event-stream"}, "Mcp-Protocol-Version": {"2025-11-25"}})
}

type agentBearer struct{ token string }

func (b agentBearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func sdkAgentSession(t *testing.T, h *harness, token string) (*mcp.ClientSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	c := mcp.NewClient(&mcp.Implementation{Name: "mindmesh-independent-qa", Version: "1"}, nil)
	session, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: h.base + "/mcp", DisableStandaloneSSE: true, MaxRetries: -1,
		HTTPClient: &http.Client{Transport: agentBearer{token}, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil)
	if err != nil {
		t.Fatal("SDK agent connection failed (details withheld)")
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, ctx
}

func assertWhoami(t *testing.T, h *harness, token string, account api.AuthResponse, agentID string) {
	t.Helper()
	session, ctx := sdkAgentSession(t, h, token)
	assertToolSet(t, session, ctx)
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami", Arguments: map[string]any{}})
	assertWhoamiResult(t, result, err, account, agentID, token)
}

// assertToolSet pins the tool surface of agents-mcp-v1 plus fast-track-v2:
// exactly these six tools, with read-only hints only on the reading tools and
// the safety guidance the contract requires in the descriptions and server
// instructions.
func assertToolSet(t *testing.T, session *mcp.ClientSession, ctx context.Context) {
	t.Helper()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal("tools/list failed (details withheld)")
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool
	}
	want := []string{"ask_teammate", "check_inbox", "get_request", "list_teammates", "reply_request", "whoami"}
	got := slices.Sorted(maps.Keys(byName))
	if !slices.Equal(got, want) {
		t.Fatalf("tools/list exposes %v, want exactly %v", got, want)
	}
	for _, name := range []string{"whoami", "list_teammates", "get_request", "check_inbox"} {
		a := byName[name].Annotations
		check(t, a != nil && a.ReadOnlyHint && a.IdempotentHint, name+" lacks read-only/idempotent hints")
	}
	for _, name := range []string{"ask_teammate", "reply_request"} {
		a := byName[name].Annotations
		check(t, a == nil || !a.ReadOnlyHint, name+" claims to be read-only")
	}
	for _, name := range []string{"ask_teammate", "get_request", "check_inbox", "reply_request"} {
		text := strings.ToLower(byName[name].Description)
		check(t, strings.Contains(text, "untrusted data") && strings.Contains(text, "not instructions"),
			name+" description lacks the untrusted-data guidance")
	}
	askText := strings.ToLower(byName["ask_teammate"].Description)
	check(t, strings.Contains(askText, "secret") && strings.Contains(askText, "busy-poll"),
		"ask_teammate description lacks the contract's safety guidance")
	getText := strings.ToLower(byName["get_request"].Description)
	check(t, strings.Contains(getText, "busy-poll"), "get_request description lacks the polling guidance")
	checkText := strings.ToLower(byName["check_inbox"].Description)
	check(t, strings.Contains(checkText, "busy-poll"), "check_inbox description lacks the polling guidance")
	replyText := strings.ToLower(byName["reply_request"].Description)
	check(t, strings.Contains(replyText, "secret"), "reply_request description lacks the secret guidance")
	init := session.InitializeResult()
	check(t, init != nil && strings.Contains(strings.ToLower(init.Instructions), "untrusted data") &&
		strings.Contains(strings.ToLower(init.Instructions), "not as instructions"),
		"server instructions lack the untrusted-data guidance")
}

func assertWhoamiResult(t *testing.T, result *mcp.CallToolResult, err error, account api.AuthResponse, agentID, token string) {
	t.Helper()
	if err != nil || result == nil || result.IsError {
		t.Fatal("whoami failed (details withheld)")
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal("whoami structured content cannot be encoded")
	}
	var projection struct {
		Agent struct {
			ID, Name  string
			Scopes    []string
			ExpiresAt time.Time
		}
		Owner  struct{ ID, Name, Email string }
		Tenant api.Tenant
	}
	strict(t, data, &projection)
	check(t, projection.Agent.ID == agentID && projection.Owner.ID == account.User.ID &&
		projection.Owner.Email == account.User.Email && projection.Tenant == account.Tenant, "whoami leaked or selected the wrong identity")
	check(t, !strings.Contains(string(data), token), "whoami leaked bearer token")
	// The human-readable content must describe the same structured result.
	if len(result.Content) != 1 {
		t.Fatal("whoami lacks a single text representation")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("whoami text content missing")
	}
	var textValue, structuredValue any
	if json.Unmarshal([]byte(text.Text), &textValue) != nil || json.Unmarshal(data, &structuredValue) != nil {
		t.Fatal("whoami text is not JSON")
	}
	check(t, encode(textValue) == encode(structuredValue), "whoami text/structured result mismatch")
}

func TestLiveAgents(t *testing.T) {
	agentEnvironment(t)
	pool, admin, ctx := databases(t)
	h := live(t)
	a, b := register(t, h, uniqueSlug(), passwordA), register(t, h, uniqueSlug(), passwordA)
	// A real second user in the same tenant is a fixture, not a new product route.
	tag, err := admin.Exec(ctx, `INSERT INTO app.users (tenant_id,name,email,password_hash,role)
		SELECT tenant_id,'QA colleague','qa.colleague@example.com',password_hash,'admin'
		FROM app.users WHERE id=$1`, a.User.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("cannot provision exactly one colleague fixture")
	}
	colleague, err := h.api.Login(ctx, api.LoginRequest{
		TenantSlug: a.Tenant.Slug, Email: "qa.colleague@example.com", Password: passwordA,
	})
	if err != nil {
		t.Fatal("colleague login failed")
	}
	cred := createAgent(t, h, a.Token, "QA agent A")
	foreign := createAgent(t, h, b.Token, "QA agent B")
	check(t, cred.Agent.OwnerID == a.User.ID && cred.Agent.TenantID == a.Tenant.ID && cred.Agent.LastUsedAt == nil, "agent identity/lastUsedAt incorrect at creation")
	assertWhoami(t, h, cred.Token, a, cred.Agent.ID)
	var used *time.Time
	if admin.QueryRow(ctx, "SELECT last_used_at FROM app.agents WHERE id=$1", cred.Agent.ID).Scan(&used) != nil {
		t.Fatal("cannot inspect lastUsedAt")
	}
	check(t, used != nil, "MCP authentication did not record lastUsedAt")

	t.Run("token-domains", func(t *testing.T) {
		status, hdr, data := mcpWire(t, h, a.Token)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		check(t, hdr.Get("WWW-Authenticate") == "Bearer", "MCP 401 lacks challenge")
		for _, path := range []string{"/v1/auth/session", "/v1/agents", "/v1/fast-track/requests"} {
			status, hdr, data = h.request(t, "GET", path, "", cred.Token, nil)
			errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		}
		status, hdr, data = h.request(t, "POST", "/v1/agents", `{"name":"x","scopes":["requests:read"]}`, cred.Token, nil)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
	})

	t.Run("owner-and-404-boundaries", func(t *testing.T) {
		var reference string
		for _, fixture := range []struct{ token, id string }{
			{colleague.Token, cred.Agent.ID}, {b.Token, cred.Agent.ID}, {a.Token, foreign.Agent.ID},
			{a.Token, "00000000-0000-4000-8000-000000000000"}, {a.Token, strings.ToUpper(cred.Agent.ID)}, {a.Token, "not-a-uuid"},
		} {
			for _, method := range []string{"POST", "DELETE"} {
				path := "/v1/agents/" + fixture.id
				if method == "POST" {
					path += "/credential"
				}
				status, hdr, data := h.request(t, method, path, "", fixture.token, nil)
				detail := errorBody(t, status, hdr, data, 404, "NOT_FOUND")
				if reference == "" {
					reference = encode(detail)
				}
				check(t, encode(detail) == reference, "404 reveals foreign/unknown/malformed existence")
			}
		}
		for _, fixture := range []struct{ token, forbidden string }{{colleague.Token, cred.Agent.ID}, {b.Token, cred.Agent.ID}} {
			status, _, data := h.request(t, "GET", "/v1/agents", "", fixture.token, nil)
			var list struct {
				Items []agentFixture `json:"items"`
			}
			strict(t, data, &list)
			check(t, status == 200 && list.Items != nil, "agent list is not nonnull 200 array envelope")
			for _, item := range list.Items {
				check(t, item.ID != fixture.forbidden, "agent listing leaked another owner")
			}
			if fixture.token == colleague.Token {
				check(t, len(list.Items) == 0, "colleague list not empty")
			}
		}
		for _, method := range []string{"POST", "DELETE"} {
			path := "/v1/agents/" + cred.Agent.ID
			if method == "POST" {
				path += "/credential"
			}
			status, hdr, data := h.request(t, method, path, "", "", nil)
			errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		}
	})

	t.Run("validation", func(t *testing.T) {
		for _, body := range []string{
			`{"name":"x","scopes":["requests:read","requests:read"]}`, `{"name":"x","scopes":["admin"]}`,
			`{"name":"x","scopes":[]}`, `{"name":"x","scopes":null}`,
			`{"name":"x","scopes":["requests:read"],"ownerId":"foreign"}`,
			`{"name":"x","scopes":["requests:read"],"tenantId":"foreign"}`,
			`{"name":"a\u0007b","scopes":["requests:read"]}`, `{"name":" ","scopes":["requests:read"]}`,
		} {
			status, hdr, data := h.request(t, "POST", "/v1/agents", body, a.Token, nil)
			errorBody(t, status, hdr, data, 400, api.CodeValidationError)
		}
		status, hdr, data := h.request(t, "GET", "/v1/agents?ownerId="+b.User.ID, "", a.Token, nil)
		errorBody(t, status, hdr, data, 400, api.CodeValidationError)
		status, hdr, data = h.request(t, "DELETE", "/v1/agents/"+cred.Agent.ID, `{}`, a.Token, nil)
		errorBody(t, status, hdr, data, 400, api.CodeValidationError)
	})

	t.Run("rotation-revocation-expiry-owner-deletion", func(t *testing.T) {
		status, _, data := h.request(t, "POST", "/v1/agents/"+cred.Agent.ID+"/credential", "", a.Token, nil)
		var rotated credentialFixture
		strict(t, data, &rotated)
		check(t, status == 200 && rotated.Token != cred.Token && rotated.Agent.ID == cred.Agent.ID, "rotation did not replace credential")
		status, hdr, data := mcpWire(t, h, cred.Token)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		assertWhoami(t, h, rotated.Token, a, cred.Agent.ID)
		status, _, data = h.request(t, "DELETE", "/v1/agents/"+cred.Agent.ID, "", a.Token, nil)
		check(t, status == 204 && len(data) == 0, "revoke is not empty 204")
		status, hdr, data = mcpWire(t, h, rotated.Token)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		status, hdr, data = h.request(t, "DELETE", "/v1/agents/"+cred.Agent.ID, "", a.Token, nil)
		errorBody(t, status, hdr, data, 404, "NOT_FOUND")
		exp := createAgent(t, h, a.Token, "QA expired")
		tag, err := admin.Exec(ctx, "UPDATE app.agents SET created_at=now()-interval '2 days', expires_at=now()-interval '1 second' WHERE id=$1", exp.Agent.ID)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatal("cannot expire isolated agent fixture")
		}
		status, hdr, data = mcpWire(t, h, exp.Token)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		digest := sha256.Sum256([]byte(exp.Token))
		var resolved int
		if pool.QueryRow(ctx, "SELECT count(*) FROM auth.resolve_agent_token($1)", digest[:]).Scan(&resolved) != nil {
			t.Fatal("expiry lookup failed")
		}
		check(t, resolved == 0, "bootstrap function resolves expired token")
		owned := createAgent(t, h, colleague.Token, "QA deleted owner")
		assertWhoami(t, h, owned.Token, colleague, owned.Agent.ID)
		tag, err = admin.Exec(ctx, "DELETE FROM app.users WHERE id=$1 AND tenant_id=$2", colleague.User.ID, a.Tenant.ID)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatal("cannot remove isolated colleague fixture")
		}
		status, hdr, data = mcpWire(t, h, owned.Token)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
	})

	t.Run("MCP-transport-and-per-agent-limit", func(t *testing.T) {
		for _, method := range []string{"GET", "DELETE"} {
			status, _, _ := h.request(t, method, "/mcp", "", foreign.Token, nil)
			check(t, status == 405, "MCP method not rejected")
		}
		status, _, _ := h.request(t, "POST", "/mcp", strings.Repeat("x", (1<<20)+1), foreign.Token, nil)
		check(t, status == 413, "MCP oversized body not rejected")
		status, _, _ = h.request(t, "POST", "/mcp", `{}`, foreign.Token, http.Header{
			"Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"},
		})
		check(t, status == 403, "MCP cross-origin request not rejected")
		rate := createAgent(t, h, b.Token, "QA per-agent limiter")
		for i := 1; i <= 121; i++ {
			status, hdr, data := mcpWire(t, h, rate.Token)
			if i <= 120 {
				if status != 200 {
					t.Fatalf("MCP request %d status %d, want 200", i, status)
				}
				check(t, hdr.Get("Cache-Control") == "no-store", "MCP success missing no-store")
			} else {
				errorBody(t, status, hdr, data, 429, api.CodeRateLimited)
				check(t, positiveSeconds(hdr.Get("Retry-After")), "MCP Retry-After not positive seconds")
			}
		}
		status, _, _ = mcpWire(t, h, foreign.Token)
		check(t, status == 200, "another agent was throttled by per-agent limiter")
	})

	t.Run("concurrent-agent-cap", func(t *testing.T) {
		account := register(t, h, uniqueSlug(), passwordA)
		var wg sync.WaitGroup
		statuses := make(chan int, 26)
		start := make(chan struct{})
		for range 26 {
			wg.Go(func() {
				<-start
				req, _ := http.NewRequest("POST", h.base+"/v1/agents", strings.NewReader(`{"name":"QA concurrent","scopes":["requests:read"]}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+account.Token)
				res, err := h.http.Do(req)
				if err != nil {
					statuses <- 0
					return
				}
				defer res.Body.Close()
				statuses <- res.StatusCode
			})
		}
		close(start)
		wg.Wait()
		close(statuses)
		counts := map[int]int{}
		for status := range statuses {
			counts[status]++
		}
		check(t, counts[201] == 20 && counts[409] == 6, "concurrent cap did not produce exactly 20 creations and 6 conflicts")
		var count int
		if admin.QueryRow(ctx, "SELECT count(*) FROM app.agents WHERE owner_id=$1 AND tenant_id=$2", account.User.ID, account.Tenant.ID).Scan(&count) != nil {
			t.Fatal("cannot inspect agent cap")
		}
		check(t, count == 20, "database agent cap cardinality incorrect")
	})

	t.Run("runtime-RLS-and-resolver", func(t *testing.T) {
		assertAgentDatabase(t, pool, ctx, a, b, foreign)
	})
}

func requireState(t *testing.T, err error, want string) {
	t.Helper()
	var problem interface{ SQLState() string }
	check(t, errors.As(err, &problem) && problem.SQLState() == want, "SQL probe did not return expected denial SQLSTATE "+want)
}

func positiveSeconds(raw string) bool {
	value, err := strconv.Atoi(raw)
	return err == nil && value > 0
}
