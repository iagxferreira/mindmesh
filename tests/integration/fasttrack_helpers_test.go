package acceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/api"
)

// Fixture passwords for accounts the Fast Track suites create. Like the auth
// fixtures they exist only in an isolated, disposable deployment.
const (
	memberPassword  = "qa-member-password-2026"
	memberPassword2 = "qa-member-password-2027"
	tempPassword    = "qa-temporary-password-2026"
)

// account is one signed-in person of a fixture workspace.
type account struct {
	auth  api.AuthResponse
	token string
}

func (a account) id() string { return a.auth.User.ID }

func asAccount(auth api.AuthResponse) account { return account{auth: auth, token: auth.Token} }

// inviteAndJoin is the real member onboarding flow: an admin invites an email,
// then the invitee joins with the one-time code.
func inviteAndJoin(t *testing.T, h *harness, admin account, email, name string) account {
	t.Helper()
	ctx := context.Background()
	created, err := h.api.CreateInvitation(ctx, admin.token, api.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatal("invitation failed (details withheld)")
	}
	joined, err := h.api.Join(ctx, api.JoinRequest{
		TenantSlug: admin.auth.Tenant.Slug, Code: created.Code, Name: name, Password: memberPassword,
	})
	if err != nil {
		t.Fatal("join failed (details withheld)")
	}
	check(t, joined.User.Role == api.RoleMember && joined.User.Email == email && !joined.MustChangePassword &&
		joined.Tenant.ID == admin.auth.Tenant.ID, "joined account has the wrong role, email, tenant or flag")
	return asAccount(joined)
}

// joinStatus posts a join request and returns the raw status and body.
func joinStatus(t *testing.T, h *harness, slug, code, name string) (int, http.Header, []byte) {
	t.Helper()
	return h.request(t, "POST", "/v1/auth/join", encode(api.JoinRequest{
		TenantSlug: slug, Code: code, Name: name, Password: memberPassword,
	}), "", nil)
}

func scopedAgent(t *testing.T, h *harness, owner account, name string, scopes ...string) credentialFixture {
	t.Helper()
	status, _, data := h.request(t, "POST", "/v1/agents", encode(map[string]any{"name": name, "scopes": scopes}), owner.token, nil)
	if status != 201 {
		t.Fatalf("create agent status %d, want 201", status)
	}
	var result credentialFixture
	strict(t, data, &result)
	return result
}

// toolCall runs one MCP tool and returns its structured result, or the tool
// error text when the result is an error.
func toolCall(t *testing.T, session *mcp.ClientSession, ctx context.Context, name string, args map[string]any, out any) (bool, string) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || result == nil {
		t.Fatalf("%s protocol call failed (details withheld)", name)
	}
	if result.IsError {
		var text strings.Builder
		for _, content := range result.Content {
			if c, ok := content.(*mcp.TextContent); ok {
				text.WriteString(c.Text)
			}
		}
		return false, text.String()
	}
	if out != nil {
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatalf("%s structured content cannot be encoded", name)
		}
		strict(t, data, out)
	}
	return true, ""
}

func ask(t *testing.T, session *mcp.ClientSession, ctx context.Context, title, body, to string) api.Request {
	t.Helper()
	args := map[string]any{"title": title, "body": body}
	if to != "" {
		args["to"] = to
	}
	var out api.RequestResult
	if ok, _ := toolCall(t, session, ctx, "ask_teammate", args, &out); !ok {
		t.Fatal("ask_teammate failed (tool error withheld)")
	}
	return out.Request
}

// requestStatus fetches one request as a person and returns status and code.
func requestStatus(t *testing.T, h *harness, method, path, body string, who account) (int, string) {
	t.Helper()
	status, hdr, data := h.request(t, method, path, body, who.token, nil)
	if status/100 == 2 {
		return status, ""
	}
	var problem api.ErrorResponse
	strict(t, data, &problem)
	check(t, hdr.Get("Cache-Control") == "no-store", "error response lacks no-store")
	return status, problem.Error.Code
}

// concurrently starts all requests together and returns their statuses. It
// never calls t.Fatal from a goroutine.
func concurrently(h *harness, calls []func() (*http.Request, error)) []int {
	statuses := make([]int, len(calls))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, build := range calls {
		wg.Go(func() {
			req, err := build()
			<-start
			if err != nil {
				return
			}
			res, err := h.http.Do(req)
			if err != nil {
				return
			}
			defer res.Body.Close()
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
			statuses[i] = res.StatusCode
		})
	}
	close(start)
	wg.Wait()
	return statuses
}

func postJSON(h *harness, path, body, token string) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		req, err := http.NewRequest("POST", h.base+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return req, nil
	}
}

func counts(statuses []int) map[int]int {
	out := map[int]int{}
	for _, s := range statuses {
		out[s]++
	}
	return out
}

func requestPath(id string, action string) string {
	if action == "" {
		return fmt.Sprintf("/v1/fast-track/requests/%s", id)
	}
	return fmt.Sprintf("/v1/fast-track/requests/%s/%s", id, action)
}
