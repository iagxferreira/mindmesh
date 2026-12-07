package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

func TestServerURLValidation(t *testing.T) {
	for _, raw := range []string{"https://mindmesh.example", "http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080", "https://example.com/team"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := New(raw); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, raw := range []string{"", "localhost:8080", "http://example.com", "file:///etc/passwd", "https://u:p@example.com", "https://example.com?q=secret", "https://example.com#fragment", "http://localhost.evil.example"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := New(raw); err == nil {
				t.Fatal("accepted unsafe URL")
			}
		})
	}
}

func TestAuthAndProtectedCalls(t *testing.T) {
	expires := time.Now().UTC().Add(24 * time.Hour)
	session := api.Session{
		User:   api.User{ID: "7359953b-97d8-41fd-a0c6-9b02f9b47229", TenantID: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7", Name: "Iago", Email: "iago@example.com", Role: "admin"},
		Tenant: api.Tenant{ID: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7", Name: "Acme", Slug: "acme"}, ExpiresAt: expires,
	}
	calls := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/auth/register":
			var input api.RegisterRequest
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.TenantSlug != "acme" {
				t.Error("invalid registration payload", err)
			}
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
				t.Error("unexpected registration method or token")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "secret", User: session.User, Tenant: session.Tenant, ExpiresAt: expires})
		case "/v1/auth/login":
			if r.Method != http.MethodPost {
				t.Error("login must POST")
			}
			_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "secret", User: session.User, Tenant: session.Tenant, ExpiresAt: expires})
		default:
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Error("missing bearer token")
			}
			switch r.URL.Path {
			case "/v1/auth/session":
				_ = json.NewEncoder(w).Encode(session)
			case "/v1/fast-track/requests":
				_, _ = w.Write([]byte(`{"items":[]}`))
			case "/v1/auth/logout":
				if r.Method != http.MethodPost {
					t.Error("logout must POST")
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}
	}))
	defer server.Close()
	c, _ := New(server.URL)
	ctx := context.Background()
	auth, err := c.Register(ctx, api.RegisterRequest{TenantSlug: "acme"})
	if err != nil || auth.Token != "secret" || auth.Session() != session {
		t.Fatalf("register: %v %+v", err, auth.Session())
	}
	if _, err := c.Login(ctx, api.LoginRequest{TenantSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	safe, err := c.Session(ctx, auth.Token)
	if err != nil || safe != session {
		t.Fatalf("session: %v %+v", err, safe)
	}
	data, _ := json.Marshal(safe)
	if strings.Contains(string(data), "token") || strings.Contains(string(data), "secret") {
		t.Fatal("safe metadata leaked token")
	}
	inbox, err := c.Inbox(ctx, auth.Token)
	if err != nil || inbox.Items == nil || len(inbox.Items) != 0 {
		t.Fatalf("inbox: %v %+v", err, inbox)
	}
	if err := c.Logout(ctx, auth.Token); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 {
		t.Fatalf("expected five endpoints; got %v", calls)
	}
}

func TestSafeAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"INVALID_CREDENTIALS","message":"Invalid credentials"}}`))
	}))
	defer server.Close()
	c, _ := New(server.URL)
	_, err := c.Login(context.Background(), api.LoginRequest{})
	var problem *APIError
	if !errors.As(err, &problem) || problem.Status != 401 || problem.Detail.Code != api.CodeInvalidCredentials {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestRedirectDoesNotForwardCredentials(t *testing.T) {
	reached := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	c, _ := New(server.URL)
	if _, err := c.Login(context.Background(), api.LoginRequest{Password: "sensitive-password"}); err == nil || reached {
		t.Fatal("redirect was accepted or forwarded credentials")
	}
}

func TestMalformedAndOversizedResponses(t *testing.T) {
	for _, payload := range []string{"not json", strings.Repeat("x", maxResponseBytes+1)} {
		t.Run(string(rune(len(payload)%26+'a')), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(payload))
			}))
			defer server.Close()
			c, _ := New(server.URL)
			if _, err := c.Session(context.Background(), "secret"); err == nil {
				t.Fatal("accepted invalid response")
			}
		})
	}
}

func TestCancelledContext(t *testing.T) {
	c, _ := New("http://127.0.0.1:1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Health(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("context cancellation lost: %v", err)
	}
}
