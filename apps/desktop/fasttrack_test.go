package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

const requestID = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"

// fakeRequests follows docs/contracts/fast-track-v1.md part 2.
type fakeRequests struct {
	fakeMembers
	item   api.Request
	bodies []string
}

func newFakeRequests() *fakeRequests {
	s := fixtureSession()
	return &fakeRequests{fakeMembers: fakeMembers{role: api.RoleMember}, item: api.Request{
		ID: requestID, Kind: api.RequestKindPerson, Approvals: []api.Approval{}, Status: api.RequestOpen, Title: "Reuse the policy?", Body: "<b>plain</b>", CreatedAt: time.Now().UTC(),
		Requester: api.Requester{AgentID: s.Tenant.ID, AgentName: "Agent", OwnerID: s.User.ID, OwnerName: s.User.Name},
	}}
}

func (f *fakeRequests) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := "/v1/fast-track/requests"
	if !strings.HasPrefix(r.URL.Path, path) || f.fail[r.Method+" "+r.URL.Path] != "" {
		f.fakeMembers.ServeHTTP(w, r)
		return
	}
	var raw json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&raw)
	f.bodies = append(f.bodies, strings.TrimPrefix(r.URL.Path, path)+" "+string(raw))
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == path {
		_ = json.NewEncoder(w).Encode(api.InboxResponse{Items: []api.Request{f.item}})
		return
	}
	item := f.item
	if strings.HasSuffix(r.URL.Path, "/answer") {
		item.Status = api.RequestAnswered
		item.Answer = &api.Answer{Body: "yes", Responder: api.Person{ID: fixtureSession().User.ID, Name: "Alex"}, CreatedAt: time.Now()}
	}
	_ = json.NewEncoder(w).Encode(item)
}

func TestInboxActions(t *testing.T) {
	f := newFakeRequests()
	a := connected(t, f)
	if a.Inbox().Problem == nil || a.Answer(requestID, "yes").Problem == nil {
		t.Fatal("unauthenticated inbox")
	}
	if p := a.Login(api.LoginRequest{}).Problem; p != nil {
		t.Fatal(p)
	}
	inbox := a.Inbox()
	if inbox.Problem != nil || len(inbox.Requests) != 1 || inbox.Requests[0].Body != "<b>plain</b>" {
		t.Fatalf("inbox: %+v", inbox.Problem)
	}
	if got := a.Answer(requestID, "yes"); got.Problem != nil || got.Request.Status != api.RequestAnswered {
		t.Fatalf("answer: %+v", got.Problem)
	}
	a.Decline(requestID, "no")
	a.Defer(requestID, "2026-12-09T10:00:00.000Z")
	a.Defer(requestID, "")
	sent := strings.Join(f.bodies, "\n")
	for _, want := range []string{`/answer {"body":"yes"}`, `/decline {"reason":"no"}`, `/defer {"until":"2026-12-09T10:00:00Z"}`, `/defer {"until":null}`} {
		if !strings.Contains(sent, want) {
			t.Errorf("missing %s in %s", want, sent)
		}
	}
	if a.Defer(requestID, "tomorrow").Problem == nil || a.Answer("../members", "x").Problem == nil {
		t.Fatal("accepted invalid input")
	}
}

func TestRequestNotOpenReturnsTheWinningAnswer(t *testing.T) {
	f := newFakeRequests()
	a := connected(t, f)
	a.Login(api.LoginRequest{})
	f.fail = map[string]string{"POST /v1/fast-track/requests/" + requestID + "/answer": api.CodeRequestNotOpen}
	f.item.Status = api.RequestDeclined
	f.item.Answer = &api.Answer{Body: "not now", Responder: api.Person{ID: fixtureSession().User.ID, Name: "Sam"}, CreatedAt: time.Now()}
	got := a.Answer(requestID, "yes")
	if got.Problem == nil || got.Problem.Code != api.CodeRequestNotOpen || got.Request == nil || got.Request.Answer.Body != "not now" || a.token == "" {
		t.Fatalf("not open: %+v", got)
	}
}

func TestInboxExpiryClearsSession(t *testing.T) {
	f := newFakeRequests()
	a := connected(t, f)
	a.Login(api.LoginRequest{})
	f.fail = map[string]string{"GET /v1/fast-track/requests": api.CodeUnauthenticated}
	if got := a.Inbox(); got.Problem == nil || got.Requests != nil || a.token != "" {
		t.Fatal("expiry retained the session")
	}
}

func TestApproveSendsTheShownStatus(t *testing.T) {
	f := newFakeRequests()
	a := connected(t, f)
	if a.Approve(requestID, api.RequestAwaitingSend, "").Problem == nil || len(f.bodies) != 0 {
		t.Fatal("unauthenticated approval")
	}
	a.Login(api.LoginRequest{})
	if p := a.Approve(requestID, api.RequestAwaitingSend, "").Problem; p != nil {
		t.Fatal(p)
	}
	a.Approve(requestID, api.RequestAwaitingReply, "edited")
	sent := strings.Join(f.bodies, "\n")
	for _, want := range []string{`/approve {"expectedStatus":"awaiting_send"}`, `/approve {"expectedStatus":"awaiting_reply","body":"edited"}`} {
		if !strings.Contains(sent, want) {
			t.Errorf("missing %s in %s", want, sent)
		}
	}
	f.fail = map[string]string{"POST /v1/fast-track/requests/" + requestID + "/approve": api.CodeRequestNotOpen}
	got := a.Approve(requestID, api.RequestAwaitingSend, "")
	if got.Problem == nil || got.Request == nil || !strings.Contains(got.Problem.Message, "changed since") || a.token == "" {
		t.Fatalf("stale: %+v", got.Problem)
	}
}

func TestApproveRejectsABlankReply(t *testing.T) {
	f := newFakeRequests()
	a := connected(t, f)
	a.Login(api.LoginRequest{})
	before := len(f.bodies)
	for _, body := range []string{"", " \n\t"} {
		got := a.Approve(requestID, api.RequestAwaitingReply, body)
		if got.Problem == nil || got.Problem.Code != api.CodeValidationError {
			t.Fatalf("%q: %+v", body, got.Problem)
		}
	}
	if len(f.bodies) != before {
		t.Fatalf("sent: %v", f.bodies[before:])
	}
}
