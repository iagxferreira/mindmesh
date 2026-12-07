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
	reqID    = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"
	personID = "7359953b-97d8-41fd-a0c6-9b02f9b47229"
)

func openRequest() api.Request {
	return api.Request{ID: reqID, Status: api.RequestOpen, Title: "t", Body: "b", CreatedAt: time.Now(),
		Requester: api.Requester{AgentID: reqID, AgentName: "a", OwnerID: personID, OwnerName: "o"}}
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
