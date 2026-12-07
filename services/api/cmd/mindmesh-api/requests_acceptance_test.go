package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/shared/api"
)

// tool calls one MCP tool and returns its structured output or error text.
func tool[T any](t *testing.T, session *mcp.ClientSession, name string, args any) (T, string) {
	t.Helper()
	var out T
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(name, err)
	}
	if result.IsError {
		return out, result.Content[0].(*mcp.TextContent).Text
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil || json.Unmarshal(data, &out) != nil {
		t.Fatal(name, string(data), err)
	}
	return out, ""
}

func TestAskAnswerLoop(t *testing.T) {
	db := pgtest.New(t)
	c, address, stop := startServer(t, map[string]string{"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true"})
	defer stop()
	ctx := context.Background()
	owner, err := c.Register(ctx, api.RegisterRequest{TenantName: "Acme", TenantSlug: "acme", Name: "Alex", Email: "alex@example.com", Password: "owner-only-password"})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := c.CreateInvitation(ctx, owner.Token, api.CreateInvitationRequest{Email: "sam@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	sam, err := c.Join(ctx, api.JoinRequest{TenantSlug: "acme", Code: invite.Code, Name: "Sam", Password: "sams-own-password"})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(scopes ...string) *mcp.ClientSession {
		t.Helper()
		agent, err := c.CreateAgent(ctx, owner.Token, api.CreateAgentRequest{Name: "Coder", Scopes: scopes})
		if err != nil {
			t.Fatal(err)
		}
		session, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: "http://" + address + "/mcp", HTTPClient: &http.Client{Transport: agentBearer(agent.Token)},
			DisableStandaloneSSE: true, MaxRetries: -1,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	agent := connect("requests:create", "requests:read")
	teammates, problem := tool[api.TeammateList](t, agent, "list_teammates", map[string]any{})
	if problem != "" || len(teammates.Teammates) != 2 || !teammates.Teammates[0].IsOwner || teammates.Teammates[1].IsOwner {
		t.Fatal(teammates, problem)
	}
	asked, problem := tool[api.RequestResult](t, agent, "ask_teammate", api.AskTeammateInput{Title: "Which queue?", Body: "A or B?\nWhy?", To: "sam@example.com"})
	id := asked.Request.ID
	if problem != "" || asked.Request.Status != "open" || asked.Request.Addressee.ID != sam.User.ID {
		t.Fatal(asked, problem)
	}
	inbox, err := c.Inbox(ctx, sam.Token)
	if err != nil || len(inbox.Items) != 1 || inbox.Items[0].ID != id || inbox.Items[0].Requester.AgentName != "Coder" {
		t.Fatal(inbox, err)
	}
	if _, err := c.AnswerRequest(ctx, owner.Token, id, api.AnswerRequest{Body: "mine"}); code(err) != api.CodeForbidden {
		t.Fatal(err)
	}
	answered, err := c.AnswerRequest(ctx, sam.Token, id, api.AnswerRequest{Body: "B."})
	if err != nil || answered.Status != "answered" {
		t.Fatal(answered, err)
	}
	if _, err := c.DeclineRequest(ctx, sam.Token, id, api.DeclineRequest{Reason: "late"}); code(err) != api.CodeRequestNotOpen {
		t.Fatal(err)
	}
	got, problem := tool[api.RequestResult](t, agent, "get_request", api.GetRequestInput{ID: id})
	if problem != "" || got.Request.Answer == nil || got.Request.Answer.Body != "B." || got.Request.Answer.Responder.Name != "Sam" {
		t.Fatal(got, problem)
	}
	other := connect("requests:read")
	if _, problem := tool[api.RequestResult](t, other, "get_request", api.GetRequestInput{ID: id}); problem != "request not found" {
		t.Fatal(problem)
	}
	if _, problem := tool[api.RequestResult](t, other, "ask_teammate", api.AskTeammateInput{Title: "t", Body: "b"}); !strings.Contains(problem, "requests:create") {
		t.Fatal(problem)
	}
	if _, problem := tool[api.RequestResult](t, agent, "ask_teammate", api.AskTeammateInput{Title: "t", Body: "b", To: "x@example.com"}); !strings.Contains(problem, "to:") {
		t.Fatal(problem)
	}
}
