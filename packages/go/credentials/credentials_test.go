package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const agentID = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"

var token = "mma_" + strings.Repeat("A", 43)

func metadata() Metadata {
	return Metadata{Server: "https://mindmesh.example", TenantSlug: "acme", AgentID: agentID,
		Name: "Agent", Scopes: []string{"knowledge:read"}, ExpiresAt: time.Now().Add(time.Hour).UTC()}
}

func TestSaveFindTokenDelete(t *testing.T) {
	s := Store{Root: filepath.Join(t.TempDir(), "credentials")}
	if err := s.Save(metadata(), token); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		s.Root: 0o700, filepath.Join(s.Root, "acme"): 0o700,
		filepath.Join(s.Root, "acme", agentID+".token"): 0o600,
		filepath.Join(s.Root, "acme", agentID+".json"):  0o600,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(s.Root, "acme", agentID+".token"))
	if string(raw) != token {
		t.Fatal("token file must contain only the token")
	}
	meta, _ := os.ReadFile(filepath.Join(s.Root, "acme", agentID+".json"))
	if strings.Contains(string(meta), token) {
		t.Fatal("metadata contains the secret")
	}
	m, err := s.Find(agentID)
	if err != nil || m.Server != "https://mindmesh.example" {
		t.Fatalf("find: %v", err)
	}
	if got, err := s.Token(m); err != nil || got != token {
		t.Fatalf("token: %v", err)
	}
	if err := s.Delete("acme", agentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(agentID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found after delete, got %v", err)
	}
	if err := s.Delete("acme", agentID); err != nil {
		t.Fatal("deleting twice must not fail")
	}
}

func TestRejectsTraversalAndMalformedInput(t *testing.T) {
	s := Store{Root: t.TempDir()}
	for name, m := range map[string]Metadata{
		"slug-traversal": {Server: "x", TenantSlug: "../etc", AgentID: agentID},
		"slug-slash":     {Server: "x", TenantSlug: "a/b", AgentID: agentID},
		"id-traversal":   {Server: "x", TenantSlug: "acme", AgentID: "../../passwd"},
		"uppercase-id":   {Server: "x", TenantSlug: "acme", AgentID: strings.ToUpper(agentID)},
		"no-server":      {TenantSlug: "acme", AgentID: agentID},
	} {
		if err := s.Save(m, token); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, bad := range []string{"", "session-token", "mma_short", token + "\n"} {
		if err := s.Save(metadata(), bad); err == nil {
			t.Errorf("accepted malformed token %q", bad)
		}
	}
	if _, err := s.Find("../x"); err == nil {
		t.Error("find accepted a traversal ID")
	}
}

func TestRejectsReadableByOthers(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.Save(metadata(), token); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Root, "acme", agentID+".token")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(metadata()); err == nil {
		t.Fatal("read a token file other users can read")
	}
}

func TestRejectsSymlinkedToken(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.Save(metadata(), token); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Root, "acme", agentID+".token")
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(metadata()); err == nil {
		t.Fatal("followed a symlinked token file")
	}
}

func TestSaveRejectsSymlinkedFolders(t *testing.T) {
	for _, which := range []string{"root", "workspace"} {
		t.Run(which, func(t *testing.T) {
			base := t.TempDir()
			target := t.TempDir()
			s := Store{Root: filepath.Join(base, "credentials")}
			link := s.Root
			if which == "workspace" {
				if err := os.MkdirAll(s.Root, 0o700); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(s.Root, "acme")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if err := s.Save(metadata(), token); err == nil {
				t.Fatal("wrote credentials through a symlinked folder")
			}
			entries, _ := os.ReadDir(target)
			if len(entries) != 0 {
				t.Fatalf("files written to the symlink target: %v", entries)
			}
		})
	}
}

func TestFindRejectsRelocatedMetadata(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.Save(metadata(), token); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(s.Root, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(s.Root, "acme", agentID+".json"), filepath.Join(other, agentID+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(agentID); err == nil {
		t.Fatal("accepted metadata whose workspace does not match its folder")
	}
}
