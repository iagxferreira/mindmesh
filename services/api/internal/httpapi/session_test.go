package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

type sessions struct {
	err     error
	lookups int
}

func (s *sessions) FindSession(context.Context, []byte) (usecase.Session, error) {
	s.lookups++
	return usecase.Session{ExpiresAt: clock().Add(time.Hour)}, s.err
}
func (s *sessions) RevokeSession(context.Context, []byte) (bool, error) {
	s.lookups++
	return s.err == nil, nil
}
func (s *sessions) FindCredentials(context.Context, string, string) (usecase.Credentials, error) {
	return usecase.Credentials{}, usecase.ErrInvalidCredentials
}
func (s *sessions) IssueSession(context.Context, usecase.Credentials, []byte, time.Time) (usecase.Account, error) {
	return usecase.Account{}, errors.New("unreachable")
}

type verifier struct{ fakeCrypto }

func (verifier) Verify(context.Context, string, string) (bool, error) { return false, nil }

func sessionConfig(t *testing.T, store *sessions) Config {
	t.Helper()
	config := testConfig(&fakeStore{})
	login, err := usecase.NewLogin(context.Background(), store, verifier{}, fakeCrypto{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	config.Login, config.LoginLimit = login, 1
	config.Session = &usecase.GetSession{Sessions: store, Tokens: security.Tokens{}, Now: clock}
	config.Logout = &usecase.Logout{Sessions: store, Tokens: security.Tokens{}}
	config.Inbox = &usecase.ListFastTrackRequests{Sessions: config.Session, Requests: &requestStore{}, Now: clock}
	return config
}

var protectedRoutes = [][2]string{{"GET", "/v1/auth/session"}, {"POST", "/v1/auth/logout"}, {"GET", "/v1/fast-track/requests"}}

func TestProtectedRoutes(t *testing.T) {
	token, _, _ := security.Tokens{}.NewToken()
	store := &sessions{}
	h := New(sessionConfig(t, store))
	for _, route := range protectedRoutes {
		for _, headers := range [][]string{
			nil,
			{"Authorization", token},
			{"Authorization", "bearer " + token},
			{"Authorization", "Basic " + token},
			{"Authorization", "Bearer  " + token},
			{"Authorization", "Bearer short"},
			{"Authorization", "Bearer " + token, "Authorization", "Bearer " + token},
			{"Cookie", "token=" + token},
		} {
			expectError(t, call(h, route[0], route[1], "", headers...), 401, api.CodeUnauthenticated)
		}
	}
	if store.lookups != 0 {
		t.Fatal("unauthenticated requests reached storage")
	}
	// Authenticated callers get validation errors; gated routes look up the
	// session first.
	for _, route := range protectedRoutes {
		bearer := []string{"Authorization", "Bearer " + token}
		expectError(t, call(h, route[0], route[1]+"?tenantId=x", "", bearer...), 400, api.CodeValidationError)
		expectError(t, call(h, route[0], route[1], `{"tenantId":"x"}`, bearer...), 400, api.CodeValidationError)
	}
	bearer := []string{"Authorization", "Bearer " + token}
	if w := call(h, "GET", "/v1/fast-track/requests", "", bearer...); w.Code != 200 ||
		strings.TrimSpace(w.Body.String()) != `{"items":[]}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(h, "POST", "/v1/auth/logout", "", bearer...); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(h, "GET", "/v1/auth/session", "", bearer...); w.Code != 200 || strings.Contains(w.Body.String(), "token") {
		t.Fatal(w.Code, w.Body)
	}
	store.err = errors.New("database down")
	for _, route := range [][2]string{{"GET", "/v1/auth/session"}, {"GET", "/v1/fast-track/requests"}} {
		expectError(t, call(h, route[0], route[1], "", bearer...), 500, api.CodeInternalError)
	}
}

func TestLoginErrorsAndRateLimit(t *testing.T) {
	h := New(sessionConfig(t, &sessions{}))
	body := `{"tenantSlug":"acme","email":"alex@example.com","password":"example-only-password"}`
	w := call(h, "POST", "/v1/auth/login", body)
	if expectError(t, w, 401, api.CodeInvalidCredentials).Fields != nil {
		t.Fatal("field hint on credential failure")
	}
	expectError(t, call(h, "POST", "/v1/auth/login", body), 429, api.CodeRateLimited)
}
