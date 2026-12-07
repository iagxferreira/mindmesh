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

func TestServerSelection(t *testing.T) {
	a := NewApp()
	if a.SetServer("http://example.com").Problem == nil {
		t.Fatal("accepted insecure server")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
		if r.URL.Path != "/healthz" || r.Header.Get("Authorization") != "" {
			t.Error("unsafe health request")
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	if a.SetServer(s.URL).Problem != nil || a.client == nil {
		t.Fatal("cannot select server")
	}
	s.Close()
	if a.SetServer(s.URL).Problem == nil || a.client != nil {
		t.Fatal("retained unavailable client")
	}
}

func fixtureSession() api.Session {
	return api.Session{
		User:      api.User{ID: "7359953b-97d8-41fd-a0c6-9b02f9b47229", TenantID: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7", Name: "Alex Example", Email: "alex@example.com", Role: "admin"},
		Tenant:    api.Tenant{ID: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7", Name: "Example workspace", Slug: "example-workspace"},
		ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// Exercises the real bridge and shared HTTP client, not a mock client.
func TestRegisterValidatesProtectedEndpointsAndHidesSecret(t *testing.T) {
	safe := fixtureSession()
	calls := []string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/v1/auth/register":
			var input api.RegisterRequest
			_ = json.NewDecoder(r.Body).Decode(&input)
			if input.TenantSlug != safe.Tenant.Slug || input.Password != "test-password-only" || r.Header.Get("Authorization") != "" {
				t.Error("wrong registration request")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "test-opaque-secret", User: safe.User, Tenant: safe.Tenant, ExpiresAt: safe.ExpiresAt})
		case "/v1/auth/session":
			if r.Header.Get("Authorization") != "Bearer test-opaque-secret" {
				t.Error("missing session bearer")
			}
			_ = json.NewEncoder(w).Encode(safe)
		case "/v1/fast-track/requests":
			if r.Header.Get("Authorization") != "Bearer test-opaque-secret" {
				t.Error("missing inbox bearer")
			}
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	a := NewApp()
	a.SetServer(s.URL)
	result := a.Register(api.RegisterRequest{TenantName: safe.Tenant.Name, TenantSlug: safe.Tenant.Slug, Name: safe.User.Name, Email: safe.User.Email, Password: "test-password-only"})
	if result.Problem != nil || result.Session == nil || *result.Session != safe || a.token == "" {
		t.Fatalf("registration did not establish safe session: %+v", result.Problem)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "token") || strings.Contains(string(data), "test-opaque-secret") || strings.Contains(string(data), "password") {
		t.Fatal("binding leaked a secret")
	}
	if len(calls) != 4 {
		t.Fatalf("did not validate session + inbox: %v", calls)
	}
	a.SetServer("invalid")
	if a.token != "" || a.client != nil {
		t.Fatal("server change retained session")
	}
	if NewApp().token != "" {
		t.Fatal("new application restored a session")
	}
}

func TestRegistrationFailsClosed(t *testing.T) {
	for _, mode := range []string{"duplicate", "validation", "disabled", "expired", "bad-auth", "wrong-tenant", "null-inbox", "nonempty-inbox", "offline-inbox"} {
		t.Run(mode, func(t *testing.T) {
			safe := fixtureSession()
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
				switch r.URL.Path {
				case "/healthz":
					_, _ = w.Write([]byte(`{"status":"ok"}`))
				case "/v1/auth/register":
					if mode == "duplicate" || mode == "validation" || mode == "disabled" {
						status, code := 409, api.CodeTenantSlugTaken
						if mode == "validation" {
							status, code = 400, api.CodeValidationError
						}
						if mode == "disabled" {
							status, code = 403, api.CodeRegistrationDisabled
						}
						w.WriteHeader(status)
						_ = json.NewEncoder(w).Encode(api.ErrorResponse{Error: api.ErrorDetail{Code: code, Message: "do not reflect test-opaque-secret", Fields: map[string]string{"tenantSlug": "test-opaque-secret"}}})
						return
					}
					if mode == "bad-auth" {
						_, _ = w.Write([]byte(`{}`))
						return
					}
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "test-opaque-secret", User: safe.User, Tenant: safe.Tenant, ExpiresAt: safe.ExpiresAt})
				case "/v1/auth/session":
					if mode == "expired" {
						w.WriteHeader(401)
						_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"Sign in."}}`))
						return
					}
					if mode == "wrong-tenant" {
						safe.User.TenantID = "foreign"
					}
					_ = json.NewEncoder(w).Encode(safe)
				case "/v1/fast-track/requests":
					switch mode {
					case "null-inbox":
						_, _ = w.Write([]byte(`{"items":null}`))
					case "nonempty-inbox":
						_, _ = w.Write([]byte(`{"items":[{}]}`))
					case "offline-inbox":
						w.WriteHeader(500)
						_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR","message":"No."}}`))
					default:
						_, _ = w.Write([]byte(`{"items":[]}`))
					}
				}
			}))
			defer s.Close()
			a := NewApp()
			a.SetServer(s.URL)
			result := a.Register(api.RegisterRequest{})
			if result.Problem == nil || result.Session != nil || a.token != "" {
				t.Fatal("failed registration established session")
			}
			data, _ := json.Marshal(result)
			if strings.Contains(string(data), "test-opaque-secret") {
				t.Fatal("reflected unsafe server error")
			}
		})
	}
}
