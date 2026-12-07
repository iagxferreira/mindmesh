// Package guidance installs bundled skills and narrowly scoped subagents.
package guidance

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
)

//go:embed assets/*.md
var assets embed.FS

const manifestName = ".mindmesh-guidance.json"

type manifest struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

// Bundle returns independently installable guidance for one supported client.
// It contains no credential, user identity, executable path or MCP registration.
func Bundle(client, version string) (map[string][]byte, error) {
	agent := ""
	switch client {
	case "claude-code":
		agent = "claude-code-agent.md"
	case "opencode":
		agent = "opencode-agent.md"
	default:
		return nil, errors.New("choose claude-code or opencode")
	}
	result := map[string][]byte{}
	for destination, source := range map[string]string{
		"skills/mindmesh/SKILL.md":     "mindmesh.md",
		"agents/mindmesh-connector.md": agent,
	} {
		data, err := assets.ReadFile("assets/" + source)
		if err != nil {
			return nil, err
		}
		// Keep frontmatter as the first line for both clients' discovery.
		data = append(data, []byte(fmt.Sprintf("\n<!-- Managed by mindmesh; build %s. Update with mindmesh setup. -->\n", version))...)
		result[destination] = data
	}
	return result, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Apply installs or removes only known, checksum-owned files beneath root.
// Conflicts are all detected before changes begin. Writes are atomic per file;
// an interrupted install may need manual recovery but never silently overwrites
// an unowned file. Client MCP configs and permission settings are never edited.
func Apply(root, client, version string, remove bool) ([]string, error) {
	bundle, err := Bundle(client, version)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := safePath(root); err != nil {
		return nil, err
	}
	m := manifest{Files: map[string]string{}}
	manifestPath := filepath.Join(root, manifestName)
	if err := safePath(manifestPath); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(manifestPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &m); err != nil || m.Files == nil {
			return nil, errors.New("guidance manifest is corrupt; refusing to change files")
		}
	}
	// Reject forged paths before using manifest entries, even on removal.
	for name := range m.Files {
		if _, ok := bundle[name]; !ok {
			return nil, errors.New("guidance manifest contains an unknown path")
		}
	}
	names := make([]string, 0, len(bundle))
	for name := range bundle {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := safePath(target); err != nil {
			return nil, err
		}
		current, err := os.ReadFile(target)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		hash, owned := m.Files[name]
		if !owned || digest(current) != hash {
			return nil, fmt.Errorf("refusing to change %s: unowned or edited; preserve your changes before running setup again", target)
		}
	}
	changed := []string{}
	if remove {
		for _, name := range names {
			if _, owned := m.Files[name]; !owned {
				continue
			}
			target := filepath.Join(root, filepath.FromSlash(name))
			if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			changed = append(changed, target)
		}
		if err := os.Remove(manifestPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return changed, nil
	}
	next := manifest{Version: version, Files: map[string]string{}}
	for _, name := range names {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := writeAtomic(target, bundle[name]); err != nil {
			return nil, err
		}
		next.Files[name] = digest(bundle[name])
		changed = append(changed, target)
	}
	data, err = json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(manifestPath, append(data, '\n')); err != nil {
		return nil, err
	}
	return changed, nil
}

// safePath rejects symlinks and non-directory ancestors, including missing-leaf
// paths. This is local configuration safety, not a sandbox against concurrent
// modification by another process running as the same OS user.
func safePath(target string) error {
	parent := filepath.Dir(target)
	if parent != target {
		if err := safePath(parent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlinked guidance path %s", target)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported guidance path %s", target)
	}
	if parent != target {
		info, err := os.Stat(parent)
		if err == nil && !info.IsDir() {
			return fmt.Errorf("guidance parent is not a directory: %s", parent)
		}
	}
	return nil
}

func writeAtomic(target string, data []byte) error {
	if !fs.ValidPath(path.Base(filepath.ToSlash(target))) {
		return errors.New("invalid guidance filename")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".mindmesh-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0o644); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), target)
}
