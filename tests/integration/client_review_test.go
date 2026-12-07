package acceptance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

// Diagnostic characterization, NOT a passing security acceptance assertion.
// Reports current behavior without editing coordinator-owned code. Once fixed,
// convert findings to strict negative assertions in the shared-client owner tests.
func TestReviewSharedClientResponseAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		call   func(*client.Client) error
	}{
		{"logout-200-error-body", 200, `{"error":{"code":"INTERNAL_ERROR","message":"Failed"}}`,
			func(c *client.Client) error { return c.Logout(context.Background(), "probe-token") }},
		{"login-empty-object", 200, `{}`,
			func(c *client.Client) error {
				_, err := c.Login(context.Background(), api.LoginRequest{})
				return err
			}},
		{"session-empty-object", 200, `{}`,
			func(c *client.Client) error {
				_, err := c.Session(context.Background(), "probe-token")
				return err
			}},
		{"inbox-empty-object", 200, `{}`,
			func(c *client.Client) error {
				_, err := c.Inbox(context.Background(), "probe-token")
				return err
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			c, err := client.New(server.URL)
			if err != nil {
				t.Fatal("cannot construct local review client")
			}
			if tc.call(c) == nil {
				t.Log("FINDING: shared client accepted unexpected status/body as success; this is diagnostic evidence, not security approval")
			} else {
				t.Log("shared client rejected unexpected response")
			}
		})
	}
}
