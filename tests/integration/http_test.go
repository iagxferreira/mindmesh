package acceptance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

const passwordA = "qa-password-alpha-2026"
const passwordB = "qa-password-bravo-2026"

type harness struct {
	base string
	http *http.Client
	api  *client.Client
}

func live(t *testing.T) *harness {
	t.Helper()
	if os.Getenv("MINDMESH_ACCEPTANCE") != "isolated" {
		t.Skip("live mutations disabled: set MINDMESH_ACCEPTANCE=isolated for a disposable deployment")
	}
	base := strings.TrimRight(os.Getenv("MINDMESH_API_URL"), "/")
	if base == "" {
		t.Fatal("MINDMESH_API_URL required")
	}
	c, err := client.New(base)
	if err != nil {
		t.Fatal("invalid API URL (details withheld)")
	}
	return &harness{base: base, api: c, http: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func uniqueSlug() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("cannot generate isolated fixture identifier")
	}
	return "qa-" + hex.EncodeToString(b[:])
}

func input(slug, password string) api.RegisterRequest {
	return api.RegisterRequest{TenantName: " QA workspace ", TenantSlug: slug, Name: " QA Admin ", Email: " QA.User@Example.com ", Password: password}
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic("cannot encode fixture")
	}
	return string(b)
}

// Never print raw bodies, headers, URLs, tokens, credentials, or DB errors.
func (h *harness) request(t *testing.T, method, path, body, token string, headers http.Header) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, h.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal("cannot construct request")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, values := range headers {
		req.Header.Del(k)
		for _, value := range values {
			req.Header.Add(k, value)
		}
	}
	res, err := h.http.Do(req)
	if err != nil {
		t.Fatal("HTTP transport failed (details withheld)")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		t.Fatal("response unreadable or oversized")
	}
	if token != "" && bytes.Contains(data, []byte(token)) {
		t.Error("protected response leaked its bearer token")
	}
	for _, values := range res.Header {
		for _, value := range values {
			if (token != "" && strings.Contains(value, token)) ||
				strings.Contains(value, passwordA) || strings.Contains(value, passwordB) {
				t.Error("response header leaked a credential")
			}
		}
	}
	return res.StatusCode, res.Header, data
}

func strict(t *testing.T, data []byte, target any) {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		t.Fatal("response violates JSON schema (details withheld)")
	}
	if d.Decode(new(any)) != io.EOF {
		t.Fatal("response contains trailing JSON")
	}
}

func errorBody(t *testing.T, status int, headers http.Header, data []byte, want int, code string) api.ErrorDetail {
	t.Helper()
	if status != want {
		t.Fatalf("HTTP status: got %d want %d", status, want)
	}
	if !strings.HasPrefix(headers.Get("Content-Type"), "application/json") {
		t.Error("error response is not application/json")
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Error("auth error lacks no-store")
	}
	var p api.ErrorResponse
	strict(t, data, &p)
	if p.Error.Code != code || p.Error.Message == "" {
		t.Error("wrong error code or missing message")
	}
	if code != api.CodeValidationError && code != api.CodeTenantSlugTaken && p.Error.Fields != nil {
		t.Error("non-validation response contains field hints")
	}
	for _, secret := range []string{passwordA, passwordB, "password_hash", "token_hash", "SQLSTATE", "postgres://"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Error("error response contains sensitive data")
		}
	}
	return p.Error
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func checkSession(t *testing.T, s api.Session, slug string) {
	t.Helper()
	if !uuidPattern.MatchString(s.User.ID) || !uuidPattern.MatchString(s.Tenant.ID) ||
		s.User.TenantID != s.Tenant.ID || s.Tenant.Slug != slug ||
		s.User.Name != "QA Admin" || s.Tenant.Name != "QA workspace" ||
		s.User.Email != "qa.user@example.com" || s.User.Role != "admin" {
		t.Error("incorrect or unsafe session metadata")
	}
	// Allow 60s clock skew; this is not a substitute for a server-clock unit test.
	ttl := time.Until(s.ExpiresAt)
	if ttl < 24*time.Hour-time.Minute || ttl > 24*time.Hour+time.Minute {
		t.Error("expiry is not fixed 24 hours (check host/server clock skew)")
	}
}

