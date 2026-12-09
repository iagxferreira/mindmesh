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

const (
	reqID         = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"
	personID      = "7359953b-97d8-41fd-a0c6-9b02f9b47229"
	otherPersonID = "4e6825fb-f4ca-4a89-8fc0-a3d235087d63"
)

func openRequest() api.Request {
	return api.Request{
		ID: reqID, Kind: api.RequestKindPerson, Status: api.RequestOpen,
		Title: "t", Body: "b", CreatedAt: time.Now(),
		Requester: api.Requester{AgentID: reqID, AgentName: "a", OwnerID: personID, OwnerName: "o"},
		Approvals: []api.Approval{},
	}
}

func agentRequest(status string) api.Request {
	r := openRequest()
	r.Kind = api.RequestKindAgent
	r.Status = status
	r.Addressee = &api.Person{ID: otherPersonID, Name: "Sam"}
	return r
}

func draftAnswer(body string) *api.Answer {
	return &api.Answer{Body: body, Responder: api.Person{ID: otherPersonID, Name: "Sam"}}
}

func serveJSON(t *testing.T, status int, body any) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(s.Close)
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRequestValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := serveJSON(t, 200, openRequest()).Request(ctx, "s", reqID); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*api.Request){
		"other-id":                func(r *api.Request) { r.ID = personID },
		"unknown-status":          func(r *api.Request) { r.Status = "done" },
		"open-with-answer":        func(r *api.Request) { r.Answer = &api.Answer{Body: "x", Responder: api.Person{ID: personID}} },
		"answered-without-answer": func(r *api.Request) { r.Status = api.RequestAnswered },
		"bad-addressee":           func(r *api.Request) { r.Addressee = &api.Person{ID: "x"} },
	} {
		r := openRequest()
		change(&r)
		if got, err := serveJSON(t, 200, r).Request(ctx, "s", reqID); err == nil || got.ID != "" {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := serveJSON(t, 200, openRequest()).Request(ctx, "s", "../x"); err == nil {
		t.Error("accepted a path in an ID")
	}
}

func TestAgentRequestValidation(t *testing.T) {
	ctx := context.Background()
	approvedAt := time.Now()
	tests := []struct {
		name    string
		request api.Request
	}{
		{"awaiting-send", agentRequest(api.RequestAwaitingSend)},
		{"awaiting-receipt", agentRequest(api.RequestAwaitingReceipt)},
		{"awaiting-reply", agentRequest(api.RequestAwaitingReply)},
		{"awaiting-reply-draft", func() api.Request {
			r := agentRequest(api.RequestAwaitingReply)
			r.Answer = draftAnswer("draft")
			return r
		}()},
		{"awaiting-acceptance", func() api.Request {
			r := agentRequest(api.RequestAwaitingAcceptance)
			r.Answer = draftAnswer("draft")
			return r
		}()},
		{"answered", func() api.Request {
			r := agentRequest(api.RequestAnswered)
			r.Answer = draftAnswer("answer")
			return r
		}()},
		{"declined", func() api.Request {
			r := agentRequest(api.RequestDeclined)
			r.Answer = draftAnswer("no")
			return r
		}()},
		{"approval-recorded", func() api.Request {
			r := agentRequest(api.RequestAwaitingReceipt)
			r.Approvals = []api.Approval{{Step: api.RequestAwaitingSend, UserID: personID, CreatedAt: approvedAt}}
			return r
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := serveJSON(t, 200, tt.request).Request(ctx, "s", reqID); err != nil || got.ID != reqID {
				t.Fatalf("rejected a valid agent request: %v", err)
			}
		})
	}
}

func TestRejectInvalidAgentRequests(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	tests := []struct {
		name   string
		change func(*api.Request)
	}{
		{"missing-kind", func(r *api.Request) { r.Kind = "" }},
		{"unknown-kind", func(r *api.Request) { r.Kind = "robot" }},
		{"missing-approvals", func(r *api.Request) { r.Approvals = nil }},
		{"unknown-approval-step", func(r *api.Request) {
			r.Approvals = []api.Approval{{Step: api.RequestOpen, UserID: personID, CreatedAt: now}}
		}},
		{"invalid-approval-user", func(r *api.Request) {
			r.Approvals = []api.Approval{{Step: api.RequestAwaitingSend, UserID: "not-a-uuid", CreatedAt: now}}
		}},
		{"missing-approval-time", func(r *api.Request) {
			r.Approvals = []api.Approval{{Step: api.RequestAwaitingSend, UserID: personID}}
		}},
		{"duplicate-approval", func(r *api.Request) {
			r.Approvals = []api.Approval{
				{Step: api.RequestAwaitingSend, UserID: personID, CreatedAt: now},
				{Step: api.RequestAwaitingSend, UserID: personID, CreatedAt: now},
			}
		}},
		{"agent-without-addressee", func(r *api.Request) { r.Addressee = nil }},
		{"agent-addressed-to-owner", func(r *api.Request) { r.Addressee.ID = r.Requester.OwnerID }},
		{"awaiting-person", func(r *api.Request) { r.Kind = api.RequestKindPerson; r.Addressee = nil }},
		{"open-with-answer", func(r *api.Request) { r.Status = api.RequestOpen; r.Answer = draftAnswer("x") }},
		{"awaiting-send-with-answer", func(r *api.Request) {
			r.Status = api.RequestAwaitingSend
			r.Answer = draftAnswer("x")
		}},
		{"answered-without-answer", func(r *api.Request) { r.Status = api.RequestAnswered }},
		{"declined-without-answer", func(r *api.Request) { r.Status = api.RequestDeclined }},
		{"unknown-status", func(r *api.Request) { r.Status = "done" }},
		{"bad-addressee", func(r *api.Request) { r.Addressee = &api.Person{ID: "x"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := agentRequest(api.RequestAwaitingReply)
			tt.change(&r)
			if got, err := serveJSON(t, 200, r).Request(ctx, "s", reqID); err == nil || got.ID != "" {
				t.Fatal("accepted an invalid agent request")
			}
		})
	}
}

// v2 requires kind and approvals. Accepting a v1 response would mean accepting
// a request without those fields, so the client rejects it instead.
func TestRejectV1RequestShape(t *testing.T) {
	data, err := json.Marshal(openRequest())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "kind")
	delete(fields, "approvals")
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serveJSON(t, 200, json.RawMessage(body)).Request(context.Background(), "s", reqID); err == nil {
		t.Fatal("accepted a v1-shaped response without kind and approvals")
	}
}

func TestApproveRequest(t *testing.T) {
	ctx := context.Background()
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != requestsPath+"/"+reqID+"/approve" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer session" {
			t.Error("missing bearer token")
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("invalid payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		response := agentRequest(api.RequestAwaitingAcceptance)
		response.Answer = draftAnswer("revised")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	c, _ := New(server.URL)
	got, err := c.ApproveRequest(ctx, "session", reqID, api.ApproveRequest{
		ExpectedStatus: api.RequestAwaitingReply,
		Body:           "revised",
	})
	if err != nil || got.Status != api.RequestAwaitingAcceptance {
		t.Fatalf("approve: %v", err)
	}
	if sent["expectedStatus"] != api.RequestAwaitingReply || sent["body"] != "revised" {
		t.Fatalf("unexpected payload: %v", sent)
	}
}

func TestApproveRequestWithoutBodyOmitsIt(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("invalid payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(agentRequest(api.RequestAwaitingReceipt))
	}))
	defer server.Close()
	c, _ := New(server.URL)
	if _, err := c.ApproveRequest(context.Background(), "session", reqID, api.ApproveRequest{
		ExpectedStatus: api.RequestAwaitingSend,
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["body"]; ok {
		t.Fatal("sent a body when approving without one")
	}
}

func TestApproveRequestRejectsMismatchAndBadID(t *testing.T) {
	ctx := context.Background()
	other := agentRequest(api.RequestAwaitingReceipt)
	other.ID = otherPersonID
	if _, err := serveJSON(t, 200, other).ApproveRequest(ctx, "s", reqID, api.ApproveRequest{
		ExpectedStatus: api.RequestAwaitingSend,
	}); err == nil {
		t.Fatal("accepted a response for a different request")
	}
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
	}))
	defer server.Close()
	c, _ := New(server.URL)
	if _, err := c.ApproveRequest(ctx, "s", "../x", api.ApproveRequest{
		ExpectedStatus: api.RequestAwaitingSend,
	}); err == nil {
		t.Fatal("accepted a path in an ID")
	}
	if reached {
		t.Fatal("invalid ID reached the server")
	}
}

