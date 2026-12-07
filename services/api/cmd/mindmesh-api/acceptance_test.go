package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

// startServer runs the real serve command and returns a stop function.
func startServer(t *testing.T, values map[string]string) (*client.Client, string, func()) {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	_ = probe.Close()
	values["MINDMESH_LISTEN_ADDR"] = address
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, []string{"serve"}, env(values)) }()
	c, err := client.New("http://" + address)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); c.Health(ctx) != nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("server did not start")
		}
	}
	return c, address, func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}
}

func code(err error) string {
	var problem *client.APIError
	if errors.As(err, &problem) {
		return problem.Detail.Code
	}
	return ""
}

func TestRealHTTPAndPostgres(t *testing.T) {
	db := pgtest.New(t)
	values := map[string]string{"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true"}
	c, address, stop := startServer(t, values)
	ctx := context.Background()
	if err := healthcheck(ctx, env(values)); err != nil {
		t.Fatal(err)
	}

	register := func(slug, password string) api.AuthResponse {
		t.Helper()
		auth, err := c.Register(ctx, api.RegisterRequest{TenantName: slug, TenantSlug: slug, Name: "Alex", Email: "Alex@Example.com", Password: password})
		if err != nil {
			t.Fatal(err)
		}
		return auth
	}
	a, b := register("alpha", "alpha-only-password"), register("bravo", "bravo-only-password")
	if a.User.Email != b.User.Email || a.User.ID == b.User.ID || a.Tenant.ID == b.Tenant.ID || a.User.TenantID != a.Tenant.ID {
		t.Fatal("accounts are not independent")
	}
	_, err := c.Register(ctx, api.RegisterRequest{TenantName: "x", TenantSlug: "alpha", Name: "x", Email: "x@example.com", Password: "another-password"})
	if code(err) != api.CodeTenantSlugTaken {
		t.Fatal(err)
	}

	// A foreign tenant header cannot change identity.
	request, _ := http.NewRequest("GET", "http://"+address+"/v1/auth/session", nil)
	request.Header.Set("Authorization", "Bearer "+a.Token)
	request.Header.Set("X-Tenant-ID", b.Tenant.ID)
	session, err := c.Session(ctx, a.Token)
	if err != nil || session.Tenant != a.Tenant || session.User != a.User || !session.ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatal(session, err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 2048)
	n, _ := response.Body.Read(body)
	_ = response.Body.Close()
	if !strings.Contains(string(body[:n]), a.Tenant.ID) || strings.Contains(string(body[:n]), b.Tenant.ID) {
		t.Fatal("tenant override was honored")
	}

	if inbox, err := c.Inbox(ctx, a.Token); err != nil || inbox.Items == nil || len(inbox.Items) != 0 {
		t.Fatal(inbox, err)
	}
	if err := c.Logout(ctx, a.Token); err != nil {
		t.Fatal(err)
	}
	_, sessionErr := c.Session(ctx, a.Token)
	_, inboxErr := c.Inbox(ctx, a.Token)
	for _, err := range []error{sessionErr, inboxErr, c.Logout(ctx, a.Token)} {
		if code(err) != api.CodeUnauthenticated {
			t.Fatal(err)
		}
	}
	for _, in := range []api.LoginRequest{
		{TenantSlug: "alpha", Email: "alex@example.com", Password: "bravo-only-password"},
		{TenantSlug: "bravo", Email: "alex@example.com", Password: "alpha-only-password"},
		{TenantSlug: "nobody", Email: "alex@example.com", Password: "alpha-only-password"},
		{TenantSlug: "alpha", Email: "nobody@example.com", Password: "alpha-only-password"},
	} {
		if _, err := c.Login(ctx, in); code(err) != api.CodeInvalidCredentials {
			t.Fatal(in.TenantSlug, err)
		}
	}
	again, err := c.Login(ctx, api.LoginRequest{TenantSlug: "alpha", Email: " ALEX@example.com ", Password: "alpha-only-password"})
	if err != nil || again.Token == a.Token || again.User != a.User || again.Tenant != a.Tenant {
		t.Fatal(err)
	}

	// Persisted sessions and accounts survive a server restart.
	stop()
	c, _, stop = startServer(t, values)
	defer stop()
	for token, tenant := range map[string]api.Tenant{again.Token: a.Tenant, b.Token: b.Tenant} {
		if session, err := c.Session(ctx, token); err != nil || session.Tenant != tenant {
			t.Fatal(session, err)
		}
	}
}

func TestPrivilegedCredentialIsNeverReady(t *testing.T) {
	db := pgtest.New(t)
	values := map[string]string{"DATABASE_URL": db.AdminURL, "MINDMESH_REGISTRATION_ENABLED": "true"}
	c, _, stop := startServer(t, values)
	defer stop()
	if healthcheck(context.Background(), env(values)) == nil {
		t.Fatal("ready with a superuser")
	}
	_, err := c.Register(context.Background(), api.RegisterRequest{TenantName: "x", TenantSlug: "xyz", Name: "x", Email: "x@example.com", Password: "another-password"})
	if code(err) != api.CodeInternalError {
		t.Fatal(err)
	}
}