func register(t *testing.T, h *harness, slug, password string) api.AuthResponse {
	t.Helper()
	status, hdr, data := h.request(t, "POST", "/v1/auth/register", encode(input(slug, password)), "", nil)
	if status != 201 {
		t.Fatalf("registration status %d, want 201 (rate limits must be configured for suite)", status)
	}
	var a api.AuthResponse
	strict(t, data, &a)
	if hdr.Get("Cache-Control") != "no-store" || a.Token == "" {
		t.Error("missing no-store or opaque token")
	}
	checkSession(t, a.Session(), slug)
	// Check the wire spelling, not only time.Time's more permissive parser.
	var wire map[string]json.RawMessage
	_ = json.Unmarshal(data, &wire)
	var expiry string
	_ = json.Unmarshal(wire["expiresAt"], &expiry)
	if !strings.HasSuffix(expiry, "Z") {
		t.Error("expiry is not UTC Z")
	}
	return a
}

func expectAPIError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var p *client.APIError
	if !errors.As(err, &p) || p.Status != status || p.Detail.Code != code {
		t.Error("shared client did not return expected API error (details withheld)")
	}
}

func TestLiveAuthLifecycle(t *testing.T) {
	h := live(t)
	ctx := context.Background()
	for _, path := range []string{"/healthz", "/readyz"} {
		status, _, data := h.request(t, "GET", path, "", "", nil)
		var health api.HealthResponse
		strict(t, data, &health)
		if status != 200 || health.Status != "ok" {
			t.Fatal("health/readiness is not ok")
		}
	}
	slugA, slugB := uniqueSlug(), uniqueSlug()
	a := register(t, h, slugA, passwordA)
	b := register(t, h, slugB, passwordB)
	if a.User.ID == b.User.ID || a.Tenant.ID == b.Tenant.ID {
		t.Fatal("tenants/accounts were not independent")
	}
	for _, fixture := range []struct {
		auth api.AuthResponse
		slug string
	}{{a, slugA}, {b, slugB}} {
		status, hdr, data := h.request(t, "GET", "/v1/auth/session", "", fixture.auth.Token, nil)
		if status != 200 || hdr.Get("Cache-Control") != "no-store" {
			t.Fatal("session failed or cacheable")
		}
		var s api.Session
		strict(t, data, &s)
		checkSession(t, s, fixture.slug)
		if s != fixture.auth.Session() || bytes.Contains(data, []byte(fixture.auth.Token)) {
			t.Error("session changed or leaked token")
		}
		inbox, err := h.api.Inbox(ctx, fixture.auth.Token)
		if err != nil || inbox.Items == nil || len(inbox.Items) != 0 {
			t.Error("authenticated inbox is not truthful empty array")
		}
		status, hdr, data = h.request(t, "GET", "/v1/fast-track/requests", "", fixture.auth.Token, nil)
		var rawInbox api.InboxResponse
		strict(t, data, &rawInbox)
		if status != 200 || hdr.Get("Cache-Control") != "no-store" || rawInbox.Items == nil || len(rawInbox.Items) != 0 {
			t.Error("inbox wire contract violated")
		}
	}
	status, hdr, data := h.request(t, "POST", "/v1/auth/register", encode(input(slugA, passwordA)), "", nil)
	errorBody(t, status, hdr, data, 409, api.CodeTenantSlugTaken)

	// Same response for wrong password, foreign-tenant password, unknown account,
	// and unknown tenant. Message equality is tested, not a timing guarantee.
	var first api.ErrorDetail
	for i, req := range []api.LoginRequest{
		{TenantSlug: slugA, Email: "qa.user@example.com", Password: passwordB},
		{TenantSlug: slugB, Email: "qa.user@example.com", Password: passwordA},
		{TenantSlug: slugA, Email: "missing@example.com", Password: passwordA},
		{TenantSlug: uniqueSlug(), Email: "qa.user@example.com", Password: passwordA},
	} {
		status, hdr, data := h.request(t, "POST", "/v1/auth/login", encode(req), "", nil)
		detail := errorBody(t, status, hdr, data, 401, api.CodeInvalidCredentials)
		if i == 0 {
			first = detail
		} else if !reflect.DeepEqual(detail, first) {
			t.Error("login errors enumerate tenant/account existence")
		}
	}
	// A foreign header is not authority; a query override is rejected.
	status, _, data = h.request(t, "GET", "/v1/auth/session", "", a.Token, http.Header{"X-Tenant-Id": {b.Tenant.ID}})
	var safe api.Session
	strict(t, data, &safe)
	if status != 200 || safe.Tenant.ID != a.Tenant.ID {
		t.Error("foreign tenant header changed identity")
	}
	status, hdr, data = h.request(t, "GET", "/v1/auth/session?tenantId="+b.Tenant.ID, "", a.Token, nil)
	errorBody(t, status, hdr, data, 400, api.CodeValidationError)

	status, _, data = h.request(t, "POST", "/v1/auth/logout", "", a.Token, nil)
	if status != 204 || len(data) != 0 {
		t.Fatal("logout did not return exact empty 204")
	}
	for _, path := range []string{"/v1/auth/session", "/v1/fast-track/requests", "/v1/auth/logout"} {
		method := "GET"
		if strings.HasSuffix(path, "logout") {
			method = "POST"
		}
		status, hdr, data = h.request(t, method, path, "", a.Token, nil)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
	}
	_, err := h.api.Session(ctx, a.Token)
	expectAPIError(t, err, 401, api.CodeUnauthenticated)
	if _, err := h.api.Session(ctx, b.Token); err != nil {
		t.Error("tenant A logout affected tenant B")
	}
	for _, fixture := range []struct{ slug, password string }{{slugA, passwordA}, {slugB, passwordB}} {
		auth, err := h.api.Login(ctx, api.LoginRequest{TenantSlug: fixture.slug, Email: " QA.USER@EXAMPLE.COM ", Password: fixture.password})
		if err != nil || auth.Token == "" {
			t.Fatal("login with normalized email failed")
		}
		checkSession(t, auth.Session(), fixture.slug)
		if err := h.api.Logout(ctx, auth.Token); err != nil {
			t.Error("new session logout failed")
		}
	}
	_ = h.api.Logout(ctx, b.Token)
}

