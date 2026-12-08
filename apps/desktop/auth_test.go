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

func TestLoginRefreshExpiryAndLogout(t *testing.T) {
	for _, mode := range []string{"success", "invalid", "unavailable", "session-expired", "inbox-expired", "logout-failed", "local-expiry"} {
		t.Run(mode, func(t *testing.T) {
			safe := fixtureSession()
			refreshing := false
			logoutCalls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
				switch r.URL.Path {
				case "/healthz":
					_, _ = w.Write([]byte(`{"status":"ok"}`))
				case "/v1/auth/login":
					var input api.LoginRequest
					_ = json.NewDecoder(r.Body).Decode(&input)
					if input.TenantSlug != "example-workspace" || input.Password != "test-password-only" {
						t.Error("invalid login payload")
					}
					if mode == "invalid" {
						w.WriteHeader(401)
						_, _ = w.Write([]byte(`{"error":{"code":"INVALID_CREDENTIALS","message":"No."}}`))
						return
					}
					if mode == "unavailable" {
						w.WriteHeader(500)
						_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR","message":"No."}}`))
						return
					}
					_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "test-only-secret", User: safe.User, Tenant: safe.Tenant, ExpiresAt: safe.ExpiresAt})
				default:
					if r.Header.Get("Authorization") != "Bearer test-only-secret" {
						t.Error("missing bearer")
					}
					switch r.URL.Path {
					case "/v1/auth/session":
						if refreshing && mode == "session-expired" {
							w.WriteHeader(401)
							_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"Expired."}}`))
							return
						}
						_ = json.NewEncoder(w).Encode(safe)
					case "/v1/fast-track/requests":
						if refreshing && mode == "inbox-expired" {
							w.WriteHeader(401)
							_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"Expired."}}`))
							return
						}
						_, _ = w.Write([]byte(`{"items":[]}`))
					case "/v1/auth/logout":
						logoutCalls++
						if mode == "logout-failed" {
							w.WriteHeader(500)
							_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR","message":"Failed."}}`))
							return
						}
						w.WriteHeader(204)
					default:
						w.WriteHeader(404)
					}
				}
			}))
			defer s.Close()
			a := NewApp()
			a.SetServer(s.URL)
			result := a.Login(api.LoginRequest{TenantSlug: "example-workspace", Email: "alex@example.com", Password: "test-password-only"})
			if mode == "invalid" || mode == "unavailable" {
				if result.Problem == nil || result.Session != nil || a.token != "" {
					t.Fatal("failed login established state")
				}
				return
			}
			if result.Problem != nil || result.Session == nil || a.token == "" {
				t.Fatal("failed login", result.Problem)
			}
			refreshing = true
			if mode == "local-expiry" {
				a.expiresAt = time.Now().Add(-time.Second)
			}
			inbox := a.Inbox()
			result = Result{Problem: inbox.Problem, Session: inbox.Session}
			if mode == "session-expired" || mode == "inbox-expired" || mode == "local-expiry" {
				if result.Problem == nil || result.Problem.Code != api.CodeUnauthenticated || result.Session != nil || a.token != "" {
					t.Fatal("expiry retained auth")
				}
				return
			}
			if result.Problem != nil || result.Session == nil {
				t.Fatal("cannot refresh")
			}
			result = a.Logout()
			if a.token != "" || !a.expiresAt.IsZero() || result.Session != nil || logoutCalls != 1 {
				t.Fatal("logout retained state or missed revocation")
			}
			if (result.Problem != nil) != (mode == "logout-failed") {
				t.Fatal("logout status inaccurate")
			}
			if result.Problem != nil && !strings.Contains(result.Problem.Message, "not confirmed") {
				t.Fatal("failed revocation not disclosed")
			}
			if a.Session().Problem == nil {
				t.Fatal("logout session still authenticated")
			}
			if a.Logout().Problem != nil || logoutCalls != 1 {
				t.Fatal("repeated local logout sent stale token")
			}
		})
	}
}

func TestRedirectCannotForwardBridgeCredentials(t *testing.T) {
	reached := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	a := NewApp()
	a.SetServer(s.URL)
	if a.Login(api.LoginRequest{Password: "test-password-only"}).Problem == nil || a.token != "" || reached {
		t.Fatal("followed credential redirect")
	}
}

func TestRestartAndUnconfiguredActionsAreGuarded(t *testing.T) {
	a := NewApp()
	for _, result := range []Result{a.Login(api.LoginRequest{}), a.Register(api.RegisterRequest{}), a.Session(), {Problem: a.Inbox().Problem}} {
		if result.Problem == nil || result.Session != nil {
			t.Fatal("unconfigured action granted session")
		}
	}
	if a.Logout().Problem != nil {
		t.Fatal("logout without session should be local no-op")
	}
}
