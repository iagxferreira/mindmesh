package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func connectArgs(server string) []string {
	return []string{"agent", "connect", "--server", server, "--workspace", "acme",
		"--email", "iago@acme.example", "--name", "Iago's agent"}
}

func TestConnectSavesTokenWithoutPrintingIt(t *testing.T) {
	f, srv := newFakeAPI(t)
	h := newHarness(t, password)
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.Contains(out, tokenN(1)) || strings.Contains(out, session) || strings.Contains(out, password) {
		t.Fatal("output contains a secret")
	}
	for _, want := range []string{agentID, "Token file:", "requests:respond", "claude mcp add mindmesh -- /usr/local/bin/mindmesh mcp --agent " + agentID, `"mcpServers"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(h.store.Root, "acme", agentID+".token"))
	if err != nil || string(data) != tokenN(1) {
		t.Fatalf("token file: %v %q", err, data)
	}
	meta, err := h.store.Find(agentID)
	if err != nil || meta.Server != srv.URL || len(meta.Scopes) != 4 {
		t.Fatalf("metadata: %v %+v", err, meta)
	}
	respond := false
	for _, scope := range meta.Scopes {
		if scope == "requests:respond" {
			respond = true
		}
	}
	if !respond {
		t.Fatalf("default scopes missing requests:respond: %v", meta.Scopes)
	}
	if f.logins != 1 || f.logouts != 1 {
		t.Fatalf("expected one login and one logout, got %d/%d", f.logins, f.logouts)
	}
	if h.prompts != 1 {
		t.Fatal("password was not prompted exactly once")
	}
}

func TestConnectReadsPasswordFromStdin(t *testing.T) {
	_, srv := newFakeAPI(t)
	h := newHarness(t, "must-not-be-used")
	h.env.Stdin = strings.NewReader(password + "\n")
	if code, out := h.run(append(connectArgs(srv.URL), "--password-stdin")...); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if h.prompts != 0 {
		t.Fatal("prompted despite --password-stdin")
	}
}

func TestConnectWrongPasswordStoresNothing(t *testing.T) {
	f, srv := newFakeAPI(t)
	h := newHarness(t, "wrong-password-value")
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 1 || !strings.Contains(out, "incorrect") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(h.store.Root); !os.IsNotExist(err) {
		t.Fatal("created credentials on failed sign-in")
	}
	if len(f.agents) != 0 {
		t.Fatal("created an agent on failed sign-in")
	}
}

func TestConnectSignsOutWhenCreateFails(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.failAgent = true
	h := newHarness(t, password)
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 1 || !strings.Contains(out, "agent limit") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if f.logouts != 1 {
		t.Fatal("session not signed out after a failure")
	}
}

func TestConnectRevokesAgentWhenTokenCannotBeSaved(t *testing.T) {
	f, srv := newFakeAPI(t)
	h := newHarness(t, password)
	// A regular file where the folder should be makes Save fail.
	if err := os.MkdirAll(filepath.Dir(h.store.Root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.store.Root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 1 || !strings.Contains(out, "revoked") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if len(f.revoked) != 1 || len(f.agents) != 0 {
		t.Fatal("unsaved credential was not revoked")
	}
}

func TestConnectRequiresFlags(t *testing.T) {
	h := newHarness(t, password)
	code, out := h.run("agent", "connect", "--name", "x")
	if code != 2 || !strings.Contains(out, "--email, --server, --workspace") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if h.prompts != 0 {
		t.Fatal("prompted before validating flags")
	}
}

func TestRotateUsesStoredServerAndReplacesToken(t *testing.T) {
	_, srv := newFakeAPI(t)
	h := newHarness(t, password)
	if code, out := h.run(connectArgs(srv.URL)...); code != 0 {
		t.Fatal(out)
	}
	code, out := h.run("agent", "rotate", agentID, "--email", "iago@acme.example")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	data, _ := os.ReadFile(filepath.Join(h.store.Root, "acme", agentID+".token"))
	if string(data) != tokenN(2) || strings.Contains(out, tokenN(2)) {
		t.Fatal("token was not replaced, or was printed")
	}
}

func TestRevokeDeletesLocalFiles(t *testing.T) {
	f, srv := newFakeAPI(t)
	h := newHarness(t, password)
	if code, out := h.run(connectArgs(srv.URL)...); code != 0 {
		t.Fatal(out)
	}
	code, out := h.run("agent", "revoke", agentID, "--email", "iago@acme.example")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if len(f.revoked) != 1 {
		t.Fatal("server revoke not called")
	}
	if _, err := h.store.Find(agentID); err == nil {
		t.Fatal("local credential still present")
	}
}

func TestListShowsAgentsAndLocalTokens(t *testing.T) {
	_, srv := newFakeAPI(t)
	h := newHarness(t, password)
	if code, out := h.run(connectArgs(srv.URL)...); code != 0 {
		t.Fatal(out)
	}
	h.stdout.Reset()
	code, out := h.run("agent", "list", "--server", srv.URL, "--workspace", "acme", "--email", "iago@acme.example")
	if code != 0 || !strings.Contains(out, agentID) || !strings.Contains(out, "yes") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestShellQuote(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "/usr/local/bin/mindmesh", "/usr/local/bin/mindmesh"},
		{"spaces", "/Users/Iago Fer reira/bin/mindmesh", "'/Users/Iago Fer reira/bin/mindmesh'"},
		{"single quote", "/Users/iago's tools/mindmesh", `'/Users/iago'\''s tools/mindmesh'`},
		{"dollar", "/tmp/$HOME/mindmesh", "'/tmp/$HOME/mindmesh'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shellQuote(tt.in); got != tt.want {
				t.Errorf("shellQuote(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestConnectQuotesExecutablePathInPrintedCommand(t *testing.T) {
	_, srv := newFakeAPI(t)
	h := newHarness(t, password)
	h.env.Executable = func() (string, error) { return "/opt/My Tools/mindmesh", nil }
	code, out := h.run(connectArgs(srv.URL)...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	command := "claude mcp add mindmesh -- '/opt/My Tools/mindmesh' mcp --agent " + agentID
	if !strings.Contains(out, command) {
		t.Errorf("output missing %q:\n%s", command, out)
	}
	if !strings.Contains(out, `"command": "/opt/My Tools/mindmesh"`) {
		t.Errorf("JSON config should stay unquoted:\n%s", out)
	}
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		h := newHarness(t, "")
		if code, out := h.run(arg); code != 0 || out != "mindmesh "+Version+"\n" {
			t.Fatalf("%s: exit %d: %q", arg, code, out)
		}
	}
}

func TestHelpListsDefaultScopes(t *testing.T) {
	h := newHarness(t, "")
	code, out := h.run("--help")
	if code != 0 || !strings.Contains(out, "requests:respond") || !strings.Contains(out, "knowledge:read,requests:create,requests:read") {
		t.Fatalf("help must show the default scopes: exit %d: %s", code, out)
	}
}

func TestRejectsInsecureServer(t *testing.T) {
	h := newHarness(t, password)
	code, out := h.run("agent", "connect", "--server", "http://mindmesh.example.com", "--workspace", "acme", "--email", "a@b.c", "--name", "x")
	if code != 1 || !strings.Contains(out, "HTTPS") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if h.prompts != 0 {
		t.Fatal("prompted for a password before rejecting the server URL")
	}
}
