package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

func proxies(t *testing.T, list string) *server {
	t.Helper()
	parsed, err := ParseTrustedProxies(list)
	if err != nil {
		t.Fatal(err)
	}
	return &server{Config{TrustedProxies: parsed}}
}

func TestClientBehindProxies(t *testing.T) {
	const list = "10.0.0.0/8, 192.0.2.10,2001:db8:ffff::/48,::ffff:172.16.0.0/108"
	for name, test := range map[string]struct {
		remote string
		header []string
		want   string
	}{
		"untrusted peer":          {"198.51.100.1:1", []string{"203.0.113.9"}, "198.51.100.1"},
		"one hop":                 {"10.0.0.1:1", []string{"203.0.113.9"}, "203.0.113.9"},
		"spoofed left entry":      {"10.0.0.1:1", []string{"1.1.1.1, 203.0.113.9"}, "203.0.113.9"},
		"garbage left of client":  {"10.0.0.1:1", []string{"junk, 203.0.113.9"}, "203.0.113.9"},
		"multiple hops":           {"10.0.0.1:1", []string{"1.1.1.1, 203.0.113.9, 192.0.2.10, 10.2.3.4"}, "203.0.113.9"},
		"multiple lines":          {"10.0.0.1:1", []string{"1.1.1.1", "203.0.113.9", "10.2.3.4"}, "203.0.113.9"},
		"missing":                 {"10.0.0.1:1", nil, "10.0.0.1"},
		"empty":                   {"10.0.0.1:1", []string{""}, "10.0.0.1"},
		"malformed":               {"10.0.0.1:1", []string{"203.0.113.9, junk"}, "10.0.0.1"},
		"empty last line":         {"10.0.0.1:1", []string{"203.0.113.9", ""}, "10.0.0.1"},
		"with port":               {"10.0.0.1:1", []string{"203.0.113.9:80"}, "10.0.0.1"},
		"zoned":                   {"10.0.0.1:1", []string{"fe80::1%eth0"}, "10.0.0.1"},
		"all trusted":             {"10.0.0.1:1", []string{"10.9.9.9, 192.0.2.10"}, "10.0.0.1"},
		"IPv6 client by /64":      {"10.0.0.1:1", []string{"2001:db8:1:2::abcd"}, "2001:db8:1:2::/64"},
		"IPv6 proxy":              {"[2001:db8:ffff::1]:1", []string{"203.0.113.9"}, "203.0.113.9"},
		"mapped peer and client":  {"[::ffff:10.0.0.1]:1", []string{"::ffff:203.0.113.9"}, "203.0.113.9"},
		"mapped configured range": {"172.16.0.1:1", []string{"203.0.113.9"}, "203.0.113.9"},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = test.remote
		for _, line := range test.header {
			r.Header.Add("X-Forwarded-For", line)
		}
		if got := proxies(t, list).client(r); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
		// Without configuration the header is never read.
		if got := proxies(t, "").client(r); got != clientKey(test.remote) {
			t.Errorf("%s unconfigured: got %q", name, got)
		}
	}
}

func TestParseTrustedProxiesRejects(t *testing.T) {
	for _, list := range []string{
		"proxy.internal", "10.0.0.1:80", "10.0.0.0/33", "10.0.0.1,", ",", "fe80::1%eth0",
		"0.0.0.0/0", "::/0", "10.0.0.1/0", "::ffff:0:0/96", "10.0.0.1,::/0",
	} {
		if _, err := ParseTrustedProxies(list); err == nil {
			t.Errorf("accepted %q", list)
		}
	}
}

// from sends a request through the proxy on behalf of a client.
func from(h http.Handler, client, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = "10.0.0.1:1"
	r.Header.Set("X-Forwarded-For", client)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAuthRoutesLimitEachForwardedClient(t *testing.T) {
	for _, path := range []string{"/v1/auth/register", "/v1/auth/login", "/v1/auth/join", "/v1/auth/password"} {
		config := sessionConfig(t, &sessions{})
		config.Now = clock
		config.RegisterLimit, config.LoginLimit = 1, 1
		config.TrustedProxies = proxies(t, "10.0.0.1").TrustedProxies
		h := New(config)
		// Attempts count even when the request is rejected afterwards.
		send := func(client string) int { return from(h, client, path, "{", "").Code }
		if first, other := send("203.0.113.1"), send("203.0.113.2"); first == 429 || other == 429 {
			t.Fatal(path, first, other)
		}
		// Prepending addresses does not select another bucket.
		expectError(t, from(h, "1.1.1.1, 203.0.113.1", path, "{", ""), 429, api.CodeRateLimited)
	}
}

func TestMCPFailuresLimitEachForwardedClient(t *testing.T) {
	store := &credentialStore{live: map[string]usecase.AgentIdentity{}}
	config := sessionConfig(t, &sessions{})
	config.AuthenticateAgent = &usecase.AuthenticateAgent{Agents: store, Tokens: security.AgentTokens{}, Throttle: NewAgentThrottle(clock), Now: clock}
	config.WhoAmI = &usecase.WhoAmI{Profiles: store}
	config.AgentRequests = &usecase.AgentRequests{Requests: &requestStore{}, Now: clock}
	config.Now = clock
	config.TrustedProxies = proxies(t, "10.0.0.1").TrustedProxies
	h := New(config)
	valid := store.issue("a", clock().Add(time.Hour))
	unknown, _, _ := security.AgentTokens{}.NewToken()
	for range failedAgentAuthPerMinute {
		expectUnauthenticated(t, from(h, "203.0.113.1", "/mcp", legacyCall, unknown))
	}
	expectError(t, from(h, "203.0.113.1", "/mcp", legacyCall, valid), 429, api.CodeRateLimited)
	if w := from(h, "203.0.113.2", "/mcp", legacyCall, valid); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}