func TestLivePasswordBytesAndWhitespace(t *testing.T) {
	h := live(t)
	for _, password := range []string{
		" " + strings.Repeat("é", 5) + " ",   // 12 UTF-8 bytes, including spaces
		" " + strings.Repeat("a", 126) + " ", // 128 bytes
	} {
		slug := uniqueSlug()
		auth := register(t, h, slug, password)
		login := api.LoginRequest{TenantSlug: slug, Email: "qa.user@example.com", Password: password}
		again, err := h.api.Login(context.Background(), login)
		if err != nil || again.User.ID != auth.User.ID || again.Token == "" {
			t.Error("valid boundary password did not authenticate unchanged")
		}
		// Different but still valid-length password; trimming must not happen.
		login.Password = password + " "
		if len(login.Password) > 128 {
			login.Password = password[1:]
		}
		_, err = h.api.Login(context.Background(), login)
		expectAPIError(t, err, 401, api.CodeInvalidCredentials)
	}
}

func TestLiveUnauthenticatedAndStrictJSON(t *testing.T) {
	h := live(t)
	for _, path := range []string{"/v1/auth/session", "/v1/fast-track/requests", "/v1/auth/logout"} {
		method := "GET"
		if strings.HasSuffix(path, "logout") {
			method = "POST"
		}
		for _, headers := range []http.Header{
			{}, {"Authorization": {"Bearer unknown"}}, {"Authorization": {"Basic invalid"}},
			{"Authorization": {"Bearer one", "Bearer two"}}, {"Cookie": {"token=unknown"}},
		} {
			status, hdr, data := h.request(t, method, path, "", "", headers)
			errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		}
	}
	valid := encode(input(uniqueSlug(), passwordA))
	for _, tc := range []struct {
		name, body, media string
		want              int
	}{
		{"malformed", "{", "application/json", 400},
		{"array", "[]", "application/json", 400},
		{"null", "null", "application/json", 400},
		{"unknown", strings.TrimSuffix(valid, "}") + `,"role":"admin"}`, "application/json", 400},
		{"case", strings.Replace(valid, "tenantName", "TenantName", 1), "application/json", 400},
		{"trailing", valid + `{}`, "application/json", 400},
		{"oversized", strings.Repeat(" ", 16385) + valid, "application/json", 413},
		{"media", valid, "text/plain", 415},
		{"short-password", encode(input(uniqueSlug(), "short")), "application/json", 400},
		{"long-password", encode(input(uniqueSlug(), strings.Repeat("é", 65))), "application/json", 400},
		{"uppercase-slug", encode(input("Invalid-Slug", passwordA)), "application/json", 400},
		{"invalid-utf8", strings.Replace(valid, "QA Admin", string([]byte{0xff}), 1), "application/json", 400},
		{"null-name", strings.Replace(valid, `"name":" QA Admin "`, `"name":null`, 1), "application/json", 400},
		{"control-name", strings.Replace(valid, "QA Admin", `QA\u0000Admin`, 1), "application/json", 400},
		{"name-overflow", strings.Replace(valid, "QA Admin", strings.Repeat("界", 101), 1), "application/json", 400},
		{"display-email", strings.Replace(valid, " QA.User@Example.com ", "QA <qa@example.com>", 1), "application/json", 400},
		{"nonascii-email", strings.Replace(valid, " QA.User@Example.com ", "qa@éxample.com", 1), "application/json", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, hdr, data := h.request(t, "POST", "/v1/auth/register", tc.body, "", http.Header{"Content-Type": {tc.media}})
			errorBody(t, status, hdr, data, tc.want, api.CodeValidationError)
		})
	}
	// Authenticated no-body endpoints must not silently accept JSON.
	a := register(t, h, uniqueSlug(), passwordA)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/auth/session"}, {"GET", "/v1/fast-track/requests"}, {"POST", "/v1/auth/logout"},
	} {
		status, hdr, data := h.request(t, tc.method, tc.path, `{}`, a.Token, nil)
		errorBody(t, status, hdr, data, 400, api.CodeValidationError)
	}
}

