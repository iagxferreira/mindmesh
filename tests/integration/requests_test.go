package acceptance

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/api"
)

func expectRequestError(t *testing.T, h *harness, who account, method, path, body string, status int, code string) {
	t.Helper()
	got, hdr, data := h.request(t, method, path, body, who.token, nil)
	errorBody(t, got, hdr, data, status, code)
}

func assertInboxIDs(t *testing.T, h *harness, who account, want ...string) {
	t.Helper()
	inbox, err := h.api.Inbox(t.Context(), who.token)
	if err != nil || inbox.Items == nil {
		t.Fatal("inbox did not return an array (details withheld)")
	}
	var got []string
	for _, request := range inbox.Items {
		got = append(got, request.ID)
	}
	slices.Sort(got)
	want = slices.Clone(want)
	slices.Sort(want)
	check(t, slices.Equal(got, want), "inbox does not contain exactly the visible fixture requests")
}

func assertRequestOutcome(t *testing.T, r api.Request, id, status, body string, responder account) {
	t.Helper()
	check(t, r.ID == id && r.Status == status && r.Answer != nil &&
		r.Answer.Body == body && r.Answer.Responder.ID == responder.id() &&
		!r.Answer.CreatedAt.IsZero(), "request outcome does not match the winning response")
}

func assertToolDenied(t *testing.T, session *mcp.ClientSession, ctx context.Context, name string, args map[string]any, problem string) {
	t.Helper()
	ok, text := toolCall(t, session, ctx, name, args, nil)
	check(t, !ok && strings.Contains(text, problem), name+" did not return the expected tool error")
}

