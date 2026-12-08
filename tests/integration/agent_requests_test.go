package acceptance

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/api"
)

type requestAgent struct {
	session *mcp.ClientSession
	ctx     context.Context
}

func (a requestAgent) request(t *testing.T, tool string, args map[string]any) api.Request {
	t.Helper()
	var out api.RequestResult
	ok, _ := toolCall(t, a.session, a.ctx, tool, args, &out)
	check(t, ok, tool+" did not return a request")
	return out.Request
}

func (a requestAgent) inbox(t *testing.T) api.CheckInboxResult {
	t.Helper()
	var out api.CheckInboxResult
	ok, _ := toolCall(t, a.session, a.ctx, "check_inbox", nil, &out)
	check(t, ok && out.Incoming != nil && out.Replies != nil, "check_inbox did not return both arrays")
	return out
}

func (a requestAgent) denied(t *testing.T, tool string, args map[string]any, problem string) {
	t.Helper()
	assertToolDenied(t, a.session, a.ctx, tool, args, problem)
}

func findFixtureRequest(t *testing.T, list []api.Request, id string) *api.Request {
	t.Helper()
	var found *api.Request
	for _, r := range list {
		if r.ID == id {
			check(t, found == nil, "duplicate fixture request in inbox")
			found = &r
		}
	}
	return found
}