func TestInboxAndInvitationValidation(t *testing.T) {
	ctx := context.Background()
	if got, err := serveJSON(t, 200, api.InboxResponse{Items: []api.Request{openRequest()}}).Inbox(ctx, "s"); err != nil || len(got.Items) != 1 {
		t.Fatal(err)
	}
	now := time.Now()
	invitation := api.CreatedInvitation{Code: "mmi_" + strings.Repeat("A", 43),
		Invitation: api.Invitation{ID: reqID, Email: "a@b.co", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}}
	if _, err := serveJSON(t, 201, invitation).CreateInvitation(ctx, "s", api.CreateInvitationRequest{}); err != nil {
		t.Fatal(err)
	}
	invitation.Code = "short"
	if got, err := serveJSON(t, 201, invitation).CreateInvitation(ctx, "s", api.CreateInvitationRequest{}); err == nil || got.Code != "" {
		t.Fatal("accepted a malformed code")
	}
}

func TestFullInboxFitsTheResponseLimit(t *testing.T) {
	items := make([]api.Request, 100)
	for i := range items {
		r := openRequest()
		r.Status = api.RequestAnswered
		r.Body = strings.Repeat("<", 8000) // worst-case JSON escaping
		r.Answer = &api.Answer{Body: r.Body, Responder: api.Person{ID: personID}}
		items[i] = r
	}
	got, err := serveJSON(t, 200, api.InboxResponse{Items: items}).Inbox(context.Background(), "s")
	if err != nil || len(got.Items) != 100 {
		t.Fatal(err)
	}
	if _, err := serveJSON(t, 200, items[0]).Request(context.Background(), "s", reqID); err != nil {
		t.Fatal(err)
	}
}
