package httpapi

import (
	"strings"
	"testing"
)

func TestUnroutedRequestsUseTheErrorEnvelope(t *testing.T) {
	h := New(sessionConfig(t, &sessions{}))
	for _, c := range []struct {
		method, path string
		status       int
		allow        string
	}{
		{"GET", "/", 404, ""},
		{"GET", "/v1/auth/unknown-secret", 404, ""},
		{"POST", "/healthz/", 404, ""},
		{"GET", "/nope?token=secret", 404, ""},
		{"GET", "/v1/auth/register", 405, "POST"},
		{"DELETE", "/v1/auth/login", 405, "POST"},
		{"POST", "/v1/auth/session", 405, "GET, HEAD"},
		{"GET", "/v1/auth/logout?x=secret", 405, "POST"},
		{"OPTIONS", "/v1/fast-track/requests", 405, "GET, HEAD"},
	} {
		w := call(h, c.method, c.path, "")
		code, message := "NOT_FOUND", "Not found."
		if c.status == 405 {
			code, message = "METHOD_NOT_ALLOWED", "Method not allowed."
		}
		// The whole body is fixed, so nothing from the request can be echoed.
		want := `{"error":{"code":"` + code + `","message":"` + message + `"}}`
		expectError(t, w, c.status, code)
		if strings.TrimSpace(w.Body.String()) != want || w.Header().Get("Allow") != c.allow ||
			w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s %s: %q %s", c.method, c.path, w.Header().Get("Allow"), w.Body)
		}
	}
}