func TestLiveRegistrationRace(t *testing.T) {
	h := live(t)
	slug := uniqueSlug()
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan int, 2)
	// Do not call Fatal helpers from goroutines; errors are returned as status zero.
	for range 2 {
		wg.Go(func() {
			<-start
			req, _ := http.NewRequest("POST", h.base+"/v1/auth/register", strings.NewReader(encode(input(slug, passwordA))))
			req.Header.Set("Content-Type", "application/json")
			res, err := h.http.Do(req)
			if err != nil {
				results <- 0
				return
			}
			defer res.Body.Close()
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
			results <- res.StatusCode
		})
	}
	close(start)
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for result := range results {
		counts[result]++
	}
	if counts[201] != 1 || counts[409] != 1 {
		t.Fatalf("race must yield exactly one 201 and one 409; status counts %v", counts)
	}
	// Database cardinality/atomicity is covered separately; HTTP status alone
	// cannot prove that the losing transaction left no orphan records.
}

func TestLiveRateLimit(t *testing.T) {
	h := live(t)
	raw := os.Getenv("MINDMESH_RATE_LIMIT_ATTEMPTS")
	if raw == "" {
		t.Skip("separate disruptive rate-limit phase requires MINDMESH_RATE_LIMIT_ATTEMPTS=1..1000")
	}
	max, err := strconv.Atoi(raw)
	if err != nil || max < 1 || max > 1000 {
		t.Fatal("rate-limit attempt budget must be 1..1000")
	}
	for range max {
		status, hdr, data := h.request(t, "POST", "/v1/auth/login", encode(api.LoginRequest{
			TenantSlug: "qa-missing-workspace", Email: "missing@example.com", Password: passwordA,
		}), "", nil)
		if status == 429 {
			errorBody(t, status, hdr, data, 429, api.CodeRateLimited)
			seconds, err := strconv.Atoi(hdr.Get("Retry-After"))
			if err != nil || seconds <= 0 {
				t.Error("Retry-After is not positive integer seconds")
			}
			return
		}
		errorBody(t, status, hdr, data, 401, api.CodeInvalidCredentials)
	}
	t.Fatal("no rate limit within explicit attempt budget")
}

func TestLiveRegistrationRateLimit(t *testing.T) {
	h := live(t)
	raw := os.Getenv("MINDMESH_RATE_LIMIT_ATTEMPTS")
	if raw == "" {
		t.Skip("separate disruptive registration rate-limit phase requires an explicit attempt budget")
	}
	max, err := strconv.Atoi(raw)
	if err != nil || max < 1 || max > 1000 {
		t.Fatal("rate-limit attempt budget must be 1..1000")
	}
	body := encode(input(uniqueSlug(), passwordA))
	created := false
	for range max {
		status, hdr, data := h.request(t, "POST", "/v1/auth/register", body, "", nil)
		if status == 429 {
			errorBody(t, status, hdr, data, 429, api.CodeRateLimited)
			seconds, err := strconv.Atoi(hdr.Get("Retry-After"))
			if err != nil || seconds <= 0 {
				t.Error("Retry-After is not positive integer seconds")
			}
			return
		}
		if status == 201 && !created {
			created = true
			continue
		}
		errorBody(t, status, hdr, data, 409, api.CodeTenantSlugTaken)
	}
	t.Fatal("no registration rate limit within explicit attempt budget")
}
