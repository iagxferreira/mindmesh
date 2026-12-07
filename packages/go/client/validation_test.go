package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

func TestRejectUnexpectedSuccessStatus(t *testing.T) {
	tests := []struct {
		name string
		call func(*Client) error
		code int
		body string
	}{
		{"logout-200-error-envelope", func(c *Client) error { return c.Logout(context.Background(), "secret") }, 200, `{"error":{"code":"INTERNAL_ERROR"}}`},
		{"logout-202", func(c *Client) error { return c.Logout(context.Background(), "secret") }, 202, ""},
		{"register-200", func(c *Client) error { _, e := c.Register(context.Background(), api.RegisterRequest{}); return e }, 200, "{}"},
		{"login-201", func(c *Client) error { _, e := c.Login(context.Background(), api.LoginRequest{}); return e }, 201, "{}"},
		{"session-204", func(c *Client) error { _, e := c.Session(context.Background(), "secret"); return e }, 204, ""},
		{"inbox-201", func(c *Client) error { _, e := c.Inbox(context.Background(), "secret"); return e }, 201, `{"items":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			c, _ := New(server.URL)
			if err := tt.call(c); err == nil {
				t.Fatal("accepted unexpected success status")
			}
		})
	}
}

func TestRejectIncompleteResponseShapes(t *testing.T) {
	for _, body := range []string{"{}", "null", `{"error":{"code":"INTERNAL_ERROR"}}`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/auth/register" {
					w.WriteHeader(http.StatusCreated)
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			c, _ := New(server.URL)
			ctx := context.Background()
			auth, err := c.Register(ctx, api.RegisterRequest{})
			if err == nil || auth.Token != "" {
				t.Fatal("registration accepted malformed metadata or returned partial secrets")
			}
			if auth, err = c.Login(ctx, api.LoginRequest{}); err == nil || auth.Token != "" {
				t.Fatal("login accepted malformed metadata or returned partial secrets")
			}
			if _, err := c.Session(ctx, "secret"); err == nil {
				t.Fatal("session accepted malformed metadata")
			}
			if _, err := c.Inbox(ctx, "secret"); err == nil {
				t.Fatal("inbox accepted malformed metadata")
			}
			if err := c.Health(ctx); err == nil {
				t.Fatal("health accepted malformed metadata")
			}
		})
	}
}

func validAuthFixture() api.AuthResponse {
	const tenantID = "8bc90df0-1d16-46a3-8beb-60d76eb45ec7"
	return api.AuthResponse{
		Token: "opaque-token",
		User: api.User{
			ID: "7359953b-97d8-41fd-a0c6-9b02f9b47229", TenantID: tenantID,
			Name: "Alex", Email: "alex@example.com", Role: "admin",
		},
		Tenant:    api.Tenant{ID: tenantID, Name: "Example", Slug: "example"},
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}
}

func TestRejectInvalidAuthMetadata(t *testing.T) {
	changes := map[string]func(*api.AuthResponse){
		"missing-token":  func(a *api.AuthResponse) { a.Token = "" },
		"invalid-token":  func(a *api.AuthResponse) { a.Token = "bad\r\ntoken" },
		"missing-expiry": func(a *api.AuthResponse) { a.ExpiresAt = time.Time{} },
		"expired":        func(a *api.AuthResponse) { a.ExpiresAt = time.Now().Add(-time.Hour) },
		"foreign-user":   func(a *api.AuthResponse) { a.User.TenantID = "4e6825fb-f4ca-4a89-8fc0-a3d235087d63" },
		"invalid-id":     func(a *api.AuthResponse) { a.User.ID = "not-a-uuid" },
		"missing-role":   func(a *api.AuthResponse) { a.User.Role = "" },
		"invalid-role":   func(a *api.AuthResponse) { a.User.Role = "superadmin" },
		"missing-name":   func(a *api.AuthResponse) { a.User.Name = "" },
		"missing-email":  func(a *api.AuthResponse) { a.User.Email = "" },
		"missing-tenant": func(a *api.AuthResponse) { a.Tenant.Name = "" },
		"invalid-slug":   func(a *api.AuthResponse) { a.Tenant.Slug = "Invalid Slug" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			fixture := validAuthFixture()
			change(&fixture)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(fixture)
			}))
			defer server.Close()
			c, _ := New(server.URL)
			response, err := c.Login(context.Background(), api.LoginRequest{})
			if err == nil || response.Token != "" {
				t.Fatal("accepted invalid metadata or returned partial secrets")
			}
		})
	}
}

func TestRejectInvalidInbox(t *testing.T) {
	for _, body := range []string{`{"items":null}`, `{"items":[{}]}`, `{"items":[],"unexpected":true}`, `{"items":[]} {}`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			c, _ := New(server.URL)
			if _, err := c.Inbox(context.Background(), "secret"); err == nil {
				t.Fatal("accepted invalid inbox")
			}
		})
	}
}

func TestRejectNonJSONSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()
	c, _ := New(server.URL)
	if _, err := c.Inbox(context.Background(), "secret"); err == nil {
		t.Fatal("accepted non-JSON success")
	}
}
