package acceptance

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func cliBinary(t *testing.T) string {
	t.Helper()
	path := os.Getenv("MINDMESH_CLI_BINARY")
	info, err := os.Stat(path)
	if !filepath.IsAbs(path) || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		t.Fatal("MINDMESH_CLI_BINARY must name an existing absolute executable path; build it explicitly")
	}
	return path
}

// No user configuration/credential directory is ever read or written.
func isolatedCLIEnv(configHome, server, workspace string) []string {
	blocked := map[string]bool{"XDG_CONFIG_HOME": true, "MINDMESH_SERVER": true, "MINDMESH_WORKSPACE": true, "MINDMESH_EMAIL": true}
	var env []string
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !blocked[key] {
			env = append(env, value)
		}
	}
	return append(env, "XDG_CONFIG_HOME="+configHome, "MINDMESH_SERVER="+server,
		"MINDMESH_WORKSPACE="+workspace, "MINDMESH_EMAIL=qa.user@example.com")
}

func TestLiveCLI(t *testing.T) {
	agentEnvironment(t)
	binary := cliBinary(t) // Validate before creating any live fixtures.
	_, admin, ctx := databases(t)
	h := live(t)
	account := register(t, h, uniqueSlug(), passwordA)
	sessionCount := func() int {
		t.Helper()
		var count int
		if admin.QueryRow(ctx, "SELECT count(*) FROM app.sessions WHERE user_id=$1 AND tenant_id=$2", account.User.ID, account.Tenant.ID).Scan(&count) != nil {
			t.Fatal("cannot inspect isolated CLI session count")
		}
		return count
	}
	before := sessionCount()
	configHome := t.TempDir()
	env := isolatedCLIEnv(configHome, h.base, account.Tenant.Slug)
	run := func(password string, args ...string) (int, string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env, cmd.Stdin = env, strings.NewReader(password+"\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if ctx.Err() != nil {
			t.Fatal("CLI command timed out")
		}
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("cannot start supplied CLI binary")
			}
			code = exit.ExitCode()
		}
		check(t, !strings.Contains(stdout.String()+stderr.String(), passwordA), "CLI printed password")
		check(t, password == "" || !strings.Contains(stdout.String()+stderr.String(), password), "CLI printed submitted password")
		return code, stdout.String(), stderr.String()
	}
	code, stdout, stderr := run(passwordA, "agent", "connect", "--name", "QA CLI agent", "--password-stdin")
	if code != 0 {
		t.Fatalf("CLI connect exit %d (output withheld)", code)
	}
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).FindString(stdout)
	if id == "" {
		t.Fatal("CLI connect did not identify its agent")
	}
	dir := filepath.Join(configHome, "mindmesh", "credentials", account.Tenant.Slug)
	tokenPath, metadataPath := filepath.Join(dir, id+".token"), filepath.Join(dir, id+".json")
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal("cannot read isolated CLI token file")
	}
	check(t, len(token) == 47 && strings.HasPrefix(string(token), "mma_") && !bytes.HasSuffix(token, []byte("\n")), "CLI token file violates contract")
	noLeak := func(output string) {
		t.Helper()
		check(t, !strings.Contains(output, string(token)), "CLI output leaked agent token")
	}
	noLeak(stdout + stderr)
	for _, path := range []string{filepath.Join(configHome, "mindmesh"), filepath.Join(configHome, "mindmesh", "credentials"), dir} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal("cannot inspect isolated credential folder")
		}
		check(t, info.IsDir() && info.Mode().Perm() == 0o700, "CLI credential folder is not a real 0700 directory")
	}
	for _, path := range []string{tokenPath, metadataPath} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal("cannot inspect isolated credential file")
		}
		check(t, info.Mode().IsRegular() && info.Mode().Perm() == 0o600, "CLI credential file is not regular 0600")
	}
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		t.Fatal("cannot read isolated metadata")
	}
	var metadata struct {
		Server     string    `json:"server"`
		TenantSlug string    `json:"tenantSlug"`
		AgentID    string    `json:"agentId"`
		Name       string    `json:"name"`
		Scopes     []string  `json:"scopes"`
		ExpiresAt  time.Time `json:"expiresAt"`
	}
	strict(t, data, &metadata)
	check(t, metadata.Server == h.base && metadata.TenantSlug == account.Tenant.Slug &&
		metadata.AgentID == id && metadata.Name == "QA CLI agent" && len(metadata.Scopes) > 0 &&
		metadata.ExpiresAt.After(time.Now()) && !bytes.Contains(data, token), "CLI safe metadata incorrect")
	check(t, sessionCount() == before, "connect did not revoke its server session")
	code, stdout, stderr = run("qa-wrong-password-2026", "agent", "list", "--password-stdin")
	noLeak(stdout + stderr)
	check(t, code == 1 && sessionCount() == before, "wrong-password command succeeded or left a session")
	code, stdout, stderr = run(passwordA, "agent", "list", "--password-stdin")
	noLeak(stdout + stderr)
	check(t, code == 0 && strings.Contains(stdout, id) && sessionCount() == before, "list failed or did not sign out")
	code, stdout, stderr = run(passwordA, "agent", "rotate", "00000000-0000-4000-8000-000000000000", "--password-stdin")
	noLeak(stdout + stderr)
	check(t, code == 1 && sessionCount() == before, "failed rotation did not sign out")

	t.Run("real-stdio-bridge", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "mcp", "--agent", id)
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		c := mcp.NewClient(&mcp.Implementation{Name: "independent-stdio-qa", Version: "1"}, nil)
		session, err := c.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal("real CLI stdio bridge could not connect (details withheld)")
		}
		result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami", Arguments: map[string]any{}})
		// Always close/reap the child before inspecting stderr (also race-safe).
		_ = session.Close()
		noLeak(stderr.String())
		assertWhoamiResult(t, result, callErr, account, id, string(token))
	})
	code, stdout, stderr = run(passwordA, "agent", "revoke", id, "--password-stdin")
	noLeak(stdout + stderr)
	check(t, code == 0 && sessionCount() == before, "revoke failed or did not sign out")
	for _, path := range []string{tokenPath, metadataPath} {
		_, err := os.Lstat(path)
		check(t, os.IsNotExist(err), "revoked CLI credential still on disk")
	}
	status, hdr, data := mcpWire(t, h, string(token))
	errorBody(t, status, hdr, data, 401, "UNAUTHENTICATED")
	code, stdout, stderr = run(passwordA, "agent", "list", "--server", "http://example.invalid", "--password-stdin")
	noLeak(stdout + stderr)
	check(t, code == 1 && strings.Contains(stderr, "HTTPS"), "CLI permitted a non-loopback HTTP origin")
}
