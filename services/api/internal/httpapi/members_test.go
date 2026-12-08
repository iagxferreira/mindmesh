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

// workspace is a fake whose session can be given any role or password state.
type workspace struct {
	role       string
	mustChange bool
	calls      int
}

func (f *workspace) FindSession(context.Context, []byte) (usecase.Session, error) {
	return usecase.Session{
		Account:   usecase.Account{User: usecase.User{Role: f.role}, MustChangePassword: f.mustChange},
		ExpiresAt: clock().Add(time.Hour),
	}, nil
}
func (f *workspace) ListMembers(context.Context, string) ([]usecase.Member, error) {
	f.calls++
	return nil, nil
}
func (f *workspace) CreateMember(context.Context, usecase.NewMember) (usecase.Member, error) {
	f.calls++
	return usecase.Member{}, usecase.ErrEmailTaken
}
func (f *workspace) ListInvitations(context.Context, string, time.Time) ([]usecase.Invitation, error) {
	f.calls++
	return nil, nil
}
func (f *workspace) CreateInvitation(_ context.Context, i usecase.NewInvitation) (usecase.Invitation, error) {
	f.calls++
	return usecase.Invitation{ID: agentID, Email: i.Email, CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt}, nil
}
func (f *workspace) DeleteInvitation(context.Context, string, string) error { f.calls++; return nil }
func (f *workspace) AcceptInvitation(context.Context, usecase.Acceptance) (usecase.Account, error) {
	return usecase.Account{}, usecase.ErrInvalidInvitation
}
func (f *workspace) SessionPassword(context.Context, []byte) (string, error) { return "h", nil }
func (f *workspace) ReplacePassword(context.Context, []byte, string, string) (bool, error) {
	return true, nil
}

func workspaceConfig(t *testing.T, store *workspace) Config {
	t.Helper()
	config := agentConfig(t, &agentStore{})
	config.LoginLimit = 100
	config.Session = &usecase.GetSession{Sessions: store, Tokens: security.Tokens{}, Now: clock}
	requests := &requestStore{}
	config.Inbox = &usecase.ListFastTrackRequests{Sessions: config.Session, Requests: requests, Now: clock}
	config.Respond = &usecase.RespondToRequest{Sessions: config.Session, Requests: requests, Now: clock}
	config.Agents.Create.Sessions, config.Agents.List.Sessions = config.Session, config.Session
	config.Agents.Rotate.Sessions, config.Agents.Revoke.Sessions = config.Session, config.Session
	config.Members = &usecase.Members{Sessions: config.Session, Store: store, Passwords: fakeCrypto{}, Codes: security.InviteCodes{}, Now: clock}
	config.Join = &usecase.Join{Invitations: store, Codes: security.InviteCodes{}, Passwords: fakeCrypto{}, Tokens: fakeCrypto{}, Now: clock}
	config.Password = &usecase.ChangePassword{Sessions: config.Session, Store: store, Passwords: verifier{}}
	return config
}

// gatedRoutes are every session route a pending password change must block.
var gatedRoutes = [][2]string{
	{"GET", "/v1/members"}, {"POST", "/v1/members"},
	{"GET", "/v1/invitations"}, {"POST", "/v1/invitations"}, {"DELETE", "/v1/invitations/" + agentID},
	{"GET", "/v1/agents"}, {"POST", "/v1/agents"},
	{"POST", "/v1/agents/" + agentID + "/credential"}, {"DELETE", "/v1/agents/" + agentID},
	{"GET", "/v1/fast-track/requests"}, {"GET", "/v1/fast-track/requests/" + agentID},
	{"POST", "/v1/fast-track/requests/" + agentID + "/answer"},
	{"POST", "/v1/fast-track/requests/" + agentID + "/decline"},
	{"POST", "/v1/fast-track/requests/" + agentID + "/defer"},
	{"POST", "/v1/fast-track/requests/" + agentID + "/approve"},
}

func TestPasswordChangeGateAndRoles(t *testing.T) {
	token, _, _ := security.Tokens{}.NewToken()
	auth := []string{"Authorization", "Bearer " + token}
	store := &workspace{role: "admin", mustChange: true}
	h := New(workspaceConfig(t, store))
	for _, route := range gatedRoutes {
		// The gate and authentication both precede parsing.
		for _, path := range []string{route[1], route[1] + "?x=1"} {
			expectError(t, call(h, route[0], path, "{", auth...), 403, api.CodePasswordChange)
			expectError(t, call(h, route[0], path, "{"), 401, api.CodeUnauthenticated)
		}
	}
	if w := call(h, "GET", "/v1/auth/session", "", auth...); w.Code != 200 || !strings.Contains(w.Body.String(), `"mustChangePassword":true`) {
		t.Fatal(w.Code, w.Body)
	}
	expectError(t, call(h, "POST", "/v1/auth/password", "{"), 401, api.CodeUnauthenticated)
	body := `{"currentPassword":"current-password","newPassword":"replacement-password"}`
	expectError(t, call(h, "POST", "/v1/auth/password", body, auth...), 401, api.CodeInvalidCredentials)

	store.mustChange, store.role = false, "member"
	for _, route := range gatedRoutes[1:5] {
		expectError(t, call(h, route[0], route[1], "{", auth...), 403, api.CodeForbidden)
	}
	if store.calls != 0 {
		t.Fatal("denied request reached storage")
	}
	if w := call(h, "GET", "/v1/members", "", auth...); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Fatal(w.Code, w.Body)
	}
	store.role = "admin"
	w := call(h, "POST", "/v1/invitations", `{"email":"New@Example.com"}`, auth...)
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"code":"mmi_`) || !strings.Contains(w.Body.String(), `"email":"new@example.com"`) {
		t.Fatal(w.Code, w.Body)
	}
	expectError(t, call(h, "POST", "/v1/members", `{"name":"a","email":"a@b.co","temporaryPassword":"temporary-password"}`, auth...), 409, api.CodeEmailTaken)
	expectError(t, call(h, "DELETE", "/v1/invitations/nope", "", auth...), 404, api.CodeNotFound)
}

func TestJoinTransport(t *testing.T) {
	config := workspaceConfig(t, &workspace{})
	config.RegisterLimit = 2
	h := New(config)
	code, _, _ := security.InviteCodes{}.NewToken()
	for _, candidate := range []string{code, "wrong"} {
		body := `{"tenantSlug":"acme","code":"` + candidate + `","name":"Sam","password":"joining-password"}`
		expectError(t, call(h, "POST", "/v1/auth/join", body), 401, api.CodeInvalidInvitation)
	}
	expectError(t, call(h, "POST", "/v1/auth/join", "{}"), 429, api.CodeRateLimited)
}
