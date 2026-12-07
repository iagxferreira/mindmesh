package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupLocationsAndRemoval(t *testing.T) {
	for _, client := range []string{"claude-code", "opencode"} {
		for _, project := range []bool{true, false} {
			h := newHarness(t, "")
			home, cwd, config := t.TempDir(), t.TempDir(), t.TempDir()
			h.env.HomeDir = func() (string, error) { return home, nil }
			h.env.WorkingDir = func() (string, error) { return cwd, nil }
			h.env.Getenv = func(key string) string {
				if key == "XDG_CONFIG_HOME" {
					return config
				}
				return ""
			}
			args := []string{"setup", client}
			root := filepath.Join(home, ".claude")
			if client == "opencode" {
				root = filepath.Join(config, "opencode")
			}
			if project {
				args = append(args, "--project")
				dir := ".claude"
				if client == "opencode" {
					dir = ".opencode"
				}
				root = filepath.Join(cwd, dir)
			}
			code, output := h.run(args...)
			if code != 0 || !strings.Contains(output, "knowledge tools are not available") {
				t.Fatalf("setup: exit %d %s", code, output)
			}
			file := filepath.Join(root, "skills", "mindmesh", "SKILL.md")
			if _, err := os.Stat(file); err != nil {
				t.Fatal("wrong installation directory:", err)
			}
			if h.prompts != 0 {
				t.Fatal("setup must not authenticate")
			}
			if code, output := h.run(append(args, "--remove")...); code != 0 {
				t.Fatalf("remove: exit %d %s", code, output)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("managed skill survived removal")
			}
		}
	}
}

func TestSetupDoesNotOverwriteEditedSkill(t *testing.T) {
	h := newHarness(t, "")
	home := t.TempDir()
	h.env.HomeDir = func() (string, error) { return home, nil }
	if code, out := h.run("setup", "claude-code"); code != 0 {
		t.Fatal(out)
	}
	file := filepath.Join(home, ".claude", "skills", "mindmesh", "SKILL.md")
	if err := os.WriteFile(file, []byte("user changes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := h.run("setup", "claude-code"); code != 1 || !strings.Contains(out, "refusing to change") {
		t.Fatalf("overwriting custom guidance: exit %d %s", code, out)
	}
	if code, out := h.run("setup", "other-client"); code != 2 {
		t.Fatalf("unsupported client: exit %d %s", code, out)
	}
}