// TestLiveAgentRequests follows Fast Track v2 through real member sessions and
// two MCP agents. It checks disclosures on both list and detail surfaces, not
// just the responses to successful mutations.
func TestLiveAgentRequests(t *testing.T) {
	h := live(t)
	admin := asAccount(register(t, h, uniqueSlug(), passwordA))
	owner := inviteAndJoin(t, h, admin, "sending-member@example.test", "Sending member")
	recipient := inviteAndJoin(t, h, admin, "receiving-member@example.test", "Receiving member")
	// The asking agent deliberately lacks requests:respond; the receiving agent
	// gets the four CLI default scopes for a newly connected agent.
	senderCred := scopedAgent(t, h, owner, "Sending agent", "requests:create", "requests:read")
	recipientCred := scopedAgent(t, h, recipient, "Receiving agent",
		"knowledge:read", "requests:create", "requests:read", "requests:respond")
	check(t, slices.Equal(recipientCred.Agent.Scopes,
		[]string{"knowledge:read", "requests:create", "requests:read", "requests:respond"}),
		"receiving agent does not have the four sorted default scopes")
	sendSession, sendCtx := sdkAgentSession(t, h, senderCred.Token)
	receiveSession, receiveCtx := sdkAgentSession(t, h, recipientCred.Token)
	sender, receiver := requestAgent{sendSession, sendCtx}, requestAgent{receiveSession, receiveCtx}

	const (
		title  = "Approval fixture"
		body   = "Question held until send and receipt approvals."
		draft  = "Reply draft not approved for the sender."
		edited = "Edited reply awaiting acceptance."
	)
	steps := []struct {
		from, to string
		who      account
	}{
		{api.RequestAwaitingSend, api.RequestAwaitingReceipt, owner},
		{api.RequestAwaitingReceipt, api.RequestOpen, recipient},
		{api.RequestAwaitingReply, api.RequestAwaitingAcceptance, recipient},
		{api.RequestAwaitingAcceptance, api.RequestAnswered, owner},
	}

	// Most states use the first n approvals. The direct human-answer path
	// skips index 2, the approval of an agent's draft.
	assert := func(t *testing.T, got api.Request, id, status string, approvals []int, reply string, responder account) {
		t.Helper()
		check(t, got.ID == id && uuidPattern.MatchString(id) && got.Kind == api.RequestKindAgent &&
			got.Status == status && got.Title == title && got.Body == body && !got.CreatedAt.IsZero() &&
			got.Requester.OwnerID == owner.id() && got.Requester.AgentID == senderCred.Agent.ID &&
			got.Addressee != nil && got.Addressee.ID == recipient.id(),
			"wrong agent request identity, content or state; expected "+status)
		check(t, got.Approvals != nil && len(got.Approvals) == len(approvals), "wrong approval count/array at "+status)
		for i, index := range approvals {
			a, step := got.Approvals[i], steps[index]
			check(t, a.Step == step.from && a.UserID == step.who.id() && !a.CreatedAt.Before(got.CreatedAt) &&
				(i == 0 || !a.CreatedAt.Before(got.Approvals[i-1].CreatedAt)), "incorrect approval step, approver or timestamp at "+status)
		}
		if reply == "" {
			check(t, got.Answer == nil, "reply was disclosed before approval at "+status)
		} else {
			assertRequestOutcome(t, got, id, status, reply, responder)
		}
	}
	askArgs := func(to string) map[string]any {
		args := map[string]any{"title": title, "body": body, "kind": api.RequestKindAgent}
		if to != "" {
			args["to"] = to
		}
		return args
	}
	open := func(t *testing.T) string {
		t.Helper()
		created := sender.request(t, "ask_teammate", askArgs(recipient.auth.User.Email))
		assert(t, created, created.ID, api.RequestAwaitingSend, nil, "", account{})
		return created.ID
	}
	approve := func(t *testing.T, id string, index int, replacement string) api.Request {
		t.Helper()
		step := steps[index]
		in := api.ApproveRequest{ExpectedStatus: step.from, Body: replacement}
		got, err := h.api.ApproveRequest(t.Context(), step.who.token, id, in)
		check(t, err == nil && got.Status == step.to, "approval did not transition from "+step.from)
		expectRequestError(t, h, step.who, http.MethodPost, requestPath(id, "approve"), encode(in),
			http.StatusConflict, api.CodeRequestNotOpen)
		return got
	}
	reply := func(t *testing.T, id string) api.Request {
		t.Helper()
		return receiver.request(t, "reply_request", map[string]any{"id": id, "body": draft})
	}
	type disclosure struct {
		owner, recipient, sender string
		responder                account
	}
	expectViews := func(t *testing.T, id, status string, approvals []int, want disclosure) {
		t.Helper()
		// An early decline must not reveal something never sent.
		recipientVisible := len(approvals) > 0
		for _, view := range []struct {
			who     account
			visible bool
			reply   string
		}{{owner, true, want.owner}, {recipient, recipientVisible, want.recipient}, {admin, false, ""}} {
			inbox, err := h.api.Inbox(t.Context(), view.who.token)
			check(t, err == nil && inbox.Items != nil, "HTTP inbox unavailable at "+status)
			item := findFixtureRequest(t, inbox.Items, id)
			if !view.visible {
				check(t, item == nil, "HTTP inbox disclosed a hidden request at "+status)
				expectRequestError(t, h, view.who, http.MethodGet, requestPath(id, ""), "", http.StatusNotFound, api.CodeNotFound)
				continue
			}
			check(t, item != nil, "visible request missing in HTTP inbox at "+status)
			assert(t, *item, id, status, approvals, view.reply, want.responder)
			detail, err := h.api.Request(t.Context(), view.who.token, id)
			check(t, err == nil, "HTTP request detail unavailable at "+status)
			assert(t, detail, id, status, approvals, view.reply, want.responder)
		}
		args := map[string]any{"id": id}
		assert(t, sender.request(t, "get_request", args), id, status, approvals, want.sender, want.responder)
		receiver.denied(t, "get_request", args, "request not found") // This tool is only for the creating agent.

		outbox := sender.inbox(t)
		check(t, len(outbox.Incoming) == 0, "sender received its own request in incoming")
		finished := findFixtureRequest(t, outbox.Replies, id)
		if status == api.RequestAnswered || status == api.RequestDeclined {
			check(t, finished != nil, "sender's finalized request was not delivered")
			assert(t, *finished, id, status, approvals, want.sender, want.responder)
		} else {
			check(t, finished == nil, "sender received an unfinished request in replies")
		}

		inbox := receiver.inbox(t)
		check(t, len(inbox.Replies) == 0, "receiver got the sender's outcome in replies")
		incoming := findFixtureRequest(t, inbox.Incoming, id)
		if status == api.RequestOpen {
			check(t, incoming != nil, "open request did not reach the receiving agent")
			assert(t, *incoming, id, status, approvals, "", account{})
		} else {
			check(t, incoming == nil, "receiving agent inbox disclosed a non-open request at "+status)
		}
	}

	t.Run("all-four-approvals", func(t *testing.T) {
		sender.denied(t, "ask_teammate", askArgs(""), "to:")
		sender.denied(t, "ask_teammate", askArgs(owner.auth.User.Email), "to:")
		id := open(t)
		args := map[string]any{"id": id, "body": draft}
		expectViews(t, id, api.RequestAwaitingSend, nil, disclosure{})
		receiver.denied(t, "reply_request", args, "request not found")
		expectRequestError(t, h, owner, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingSend, Body: edited}),
			http.StatusBadRequest, api.CodeValidationError)
		expectRequestError(t, h, owner, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingReceipt}),
			http.StatusConflict, api.CodeRequestNotOpen)
		expectRequestError(t, h, recipient, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingSend}),
			http.StatusNotFound, api.CodeNotFound)
		agentToken := account{token: senderCred.Token}
		for _, call := range []struct{ method, path, payload string }{
			{http.MethodGet, "/v1/fast-track/requests", ""},
			{http.MethodGet, requestPath(id, ""), ""},
			{http.MethodPost, requestPath(id, "approve"), encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingSend})},
			{http.MethodPost, requestPath(id, "decline"), encode(api.DeclineRequest{Reason: "Agent sessions cannot decline."})},
			{http.MethodPost, requestPath(id, "answer"), encode(api.AnswerRequest{Body: "Agent sessions cannot answer."})},
			{http.MethodPost, requestPath(id, "defer"), `{"until":null}`},
		} {
			expectRequestError(t, h, agentToken, call.method, call.path, call.payload,
				http.StatusUnauthorized, api.CodeUnauthenticated)
		}

		approve(t, id, 0, "")
		expectViews(t, id, api.RequestAwaitingReceipt, []int{0}, disclosure{})
		receiver.denied(t, "reply_request", args, "request not found")
		expectRequestError(t, h, owner, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingReceipt}), http.StatusForbidden, api.CodeForbidden)

		approve(t, id, 1, "")
		expectViews(t, id, api.RequestOpen, []int{0, 1}, disclosure{})
		// A second read proves check_inbox is not a claim or acknowledgement.
		check(t, findFixtureRequest(t, receiver.inbox(t).Incoming, id) != nil, "check_inbox consumed the open request")
		sender.denied(t, "reply_request", args, "requests:respond")
		assert(t, reply(t, id), id, api.RequestAwaitingReply, []int{0, 1}, draft, recipient)
		expectViews(t, id, api.RequestAwaitingReply, []int{0, 1}, disclosure{recipient: draft, responder: recipient})
		receiver.denied(t, "reply_request", args, "request is no longer open")
		expectRequestError(t, h, recipient, http.MethodPost, requestPath(id, "answer"),
			encode(api.AnswerRequest{Body: edited}), http.StatusConflict, api.CodeRequestNotOpen)
		expectRequestError(t, h, recipient, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingReply, Body: "  "}),
			http.StatusBadRequest, api.CodeValidationError)

		approve(t, id, 2, edited)
		expectViews(t, id, api.RequestAwaitingAcceptance, []int{0, 1, 2},
			disclosure{owner: edited, recipient: edited, responder: recipient})
		expectRequestError(t, h, recipient, http.MethodPost, requestPath(id, "approve"),
			encode(api.ApproveRequest{ExpectedStatus: api.RequestAwaitingAcceptance}), http.StatusForbidden, api.CodeForbidden)

		assert(t, approve(t, id, 3, ""), id, api.RequestAnswered, []int{0, 1, 2, 3}, edited, recipient)
		expectViews(t, id, api.RequestAnswered, []int{0, 1, 2, 3}, disclosure{edited, edited, edited, recipient})
	})

	t.Run("human-answer-still-needs-acceptance", func(t *testing.T) {
		id := open(t)
		approve(t, id, 0, "")
		approve(t, id, 1, "")
		const answer = "Answer written directly by the receiving member."
		got, err := h.api.AnswerRequest(t.Context(), recipient.token, id, api.AnswerRequest{Body: answer})
		check(t, err == nil, "receiving member could not answer an open agent request")
		assert(t, got, id, api.RequestAwaitingAcceptance, []int{0, 1}, answer, recipient)
		expectViews(t, id, api.RequestAwaitingAcceptance, []int{0, 1}, disclosure{owner: answer, recipient: answer, responder: recipient})
		approve(t, id, 3, "")
		expectViews(t, id, api.RequestAnswered, []int{0, 1, 3}, disclosure{answer, answer, answer, recipient})
	})

	for _, scenario := range []struct {
		status    string
		approvals []int
		decliner  account
	}{
		{api.RequestAwaitingSend, nil, owner},
		{api.RequestAwaitingReceipt, []int{0}, recipient},
		{api.RequestOpen, []int{0, 1}, recipient},
		{api.RequestAwaitingReply, []int{0, 1}, recipient},
		{api.RequestAwaitingAcceptance, []int{0, 1, 2}, owner},
	} {
		t.Run("decline/"+scenario.status, func(t *testing.T) {
			id := open(t)
			for _, i := range scenario.approvals {
				if i == 2 {
					reply(t, id)
				}
				approve(t, id, i, "")
			}
			if scenario.status == api.RequestAwaitingReply {
				reply(t, id)
			}
			pending := sender.request(t, "get_request", map[string]any{"id": id})
			assert(t, pending, id, scenario.status, scenario.approvals, "", account{})
			in := api.DeclineRequest{Reason: "Declined while " + scenario.status}
			wrong, status, code := owner, http.StatusForbidden, api.CodeForbidden
			if scenario.decliner.id() == owner.id() {
				wrong = recipient
			}
			if scenario.status == api.RequestAwaitingSend {
				status, code = http.StatusNotFound, api.CodeNotFound
			}
			expectRequestError(t, h, wrong, http.MethodPost, requestPath(id, "decline"), encode(in), status, code)
			got, err := h.api.DeclineRequest(t.Context(), scenario.decliner.token, id, in)
			check(t, err == nil, "waiting member could not decline from "+scenario.status)
			assert(t, got, id, api.RequestDeclined, scenario.approvals, in.Reason, scenario.decliner)
			// The requesting agent learns the reason only when its own owner declined.
			agentReason := ""
			if scenario.decliner.id() == owner.id() {
				agentReason = in.Reason
			}
			expectViews(t, id, api.RequestDeclined, scenario.approvals,
				disclosure{in.Reason, in.Reason, agentReason, scenario.decliner})
			expectRequestError(t, h, scenario.decliner, http.MethodPost, requestPath(id, "decline"), encode(in),
				http.StatusConflict, api.CodeRequestNotOpen)
			// A known ID still must not disclose a request declined before receipt.
			problem := "request not found"
			if len(scenario.approvals) >= 2 {
				problem = "request is no longer open"
			}
			receiver.denied(t, "reply_request", map[string]any{"id": id, "body": draft}, problem)
		})
	}
}
