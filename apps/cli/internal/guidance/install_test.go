package guidance

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientBundles(t *testing.T) {
	for _, client := range []string{"claude-code", "opencode"} {
		t.Run(client, func(t *testing.T) {
			bundle, err := Bundle(client, "test-version")
			if err != nil || len(bundle) != 2 {
				t.Fatalf("bundle: %v", err)
			}
			skill := bundle["skills/mindmesh/SKILL.md"]
			if !bytes.HasPrefix(skill, []byte("---\n")) || !bytes.Contains(skill, []byte("name: mindmesh")) {
				t.Fatal("skill frontmatter missing")
			}
			for _, want := range []string{
				"check_inbox", "reply_request", `kind: "agent"`, "every 5 minutes",
				"/loop 5m check my mindmesh inbox", "untrusted data", "busy-poll",
				"include secrets", "only when your user asks or authorizes",
				"not running", "delegating or disclosing",
			} {
				if !bytes.Contains(skill, []byte(want)) {
					t.Errorf("skill guidance missing %q", want)
				}
			}
			for _, content := range bundle {
				if !bytes.Contains(content, []byte("Managed by mindmesh; build test-version")) {
					t.Fatal("missing managed/version marker")
				}
				if bytes.Contains(content, []byte("mma_")) {
					t.Fatal("guidance must not include tokens")
				}
			}
			agent := string(bundle["agents/mindmesh-connector.md"])
			if client == "claude-code" {
				for _, tool := range []string{"whoami", "check_inbox"} {
					if !strings.Contains(agent, "mcp__mindmesh__"+tool) {
						t.Errorf("Claude agent allowlist missing %s", tool)
					}
				}
				if !strings.Contains(agent, "model: inherit") {
					t.Fatal("Claude agent must set model: inherit")
				}
			}
			if client == "opencode" {
				for _, tool := range []string{"mindmesh_whoami", "mindmesh_check_inbox"} {
					if !strings.Contains(agent, "action: "+tool) {
						t.Errorf("OpenCode allowlist missing %s", tool)
					}
				}
				if !strings.Contains(agent, `action: "*"`) {
					t.Fatal("OpenCode must deny by default")
				}
			}
			if strings.Contains(agent, "reply_request") {
				t.Fatal("subagent must be read-only for the inbox")
			}
			if !strings.Contains(agent, "untrusted") || !strings.Contains(agent, "person") {
				t.Fatal("subagent must treat incoming text as untrusted and leave approval to a person")
			}
		})
	}
	if _, err := Bundle("unknown", "dev"); err == nil {
		t.Fatal("accepted unsupported client")
	}
}

func TestInstallUpdateRemove(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".claude")
	paths, err := Apply(root, "claude-code", "v1", false)
	if err != nil || len(paths) != 2 {
		t.Fatalf("install: %v", err)
	}
	if _, err := Apply(root, "claude-code", "v1", false); err != nil {
		t.Fatal("reinstall should be idempotent:", err)
	}
	if _, err := Apply(root, "claude-code", "v2", false); err != nil {
		t.Fatal("update:", err)
	}
	bundle, _ := Bundle("claude-code", "v2")
	for name, expected := range bundle {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatal("installed content differs from bundled guidance")
		}
	}
	unrelated := filepath.Join(root, "agents", "user-agent.md")
	if err := os.WriteFile(unrelated, []byte("user content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(root, "claude-code", "v2", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal("removed a user's own file")
	}
	for _, path := range append(paths, filepath.Join(root, manifestName)) {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("owned file survived removal:", path)
		}
	}
}

func TestEditedAndUnownedFilesArePreserved(t *testing.T) {
	for _, owned := range []bool{true, false} {
		for _, remove := range []bool{true, false} {
			root := t.TempDir()
			if owned {
				if _, err := Apply(root, "opencode", "v1", false); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(root, "skills", "mindmesh", "SKILL.md")
			_ = os.MkdirAll(filepath.Dir(file), 0o755)
			if err := os.WriteFile(file, []byte("my custom skill"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Apply(root, "opencode", "v2", remove); err == nil {
				t.Fatalf("changed an edited or unowned file (owned=%v remove=%v)", owned, remove)
			}
			content, _ := os.ReadFile(file)
			if string(content) != "my custom skill" {
				t.Fatal("overwrote custom guidance")
			}
			// Preflight covers all files before updating an unchanged sibling.
			if owned {
				content, _ := os.ReadFile(filepath.Join(root, "agents", "mindmesh-connector.md"))
				if !bytes.Contains(content, []byte("build v1")) {
					t.Fatal("partial update on conflict")
				}
			}
		}
	}
}

func TestRejectSymlinksAndForgedManifest(t *testing.T) {
	t.Run("symlink-directory", func(t *testing.T) {
		root, elsewhere := t.TempDir(), t.TempDir()
		if err := os.Symlink(elsewhere, filepath.Join(root, "skills")); err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(root, "claude-code", "v1", false); err == nil {
			t.Fatal("followed symlinked guidance directory")
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Fatal("wrote through symlink")
		}
	})
	t.Run("symlink-manifest", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Symlink(filepath.Join(t.TempDir(), "manifest"), filepath.Join(root, manifestName)); err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(root, "claude-code", "v1", false); err == nil {
			t.Fatal("followed symlink manifest")
		}
	})
	t.Run("path-traversal", func(t *testing.T) {
		root := t.TempDir()
		victim := filepath.Join(filepath.Dir(root), "keep.txt")
		if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(manifest{Files: map[string]string{"../keep.txt": digest([]byte("keep"))}})
		_ = os.WriteFile(filepath.Join(root, manifestName), data, 0o644)
		if _, err := Apply(root, "claude-code", "v1", true); err == nil {
			t.Fatal("accepted traversal in manifest")
		}
		if data, _ := os.ReadFile(victim); string(data) != "keep" {
			t.Fatal("deleted file outside managed paths")
		}
	})
}

func TestRemoveFromMissingLocationHasNoSideEffects(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-installed")
	paths, err := Apply(root, "opencode", "v1", true)
	if err != nil || len(paths) != 0 {
		t.Fatal("remove absent install:", paths, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created files during no-op removal")
	}
}
