package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

type connectedAgent struct {
	*mcp.ClientSession
	token string
}

func connectAgent(t *testing.T, c *client.Client, address, session string, scopes ...string) connectedAgent {
	t.Helper()
	ctx := context.Background()
	agent, err := c.CreateAgent(ctx, session, api.CreateAgentRequest{Name: "Coder", Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: "http://" + address + "/mcp", HTTPClient: &http.Client{Transport: agentBearer(agent.Token)},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connectedAgent{connection, agent.Token}
}

func TestAgentRequestApprovals(t *testing.T) {
	db := pgtest.New(t)
	c, address, stop := startServer(t, map[string]string{"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true"})
	defer stop()
	ctx := context.Background()
	register := func(slug, name, email string) api.AuthResponse {
		t.Helper()
		auth, err := c.Register(ctx, api.RegisterRequest{TenantName: name, TenantSlug: slug, Name: name, Email: email, Password: "owner-only-password"})
		if err != nil {
			t.Fatal(err)
		}
		return auth
	}
	alice := register("acme", "Alice", "alice@example.com")
	stranger := register("other", "Mallory", "bob@example.com")
	invite, err := c.CreateInvitation(ctx, alice.Token, api.CreateInvitationRequest{Email: "bob@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := c.Join(ctx, api.JoinRequest{TenantSlug: "acme", Code: invite.Code, Name: "Bob", Password: "bobs-own-password"})
	if err != nil {
		t.Fatal(err)
	}
	asker := connectAgent(t, c, address, alice.Token, "requests:create", "requests:read")

	for _, in := range []api.AskTeammateInput{
		{Title: "t", Body: "b", Kind: "agent"},
		{Title: "t", Body: "b", Kind: "agent", To: "alice@example.com"},
		{Title: "t", Body: "b", Kind: "robot", To: "bob@example.com"},
	} {
		if _, problem := tool[api.RequestResult](t, asker.ClientSession, "ask_teammate", in); !strings.Contains(problem, "invalid input") {
			t.Fatal(in, problem)
		}
	}
	asked, problem := tool[api.RequestResult](t, asker.ClientSession, "ask_teammate",
		api.AskTeammateInput{Title: "Which queue?", Body: "A or B?", To: "bob@example.com", Kind: "agent"})
	id := asked.Request.ID
	if problem != "" || asked.Request.Kind != "agent" || asked.Request.Status != api.RequestAwaitingSend ||
		asked.Request.Approvals == nil || asked.Request.Answer != nil {
		t.Fatal(asked, problem)
	}
	if _, err := c.Request(ctx, bob.Token, id); code(err) != api.CodeNotFound {
		t.Fatal("addressee saw an unsent request", err)
	}
	approve := func(token, status string) (api.Request, error) {
		return c.ApproveRequest(ctx, token, id, api.ApproveRequest{ExpectedStatus: status})
	}

	// Agent tokens work on no session endpoint.
	for _, err := range []error{
		second(approve(asker.token, api.RequestAwaitingSend)),
		second(c.DeclineRequest(ctx, asker.token, id, api.DeclineRequest{Reason: "x"})),
		second(c.AnswerRequest(ctx, asker.token, id, api.AnswerRequest{Body: "x"})),
		second(c.DeferRequest(ctx, asker.token, id, api.DeferRequest{})),
		second(c.Request(ctx, asker.token, id)),
		second(c.Inbox(ctx, asker.token)),
	} {
		if code(err) != api.CodeUnauthenticated {
			t.Fatal("agent token accepted", err)
		}
	}
	// Another workspace sees nothing, even with a matching member email.
	for _, err := range []error{
		second(approve(stranger.Token, api.RequestAwaitingSend)),
		second(c.DeclineRequest(ctx, stranger.Token, id, api.DeclineRequest{Reason: "x"})),
		second(c.Request(ctx, stranger.Token, id)),
	} {
		if code(err) != api.CodeNotFound {
			t.Fatal("cross-tenant access", err)
		}
	}

	if got, err := approve(alice.Token, api.RequestAwaitingSend); err != nil || got.Status != api.RequestAwaitingReceipt {
		t.Fatal(got, err)
	}
	if _, err := approve(alice.Token, api.RequestAwaitingSend); code(err) != api.CodeRequestNotOpen {
		t.Fatal("stale approval", err)
	}
	if _, err := approve(alice.Token, api.RequestAwaitingReceipt); code(err) != api.CodeForbidden {
		t.Fatal(err)
	}
	if got, err := approve(bob.Token, api.RequestAwaitingReceipt); err != nil || got.Status != api.RequestOpen {
		t.Fatal(got, err)
	}
	if got, err := c.AnswerRequest(ctx, bob.Token, id, api.AnswerRequest{Body: "B."}); err != nil || got.Status != api.RequestAwaitingAcceptance {
		t.Fatal(got, err)
	}
	hidden, problem := tool[api.RequestResult](t, asker.ClientSession, "get_request", api.GetRequestInput{ID: id})
	if problem != "" || hidden.Request.Answer != nil || hidden.Request.Status != api.RequestAwaitingAcceptance {
		t.Fatal("agent read an unaccepted reply", hidden, problem)
	}
	inbox, err := c.Inbox(ctx, alice.Token)
	if err != nil || len(inbox.Items) != 1 || inbox.Items[0].Answer == nil || inbox.Items[0].Answer.Body != "B." {
		t.Fatal(inbox, err)
	}
	done, err := approve(alice.Token, api.RequestAwaitingAcceptance)
	if err != nil || done.Status != api.RequestAnswered || len(done.Approvals) != 3 {
		t.Fatal(done, err)
	}
	got, problem := tool[api.RequestResult](t, asker.ClientSession, "get_request", api.GetRequestInput{ID: id})
	if problem != "" || got.Request.Answer == nil || got.Request.Answer.Body != "B." || len(got.Request.Approvals) != 3 {
		t.Fatal(got, problem)
	}
}

// Alice's agent asks Bob's agent; each person approves what crosses their side.
func TestAgentToAgentLoop(t *testing.T) {
	db := pgtest.New(t)
	c, address, stop := startServer(t, map[string]string{"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true"})
	defer stop()
	ctx := context.Background()
	alice, err := c.Register(ctx, api.RegisterRequest{TenantName: "Acme", TenantSlug: "acme", Name: "Alice", Email: "alice@example.com", Password: "owner-only-password"})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := c.CreateInvitation(ctx, alice.Token, api.CreateInvitationRequest{Email: "bob@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := c.Join(ctx, api.JoinRequest{TenantSlug: "acme", Code: invite.Code, Name: "Bob", Password: "bobs-own-password"})
	if err != nil {
		t.Fatal(err)
	}
	asker := connectAgent(t, c, address, alice.Token, "requests:create", "requests:read")
	responder := connectAgent(t, c, address, bob.Token, "requests:read", "requests:respond")
	reader := connectAgent(t, c, address, bob.Token, "requests:read")
	blind := connectAgent(t, c, address, bob.Token, "requests:respond")
	inbox := func(agent connectedAgent) api.CheckInboxResult {
		t.Helper()
		got, problem := tool[api.CheckInboxResult](t, agent.ClientSession, "check_inbox", map[string]any{})
		if problem != "" || got.Incoming == nil || got.Replies == nil {
			t.Fatal(got, problem)
		}
		return got
	}
	approve := func(token, id, status, edit string) api.Request {
		t.Helper()
		got, err := c.ApproveRequest(ctx, token, id, api.ApproveRequest{ExpectedStatus: status, Body: edit})
		if err != nil {
			t.Fatal(status, err)
		}
		return got
	}
	answer := func(agent connectedAgent, id string) (api.RequestResult, string) {
		t.Helper()
		return tool[api.RequestResult](t, agent.ClientSession, "reply_request", api.ReplyRequestInput{ID: id, Body: "Draft: B."})
	}

	asked, problem := tool[api.RequestResult](t, asker.ClientSession, "ask_teammate",
		api.AskTeammateInput{Title: "Which queue?", Body: "A or B?", To: "bob@example.com", Kind: "agent"})
	id := asked.Request.ID
	if problem != "" {
		t.Fatal(problem)
	}
	for _, status := range []string{api.RequestAwaitingSend, api.RequestAwaitingReceipt} {
		if len(inbox(responder).Incoming) != 0 {
			t.Fatal("agent saw an unapproved request at", status)
		}
		if _, problem := answer(responder, id); problem != "request not found" {
			t.Fatal(status, problem)
		}
		token := alice.Token
		if status == api.RequestAwaitingReceipt {
			token = bob.Token
		}
		approve(token, id, status, "")
	}
	if got := inbox(responder).Incoming; len(got) != 1 || got[0].ID != id || got[0].Body != "A or B?" || got[0].Answer != nil || len(got[0].Approvals) != 2 {
		t.Fatal(got)
	}
	if _, problem := answer(reader, id); !strings.Contains(problem, "requests:respond") {
		t.Fatal(problem)
	}
	if got, problem := answer(blind, id); !strings.Contains(problem, "requests:read") || got.Request.ID != "" {
		t.Fatal(got, problem)
	}
	replied, problem := answer(responder, id)
	if problem != "" || replied.Request.Status != api.RequestAwaitingReply || replied.Request.Answer.Body != "Draft: B." {
		t.Fatal(replied, problem)
	}
	if _, problem := answer(responder, id); problem != "request is no longer open" {
		t.Fatal(problem)
	}
	if got, err := c.Request(ctx, alice.Token, id); err != nil || got.Answer != nil {
		t.Fatal("requester saw an unapproved draft", got, err)
	}
	// An empty edit is refused rather than approving the draft as it stands.
	if _, err := c.ApproveRequest(ctx, bob.Token, id, api.ApproveRequest{ExpectedStatus: api.RequestAwaitingReply, Body: "  "}); code(err) != api.CodeValidationError {
		t.Fatal(err)
	}
	approve(bob.Token, id, api.RequestAwaitingReply, "Edited: B.")
	if got := inbox(asker); len(got.Replies) != 0 {
		t.Fatal("agent saw an unaccepted reply", got)
	}
	approve(alice.Token, id, api.RequestAwaitingAcceptance, "")
	got := inbox(asker).Replies
	if len(got) != 1 || got[0].ID != id || got[0].Answer == nil || got[0].Answer.Body != "Edited: B." ||
		got[0].Answer.Responder.Name != "Bob" || len(got[0].Approvals) != 4 || got[0].DeferredUntil != nil {
		t.Fatal(got)
	}
	if len(inbox(responder).Incoming) != 0 {
		t.Fatal("finished request still incoming")
	}
}

func second[T any](_ T, err error) error { return err }
