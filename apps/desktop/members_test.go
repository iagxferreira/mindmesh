package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

const inviteCode = "mmi_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// fakeMembers follows docs/contracts/fast-track-v1.md part 1.
type fakeMembers struct {
	role       string
	mustChange bool
	fail       map[string]string // "METHOD path" -> error code
	calls      []string
}

func (f *fakeMembers) session() api.Session {
	s := fixtureSession()
	s.User.Role = f.role
	s.MustChangePassword = f.mustChange
	return s
}

func (f *fakeMembers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	f.calls = append(f.calls, call)
	w.Header().Set("Content-Type", "application/json")
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if code := f.fail[call]; code != "" {
		status := map[string]int{api.CodeInvalidCredentials: 401, api.CodeInvalidInvitation: 401, api.CodeUnauthenticated: 401, api.CodeForbidden: 403, api.CodeEmailTaken: 409, api.CodePasswordChange: 403, api.CodeRequestNotOpen: 409}[code]
		reply(status, api.ErrorResponse{Error: api.ErrorDetail{Code: code, Message: "server text " + inviteCode}})
		return
	}
	s := f.session()
	now := time.Now().UTC()
	member := api.Member{ID: s.User.ID, Name: s.User.Name, Email: s.User.Email, Role: f.role, CreatedAt: now}
	invitation := api.Invitation{ID: s.Tenant.ID, Email: "new@example.com", CreatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour)}
	switch call {
	case "GET /healthz":
		reply(200, api.HealthResponse{Status: "ok"})
	case "POST /v1/auth/join", "POST /v1/auth/login":
		status := 200
		if strings.HasSuffix(call, "join") {
			status = 201
		}
		reply(status, api.AuthResponse{Token: "test-secret", User: s.User, Tenant: s.Tenant, ExpiresAt: s.ExpiresAt, MustChangePassword: s.MustChangePassword})
	case "GET /v1/auth/session":
		reply(200, s)
	case "GET /v1/fast-track/requests":
		reply(200, api.InboxResponse{Items: []api.Request{}})
	case "POST /v1/auth/password":
		f.mustChange = false
		w.WriteHeader(204)
	case "GET /v1/members":
		reply(200, api.MemberList{Items: []api.Member{member}})
	case "POST /v1/members":
		reply(201, member)
	case "GET /v1/invitations":
		reply(200, api.InvitationList{Items: []api.Invitation{invitation}})
	case "POST /v1/invitations":
		reply(201, api.CreatedInvitation{Invitation: invitation, Code: inviteCode})
	case "DELETE /v1/invitations/" + invitation.ID:
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func connected(t *testing.T, f http.Handler) *App {
	t.Helper()
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	a := NewApp()
	if p := a.SetServer(s.URL).Problem; p != nil {
		t.Fatal(p)
	}
	return a
}

func TestJoinAsMember(t *testing.T) {
	f := &fakeMembers{role: api.RoleMember}
	a := connected(t, f)
	result := a.Join(api.JoinRequest{TenantSlug: "example-workspace", Code: " " + inviteCode + "\n", Name: "Alex", Password: "test-password-only"})
	if result.Problem != nil || result.Session == nil || result.Session.User.Role != api.RoleMember || a.token == "" {
		t.Fatalf("join: %+v", result.Problem)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "test-secret") || strings.Contains(string(data), "mmi_") {
		t.Fatal("secret in binding result")
	}
	f.fail = map[string]string{"POST /v1/auth/join": api.CodeInvalidInvitation}
	result = a.Join(api.JoinRequest{})
	data, _ = json.Marshal(result)
	if result.Problem == nil || result.Problem.Code != api.CodeInvalidInvitation || a.token != "" || strings.Contains(string(data), "mmi_") {
		t.Fatalf("invalid invitation: %s", data)
	}
}

func TestForcedPasswordChange(t *testing.T) {
	f := &fakeMembers{role: api.RoleMember, mustChange: true}
	a := connected(t, f)
	result := a.Login(api.LoginRequest{})
	if result.Problem != nil || !result.Session.MustChangePassword {
		t.Fatalf("login: %+v", result.Problem)
	}
	if got := a.Inbox(); got.Problem != nil || !got.Session.MustChangePassword {
		t.Fatalf("restricted session: %+v", got.Problem)
	}
	for _, call := range f.calls {
		if strings.Contains(call, "fast-track") {
			t.Fatal("called a blocked endpoint")
		}
	}
	f.fail = map[string]string{"POST /v1/auth/password": api.CodeInvalidCredentials}
	if got := a.ChangePassword(api.ChangePasswordRequest{}); got.Problem == nil || got.Problem.Code != api.CodeInvalidCredentials || a.token == "" {
		t.Fatal("a wrong current password must keep the session")
	}
	f.fail = nil
	if got := a.ChangePassword(api.ChangePasswordRequest{}); got.Problem != nil || got.Session.MustChangePassword {
		t.Fatalf("change: %+v", got.Problem)
	}
}

func TestTeamAdministration(t *testing.T) {
	f := &fakeMembers{role: api.RoleAdmin}
	a := connected(t, f)
	if a.Team().Problem == nil || a.CreateMember(api.CreateMemberRequest{}).Problem == nil {
		t.Fatal("unauthenticated administration")
	}
	a.Login(api.LoginRequest{})
	team := a.Team()
	if team.Problem != nil || len(team.Members) != 1 || len(team.Invitations) != 1 {
		t.Fatalf("team: %+v", team.Problem)
	}
	if p := a.CreateMember(api.CreateMemberRequest{}).Problem; p != nil {
		t.Fatal(p)
	}
	invite := a.CreateInvitation(api.CreateInvitationRequest{Email: "new@example.com"})
	if invite.Problem != nil || invite.Code != inviteCode {
		t.Fatalf("invite: %+v", invite.Problem)
	}
	if p := a.RevokeInvitation(invite.ID).Problem; p != nil {
		t.Fatal(p)
	}
	if a.RevokeInvitation("../members").Problem == nil {
		t.Fatal("accepted a path as an ID")
	}
	for call, code := range map[string]string{"POST /v1/members": api.CodeEmailTaken, "GET /v1/members": api.CodeForbidden} {
		f.fail = map[string]string{call: code}
		var problem *Problem
		if code == api.CodeEmailTaken {
			problem = a.CreateMember(api.CreateMemberRequest{}).Problem
		} else {
			problem = a.Team().Problem
		}
		if problem == nil || problem.Code != code || a.token == "" {
			t.Fatalf("%s: %+v", code, problem)
		}
	}
	f.fail = map[string]string{"GET /v1/members": api.CodeUnauthenticated}
	if a.Team().Problem == nil || a.token != "" {
		t.Fatal("revoked session retained")
	}
}