// TestLiveFastTrackRequests exercises real member onboarding, the HTTP inbox,
// authenticated MCP tool calls, and their persistence in the deployed API.
func TestLiveFastTrackRequests(t *testing.T) {
	h := live(t)
	admin := asAccount(register(t, h, uniqueSlug(), passwordA))
	owner := inviteAndJoin(t, h, admin, "requester@example.test", "Requester")
	addressee := inviteAndJoin(t, h, admin, "addressee@example.test", "Addressee")
	foreign := asAccount(register(t, h, uniqueSlug(), passwordB))
	foreignMember := inviteAndJoin(t, h, foreign, "foreign@example.test", "Foreign")
	creator := scopedAgent(t, h, owner, "Request creator", "requests:create", "requests:read")
	agent, agentCtx := sdkAgentSession(t, h, creator.Token)
	foreignCred := scopedAgent(t, h, foreignMember, "Other workspace", "requests:create", "requests:read")
	foreignAgent, foreignCtx := sdkAgentSession(t, h, foreignCred.Token)

	direct := ask(t, agent, agentCtx, "Directed question", "Only two people can see this.", addressee.auth.User.Email)
	toDecline := ask(t, agent, agentCtx, "Another directed question", "Please decline this fixture.", addressee.auth.User.Email)
	workspace := ask(t, agent, agentCtx, "Workspace question", "Everyone in this workspace can see this.", "")
	otherWorkspace := ask(t, foreignAgent, foreignCtx, "Foreign question", "Only the other workspace can see this.", "")
	check(t, uuidPattern.MatchString(direct.ID) && direct.Kind == api.RequestKindPerson &&
		direct.Status == "open" && direct.Answer == nil && direct.Approvals != nil &&
		direct.Requester.AgentID == creator.Agent.ID && direct.Requester.OwnerID == owner.id() &&
		direct.Addressee != nil && direct.Addressee.ID == addressee.id() &&
		workspace.Kind == api.RequestKindPerson && workspace.Approvals != nil && workspace.Addressee == nil,
		"creation did not record the person kind, approvals, authenticated requester or intended recipient")

	t.Run("visibility-and-actions", func(t *testing.T) {
		assertInboxIDs(t, h, owner, direct.ID, toDecline.ID, workspace.ID)
		assertInboxIDs(t, h, addressee, direct.ID, toDecline.ID, workspace.ID)
		assertInboxIDs(t, h, admin, workspace.ID)
		assertInboxIDs(t, h, foreign, otherWorkspace.ID)
		for _, who := range []account{owner, addressee} {
			got, err := h.api.Request(t.Context(), who.token, direct.ID)
			check(t, err == nil && got.ID == direct.ID && got.Body == direct.Body, "visible addressed request detail unavailable")
		}
		expectRequestError(t, h, admin, "GET", requestPath(direct.ID, ""), "", 404, api.CodeNotFound)
		expectRequestError(t, h, foreign, "GET", requestPath(direct.ID, ""), "", 404, api.CodeNotFound)
		expectRequestError(t, h, foreign, "GET", requestPath(workspace.ID, ""), "", 404, api.CodeNotFound)
		expectRequestError(t, h, admin, "GET", requestPath(otherWorkspace.ID, ""), "", 404, api.CodeNotFound)

		later := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
		deferBody := encode(api.DeferRequest{Until: &later})
		for _, action := range []struct{ name, body string }{
			{"answer", `{"body":"not permitted"}`}, {"decline", `{"reason":"not permitted"}`}, {"defer", deferBody},
		} {
			expectRequestError(t, h, owner, "POST", requestPath(direct.ID, action.name), action.body, 403, api.CodeForbidden)
			expectRequestError(t, h, admin, "POST", requestPath(direct.ID, action.name), action.body, 404, api.CodeNotFound)
			expectRequestError(t, h, foreign, "POST", requestPath(direct.ID, action.name), action.body, 404, api.CodeNotFound)
			expectRequestError(t, h, foreign, "POST", requestPath(workspace.ID, action.name), action.body, 404, api.CodeNotFound)
		}

		deferred, err := h.api.DeferRequest(t.Context(), addressee.token, direct.ID, api.DeferRequest{Until: &later})
		check(t, err == nil && deferred.DeferredUntil != nil && deferred.DeferredUntil.Equal(later), "addressee could not defer")
		ownerView, err := h.api.Request(t.Context(), owner.token, direct.ID)
		check(t, err == nil && ownerView.DeferredUntil == nil, "deferral leaked into requester's owner view")
		var agentView api.RequestResult
		ok, _ := toolCall(t, agent, agentCtx, "get_request", map[string]any{"id": direct.ID}, &agentView)
		check(t, ok && agentView.Request.ID == direct.ID && agentView.Request.DeferredUntil == nil, "agent view missing or contains a human deferral")
		cleared, err := h.api.DeferRequest(t.Context(), addressee.token, direct.ID, api.DeferRequest{})
		check(t, err == nil && cleared.ID == direct.ID && cleared.DeferredUntil == nil, "addressee could not clear deferral")

		deferred, err = h.api.DeferRequest(t.Context(), admin.token, workspace.ID, api.DeferRequest{Until: &later})
		check(t, err == nil && deferred.DeferredUntil != nil && deferred.DeferredUntil.Equal(later), "workspace member could not defer")
		ownerView, err = h.api.Request(t.Context(), owner.token, workspace.ID)
		check(t, err == nil && ownerView.DeferredUntil == nil, "workspace deferral affected another member")

		answered, err := h.api.AnswerRequest(t.Context(), addressee.token, direct.ID, api.AnswerRequest{Body: "Directed reply."})
		check(t, err == nil, "addressed member could not answer")
		assertRequestOutcome(t, answered, direct.ID, "answered", "Directed reply.", addressee)
		declined, err := h.api.DeclineRequest(t.Context(), addressee.token, toDecline.ID, api.DeclineRequest{Reason: "Directed decline."})
		check(t, err == nil, "addressed member could not decline")
		assertRequestOutcome(t, declined, toDecline.ID, "declined", "Directed decline.", addressee)
		expectRequestError(t, h, addressee, "POST", requestPath(direct.ID, "defer"), deferBody, 409, api.CodeRequestNotOpen)
	})

	t.Run("agent-identity-and-scopes", func(t *testing.T) {
		reader := scopedAgent(t, h, owner, "Different agent, same owner", "requests:read")
		readAgent, readCtx := sdkAgentSession(t, h, reader.Token)
		asker := scopedAgent(t, h, addressee, "Create only", "requests:create")
		askAgent, askCtx := sdkAgentSession(t, h, asker.Token)
		args := map[string]any{"id": direct.ID}
		assertToolDenied(t, readAgent, readCtx, "ask_teammate", map[string]any{"title": "t", "body": "b"}, "requests:create")
		assertToolDenied(t, readAgent, readCtx, "list_teammates", nil, "requests:create")
		assertToolDenied(t, readAgent, readCtx, "get_request", args, "request not found")
		assertToolDenied(t, foreignAgent, foreignCtx, "get_request", args, "request not found")
		assertToolDenied(t, agent, agentCtx, "get_request", map[string]any{"id": otherWorkspace.ID}, "request not found")
		own := ask(t, askAgent, askCtx, "Request from a create-only agent", "Creation is permitted.", "")
		assertToolDenied(t, askAgent, askCtx, "get_request", map[string]any{"id": own.ID}, "requests:read")
		assertToolDenied(t, agent, agentCtx, "ask_teammate",
			map[string]any{"title": "t", "body": "b", "to": foreignMember.auth.User.Email}, "No member of this workspace")

		var directory api.TeammateList
		ok, _ := toolCall(t, askAgent, askCtx, "list_teammates", nil, &directory)
		want := map[string]bool{admin.auth.User.Email: false, owner.auth.User.Email: false, addressee.auth.User.Email: true}
		check(t, ok && len(directory.Teammates) == len(want), "teammate directory has incorrect tenant cardinality")
		for _, teammate := range directory.Teammates {
			isOwner, exists := want[teammate.Email]
			check(t, exists && teammate.IsOwner == isOwner, "teammate directory returned foreign, duplicate, or misattributed identity")
			delete(want, teammate.Email)
		}
	})

	t.Run("first-answer-or-decline-wins", func(t *testing.T) {
		attempts := []struct {
			action, payload, state, text string
			who                          account
		}{
			{"answer", `{"body":"Concurrent reply."}`, "answered", "Concurrent reply.", addressee},
			{"decline", `{"reason":"Concurrent decline."}`, "declined", "Concurrent decline.", admin},
		}
		statuses := concurrently(h, []func() (*http.Request, error){
			postJSON(h, requestPath(workspace.ID, attempts[0].action), attempts[0].payload, attempts[0].who.token),
			postJSON(h, requestPath(workspace.ID, attempts[1].action), attempts[1].payload, attempts[1].who.token),
		})
		c := counts(statuses)
		if c[200] != 1 || c[409] != 1 {
			t.Fatalf("expected one success and one conflict, got statuses %v", statuses)
		}
		for _, attempt := range attempts {
			expectRequestError(t, h, attempt.who, "POST", requestPath(workspace.ID, attempt.action), attempt.payload, 409, api.CodeRequestNotOpen)
		}
		for i, attempt := range attempts {
			if statuses[i] == 200 {
				// Both transports must agree with the call that won, not just
				// report closed. Retrying either action must not overwrite it.
				got, err := h.api.Request(t.Context(), owner.token, workspace.ID)
				check(t, err == nil, "winning response could not be read via HTTP")
				assertRequestOutcome(t, got, workspace.ID, attempt.state, attempt.text, attempt.who)
				var result api.RequestResult
				ok, _ := toolCall(t, agent, agentCtx, "get_request", map[string]any{"id": workspace.ID}, &result)
				check(t, ok, "creating agent could not read the winning response")
				assertRequestOutcome(t, result.Request, workspace.ID, attempt.state, attempt.text, attempt.who)
			}
		}
	})

	t.Run("twenty-open-per-agent", func(t *testing.T) {
		workspaceOwner := asAccount(register(t, h, uniqueSlug(), passwordA))
		limited := scopedAgent(t, h, workspaceOwner, "Limited agent", "requests:create")
		capped, ctx := sdkAgentSession(t, h, limited.Token)
		var ids []string
		for i := range 20 {
			opened := ask(t, capped, ctx, fmt.Sprintf("Open fixture %d", i+1), "Test question.", "")
			check(t, opened.Status == "open" && opened.Requester.AgentID == limited.Agent.ID, "request incorrectly attributed or not open")
			ids = append(ids, opened.ID)
		}
		atCap := map[string]any{"title": "At the cap", "body": "Should not be created."}
		assertToolDenied(t, capped, ctx, "ask_teammate", atCap, "20 open requests")
		assertInboxIDs(t, h, workspaceOwner, ids...)
		otherCred := scopedAgent(t, h, workspaceOwner, "Another agent, same owner", "requests:create")
		other, otherCtx := sdkAgentSession(t, h, otherCred.Token)
		ids = append(ids, ask(t, other, otherCtx, "Independent quota", "This agent still has capacity.", "").ID)
		declined, err := h.api.DeclineRequest(t.Context(), workspaceOwner.token, ids[0], api.DeclineRequest{Reason: "Free a slot."})
		check(t, err == nil, "workspace member could not decline to free a slot")
		assertRequestOutcome(t, declined, ids[0], "declined", "Free a slot.", workspaceOwner)
		ids = append(ids, ask(t, capped, ctx, "Freed slot", "Closing a request frees one slot.", "").ID)
		assertToolDenied(t, capped, ctx, "ask_teammate", atCap, "20 open requests")
		assertInboxIDs(t, h, workspaceOwner, ids...)
	})
}
