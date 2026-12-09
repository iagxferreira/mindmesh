package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

// requestStore is empty for listings and records deferrals.
type requestStore struct {
	deferred []*time.Time
	approved []usecase.ApprovalStep
	err      error
}

func sampleRequest() usecase.Request {
	return usecase.Request{ID: agentID, Kind: "person", Status: "open", Title: "t", Body: "b", AgentID: agentID, Owner: usecase.Person{ID: agentID}, CreatedAt: clock()}
}

func (r *requestStore) ListRequests(context.Context, usecase.Viewer, int) ([]usecase.Request, error) {
	return nil, r.err
}
func (r *requestStore) FindRequest(context.Context, usecase.Viewer, string) (usecase.Request, error) {
	return sampleRequest(), r.err
}
func (r *requestStore) AnswerRequest(context.Context, usecase.Viewer, string, string) (usecase.Request, error) {
	return sampleRequest(), r.err
}
func (r *requestStore) DeclineRequest(context.Context, usecase.Viewer, string, string) (usecase.Request, error) {
	return sampleRequest(), r.err
}
func (r *requestStore) ApproveRequest(_ context.Context, _ usecase.Viewer, _ string, step usecase.ApprovalStep) (usecase.Request, error) {
	r.approved = append(r.approved, step)
	request := sampleRequest()
	request.Kind, request.Status = "agent", step.To
	request.Approvals = []usecase.Approval{{Step: step.From, UserID: agentID, CreatedAt: clock()}}
	return request, r.err
}
func (r *requestStore) DeferRequest(_ context.Context, _ usecase.Viewer, _ string, until *time.Time) (usecase.Request, error) {
	r.deferred = append(r.deferred, until)
	return sampleRequest(), r.err
}
func (r *requestStore) ListTeammates(context.Context, usecase.AgentIdentity) ([]usecase.Teammate, error) {
	return nil, r.err
}
func (r *requestStore) CreateRequest(context.Context, usecase.AgentIdentity, usecase.NewRequest, int) (usecase.Request, error) {
	return sampleRequest(), r.err
}
func (r *requestStore) FindAgentRequest(context.Context, usecase.AgentIdentity, string) (usecase.Request, error) {
	return sampleRequest(), r.err
}
func (r *requestStore) CheckInbox(context.Context, usecase.AgentIdentity, time.Time, int) (usecase.AgentInbox, error) {
	return usecase.AgentInbox{}, r.err
}
func (r *requestStore) ReplyRequest(context.Context, usecase.AgentIdentity, string, string, time.Time) (usecase.Request, error) {
	return sampleRequest(), r.err
}

func TestRequestEndpoints(t *testing.T) {
	token, _, _ := security.Tokens{}.NewToken()
	auth := []string{"Authorization", "Bearer " + token}
	store := &requestStore{}
	config := workspaceConfig(t, &workspace{role: "member"})
	config.Respond.Requests = store
	h := New(config)
	base := "/v1/fast-track/requests/" + agentID
	want := `{"id":"` + agentID + `","kind":"person","status":"open","title":"t","body":"b","requester":{"agentId":"` + agentID +
		`","agentName":"","ownerId":"` + agentID + `","ownerName":""},"addressee":null,"answer":null,"approvals":[],"deferredUntil":null,"createdAt":"2026-12-07T12:00:00Z"}`
	if w := call(h, "GET", base, "", auth...); w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
		t.Fatal(w.Code, w.Body)
	}
	for _, body := range []string{`{"until":null}`, `{"until":"2026-12-08T12:00:00Z"}`, `{"until":"2026-12-08T09:00:00.5-03:00"}`} {
		if w := call(h, "POST", base+"/defer", body, auth...); w.Code != 200 {
			t.Fatal(body, w.Code, w.Body)
		}
	}
	if len(store.deferred) != 3 || store.deferred[0] != nil || store.deferred[1] == nil {
		t.Fatal(store.deferred)
	}
	for _, body := range []string{`{}`, `{"until":""}`, `{"until":5}`, `{"until":"tomorrow"}`, `{"until":"2027-12-08T12:00:00Z"}`} {
		expectError(t, call(h, "POST", base+"/defer", body, auth...), 400, api.CodeValidationError)
	}
	expectError(t, call(h, "POST", base+"/answer", `{"body":" "}`, auth...), 400, api.CodeValidationError)
	long := `{"body":"` + strings.Repeat("\u6f22", 8000) + `"}`
	if w := call(h, "POST", base+"/answer", long, auth...); w.Code != 200 {
		t.Fatal("long answer rejected:", w.Code)
	}
	huge := `{"body":"` + strings.Repeat("a", 64<<10) + `"}`
	expectError(t, call(h, "POST", base+"/answer", huge, auth...), 413, api.CodeValidationError)
	expectError(t, call(h, "POST", base+"/decline", `{"body":"x"}`, auth...), 400, api.CodeValidationError)

	approve := base + "/approve"
	wantApproval := `"approvals":[{"step":"awaiting_send","userId":"` + agentID + `","createdAt":"2026-12-07T12:00:00Z"}]`
	if w := call(h, "POST", approve, `{"expectedStatus":"awaiting_send"}`, auth...); w.Code != 200 || !strings.Contains(w.Body.String(), wantApproval) {
		t.Fatal(w.Code, w.Body)
	}
	longEdit := `{"expectedStatus":"awaiting_reply","body":"` + strings.Repeat("\u6f22", 8000) + `"}`
	if w := call(h, "POST", approve, longEdit, auth...); w.Code != 200 {
		t.Fatal("long edit rejected:", w.Code)
	}
	if len(store.approved) != 2 || store.approved[0].Body != nil || store.approved[1].Body == nil {
		t.Fatal(store.approved)
	}
	for _, body := range []string{
		`{}`, `{"expectedStatus":"open"}`, `{"expectedStatus":"awaiting_reply","body":""}`,
		`{"expectedStatus":"awaiting_send","body":"x"}`, `{"expectedStatus":"awaiting_send","userId":"` + agentID + `"}`,
	} {
		expectError(t, call(h, "POST", approve, body, auth...), 400, api.CodeValidationError)
	}
	// An explicit null is not an omitted body, at any step.
	for _, status := range []string{"awaiting_send", "awaiting_receipt", "awaiting_reply", "awaiting_acceptance"} {
		for _, value := range []string{"null", "1"} {
			body := `{"expectedStatus":"` + status + `","body":` + value + `}`
			expectError(t, call(h, "POST", approve, body, auth...), 400, api.CodeValidationError)
		}
	}
	expectError(t, call(h, "POST", approve, `{"expectedStatus":"awaiting_send"}`), 401, api.CodeUnauthenticated)
	agentToken, _, _ := security.AgentTokens{}.NewToken()
	for _, route := range []string{"/approve", "/decline", "/answer", "/defer"} {
		expectError(t, call(h, "POST", base+route, `{}`, "Authorization", "Bearer "+agentToken), 401, api.CodeUnauthenticated)
	}
	if len(store.approved) != 2 {
		t.Fatal("rejected approval reached storage")
	}
	for failure, want := range map[error]struct {
		status int
		code   string
	}{
		usecase.ErrNotFound:       {404, api.CodeNotFound},
		usecase.ErrForbidden:      {403, api.CodeForbidden},
		usecase.ErrRequestNotOpen: {409, api.CodeRequestNotOpen},
	} {
		store.err = failure
		expectError(t, call(h, "POST", base+"/answer", `{"body":"x"}`, auth...), want.status, want.code)
	}
}
