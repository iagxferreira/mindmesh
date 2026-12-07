package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"mindmesh.local/shared/api"
)

// Explicitly opt in against an isolated API: creates a uniquely named workspace.
// This is real bridge + shared client + HTTP API evidence, not native IPC.
func TestLiveAPIRegistrationLoginLogout(t *testing.T) {
	server := os.Getenv("MINDMESH_DESKTOP_TEST_URL")
	if server == "" {
		t.Skip("set MINDMESH_DESKTOP_TEST_URL to an isolated API with registration enabled")
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal("cannot generate isolated test identity")
	}
	suffix := hex.EncodeToString(random)
	input := api.RegisterRequest{TenantName: "Desktop acceptance", TenantSlug: "desktop-" + suffix, Name: "Desktop acceptance", Email: "desktop@example.test", Password: suffix}
	a := NewApp()
	if a.SetServer(server).Problem != nil {
		t.Fatal("cannot connect to isolated API")
	}
	registered := a.Register(input)
	if registered.Problem != nil || registered.Session == nil || registered.Session.Tenant.Slug != input.TenantSlug {
		t.Fatal("registration or protected validation failed")
	}
	oldToken := a.token
	if a.Logout().Problem != nil || a.token != "" {
		t.Fatal("logout failed")
	}
	if _, err := a.client.Session(a.ctx, oldToken); err == nil {
		t.Fatal("revoked session still accepted")
	}
	if a.Session().Problem == nil {
		t.Fatal("local session survived logout")
	}
	loggedIn := a.Login(api.LoginRequest{TenantSlug: input.TenantSlug, Email: input.Email, Password: input.Password})
	if loggedIn.Problem != nil || loggedIn.Session == nil || loggedIn.Session.User.ID != registered.Session.User.ID {
		t.Fatal("login identity/protected validation failed")
	}
	if a.Inbox().Problem != nil {
		t.Fatal("authenticated inbox failed")
	}
	if a.Logout().Problem != nil {
		t.Fatal("final revocation failed")
	}
	if NewApp().token != "" {
		t.Fatal("new bridge restored a token")
	}
}
