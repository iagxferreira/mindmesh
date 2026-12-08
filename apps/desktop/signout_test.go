package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

// A manual sign out must not queue behind an automatic inbox refresh. The
// server holds the session request open, so only cancellation (or not taking
// the bridge lock) lets logout finish. Its eventual reply must not restore the
// signed-out session or carry the token anywhere.
func TestLogoutDoesNotWaitForInFlightRefresh(t *testing.T) {
	safe := fixtureSession()
	slow := make(chan struct{})
	refreshStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRefresh := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseRefresh()

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json") // the shared client requires JSON
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/v1/auth/login":
			_ = json.NewEncoder(w).Encode(api.AuthResponse{Token: "test-only-secret", User: safe.User, Tenant: safe.Tenant, ExpiresAt: safe.ExpiresAt})
		case "/v1/auth/session":
			select {
			case <-slow:
				select {
				case refreshStarted <- struct{}{}:
				default:
				}
				<-release
			default:
			}
			_ = json.NewEncoder(w).Encode(safe)
		case "/v1/fast-track/requests":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()

	a := NewApp()
	if problem := a.SetServer(s.URL).Problem; problem != nil {
		t.Fatal(problem)
	}
	if result := a.Login(api.LoginRequest{}); result.Problem != nil || a.token == "" {
		t.Fatalf("login: %+v", result.Problem)
	}
	close(slow) // only the automatic refresh below is held open

	refreshed := make(chan InboxResult, 1)
	go func() { refreshed <- a.Inbox() }()
	select {
	case <-refreshStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh never reached the server")
	}

	signedOut := make(chan Result, 1)
	go func() { signedOut <- a.Logout() }()
	var logout Result
	select {
	case logout = <-signedOut:
	case <-time.After(2 * time.Second):
		releaseRefresh()
		<-refreshed
		t.Fatal("sign out waited for the in-flight refresh")
	}
	if logout.Problem != nil {
		t.Fatalf("sign out: %+v", logout.Problem)
	}
	if a.token != "" || !a.expiresAt.IsZero() {
		t.Fatal("sign out retained the session")
	}

	releaseRefresh()
	late := <-refreshed
	if late.Session != nil || late.Problem == nil || late.Problem.Code != api.CodeUnauthenticated {
		t.Fatalf("late refresh restored a session: %+v", late)
	}
	data, _ := json.Marshal(late)
	if strings.Contains(string(data), "test-only-secret") {
		t.Fatal("late refresh exposed the token")
	}
	if a.token != "" || a.Session().Problem == nil {
		t.Fatal("session survived sign out")
	}
}
