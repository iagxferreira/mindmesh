package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mindmesh.local/shared/api"
)

func TestServerTextIsSanitized(t *testing.T) {
	hostile := "bad\x1b[2J\x1b]0;pwned\x07 name‮"
	if got := clean(hostile); strings.ContainsAny(got, "\x1b\x07‮") {
		t.Fatalf("control characters survived: %q", got)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(api.ErrorResponse{Error: api.ErrorDetail{Code: "SOMETHING_NEW", Message: hostile}})
	}))
	defer srv.Close()
	h := newHarness(t, password)
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 1 || strings.ContainsAny(out, "\x1b\x07‮") || !strings.Contains(out, "bad") {
		t.Fatalf("exit %d, unsanitized output: %q", code, out)
	}
}
