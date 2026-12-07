package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

type fakeStore struct {
	calls int
	err   error
}

func (f *fakeStore) RegisterTenant(_ context.Context, n usecase.NewTenant) (usecase.Account, error) {
	f.calls++
	return usecase.Account{
		Tenant: usecase.Tenant{ID: "t", Name: n.TenantName, Slug: n.TenantSlug},
		User:   usecase.User{ID: "u", TenantID: "t", Name: n.UserName, Email: n.Email, Role: "admin"},
	}, f.err
}

type fakeCrypto struct{}

func (fakeCrypto) Hash(context.Context, string) (string, error) { return "stored-hash", nil }
func (fakeCrypto) NewToken() (string, []byte, error)            { return "secret-token", []byte("d"), nil }

var clock = func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }

func testConfig(store *fakeStore) Config {
	return Config{
		Register:      &usecase.RegisterTenant{Enabled: true, Tenants: store, Passwords: fakeCrypto{}, Tokens: fakeCrypto{}, Now: clock},
		Ready:         func(context.Context) error { return nil },
		RegisterLimit: 1000,
		Now:           clock,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

const validBody = `{"tenantName":"Acme","tenantSlug":"acme","name":"Alex","email":"alex@example.com","password":"example-only-password"}`

func call(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func expectError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) api.ErrorDetail {
	t.Helper()
	var problem api.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || w.Code != status || problem.Error.Code != code {
		t.Fatalf("want %d %s, got %d %s", status, code, w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable error")
	}
	return problem.Error
}

func TestRegisterResponseShape(t *testing.T) {
	w := call(New(testConfig(&fakeStore{})), "POST", "/v1/auth/register", validBody)
	want := `{"token":"secret-token","expiresAt":"2026-12-08T12:00:00Z","user":{"id":"u","tenantId":"t","name":"Alex","email":"alex@example.com","role":"admin"},"tenant":{"id":"t","name":"Acme","slug":"acme"},"mustChangePassword":false}`
	if w.Code != 201 || strings.TrimSpace(w.Body.String()) != want ||
		w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRegisterRejectsBadTransport(t *testing.T) {
	store := &fakeStore{}
	h := New(testConfig(store))
	for _, body := range []string{
		"", "{", "null", "[]", `"x"`, validBody + validBody, validBody + "x",
		strings.Replace(validBody, `"name"`, `"Name"`, 1),
		strings.Replace(validBody, `{`, `{"tenantId":"x",`, 1),
		strings.Replace(validBody, `{`, `{"name":"x",`, 1),
		strings.Replace(validBody, `"Alex"`, `null`, 1),
		strings.Replace(validBody, `"Alex"`, `7`, 1),
		strings.Replace(validBody, `Alex`, "\xff", 1),
		strings.Replace(validBody, `Alex`, `\ud800`, 1),
	} {
		w := call(h, "POST", "/v1/auth/register", body, "Content-Type", "application/json")
		expectError(t, w, 400, api.CodeValidationError)
	}
	for _, media := range []string{"", "text/plain", "application/json; charset=latin1"} {
		r := httptest.NewRequest("POST", "/v1/auth/register", strings.NewReader(validBody))
		r.Header.Set("Content-Type", media)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		expectError(t, w, 415, api.CodeValidationError)
	}
	large := strings.Replace(validBody, "Alex", strings.Repeat("a", maxBodyBytes), 1)
	expectError(t, call(h, "POST", "/v1/auth/register", large), 413, api.CodeValidationError)
	expectError(t, call(h, "POST", "/v1/auth/register?tenant=x", validBody), 400, api.CodeValidationError)
	expectError(t, call(h, "POST", "/v1/auth/register?", validBody), 400, api.CodeValidationError)
	if store.calls != 0 {
		t.Fatal("rejected request reached storage")
	}
}

func TestRegisterErrorsAreSafe(t *testing.T) {
	invalid := strings.Replace(validBody, "example-only-password", "hunter2", 1)
	w := call(New(testConfig(&fakeStore{})), "POST", "/v1/auth/register", invalid)
	if expectError(t, w, 400, api.CodeValidationError).Fields["password"] == "" || strings.Contains(w.Body.String(), "hunter2") {
		t.Fatal(w.Body)
	}
	w = call(New(testConfig(&fakeStore{err: usecase.ErrSlugTaken})), "POST", "/v1/auth/register", validBody)
	if expectError(t, w, 409, api.CodeTenantSlugTaken).Fields["tenantSlug"] == "" {
		t.Fatal(w.Body)
	}
	w = call(New(testConfig(&fakeStore{err: errors.New("pq: secret detail")})), "POST", "/v1/auth/register", validBody)
	expectError(t, w, 500, api.CodeInternalError)
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatal("leaked internal error")
	}
	config := testConfig(&fakeStore{})
	config.Register.Enabled = false
	expectError(t, call(New(config), "POST", "/v1/auth/register", validBody), 403, api.CodeRegistrationDisabled)
}

func TestRegisterRateLimit(t *testing.T) {
	now := clock()
	config := testConfig(&fakeStore{})
	config.RegisterLimit = 2
	config.Now = func() time.Time { return now }
	h := New(config)
	for range 2 {
		if w := call(h, "POST", "/v1/auth/register", validBody); w.Code != 201 {
			t.Fatal(w.Code)
		}
	}
	// Forwarding headers cannot select another bucket.
	w := call(h, "POST", "/v1/auth/register", validBody, "X-Forwarded-For", "10.9.9.9")
	expectError(t, w, 429, api.CodeRateLimited)
	if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
		t.Fatal(w.Header().Get("Retry-After"))
	}
	now = now.Add(time.Minute)
	if w := call(h, "POST", "/v1/auth/register", validBody); w.Code != 201 {
		t.Fatal(w.Code)
	}
}

func TestLimiterBoundsClients(t *testing.T) {
	l := newLimiter(1, clock)
	for i := range maxClients + 100 {
		l.allow(strconv.Itoa(i))
	}
	if len(l.clients) > maxClients+1 {
		t.Fatal(len(l.clients))
	}
	if clientKey("[2001:db8::1]:5") != clientKey("[2001:db8::2]:6") || clientKey("192.0.2.1:5") != "192.0.2.1" {
		t.Fatal("unexpected client keys")
	}
}

func TestHealthAndReadiness(t *testing.T) {
	config := testConfig(&fakeStore{})
	config.Ready = func(context.Context) error { return errors.New("dial tcp db:5432 refused") }
	h := New(config)
	if w := call(h, "GET", "/healthz", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"status":"ok"}` {
		t.Fatal(w.Code, w.Body)
	}
	w := call(h, "GET", "/readyz", "")
	expectError(t, w, 503, api.CodeNotReady)
	if strings.Contains(w.Body.String(), "5432") {
		t.Fatal("leaked dependency detail")
	}
	if w := call(New(testConfig(&fakeStore{})), "GET", "/readyz", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
}
