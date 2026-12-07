// Package credentials stores agent tokens in a user-only folder so MCP client
// configs can reference a path instead of containing the secret.
//
// Layout (see docs/contracts/agents-mcp-v1.md):
//
//	<root>/<tenant-slug>/<agent-id>.token  token only, no trailing newline
//	<root>/<tenant-slug>/<agent-id>.json   Metadata
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	slugPattern  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	tokenPattern = regexp.MustCompile(`^mma_[A-Za-z0-9_-]{43}$`)
	// ErrNotFound means no credential is stored for that agent.
	ErrNotFound = errors.New("no stored credential for this agent")
)

// Metadata describes a stored credential. It contains no secret.
type Metadata struct {
	Server     string    `json:"server"`
	TenantSlug string    `json:"tenantSlug"`
	AgentID    string    `json:"agentId"`
	Name       string    `json:"name"`
	Scopes     []string  `json:"scopes"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// Store is a credentials folder rooted at Root.
type Store struct{ Root string }

// DefaultStore uses $XDG_CONFIG_HOME/mindmesh/credentials, or ~/.config/….
func DefaultStore() (Store, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Store{}, fmt.Errorf("locate home directory: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return Store{Root: filepath.Join(base, "mindmesh", "credentials")}, nil
}

func validate(m Metadata) error {
	if !uuidPattern.MatchString(m.AgentID) {
		return errors.New("invalid agent ID")
	}
	if len(m.TenantSlug) < 3 || len(m.TenantSlug) > 63 || !slugPattern.MatchString(m.TenantSlug) {
		return errors.New("invalid workspace slug")
	}
	if m.Server == "" {
		return errors.New("missing server URL")
	}
	return nil
}

func (s Store) paths(tenantSlug, agentID string) (dir, token, meta string) {
	dir = filepath.Join(s.Root, tenantSlug)
	return dir, filepath.Join(dir, agentID+".token"), filepath.Join(dir, agentID+".json")
}

// TokenPath returns where the token for m is (or would be) stored.
func (s Store) TokenPath(m Metadata) (string, error) {
	if err := validate(m); err != nil {
		return "", err
	}
	_, token, _ := s.paths(m.TenantSlug, m.AgentID)
	return token, nil
}

// Save writes the token and metadata atomically with user-only permissions.
// The token is written before the metadata, so a listed agent always has a token.
func (s Store) Save(m Metadata, token string) error {
	if err := validate(m); err != nil {
		return err
	}
	if !tokenPattern.MatchString(token) {
		return errors.New("refusing to store a malformed agent token")
	}
	dir, tokenPath, metaPath := s.paths(m.TenantSlug, m.AgentID)
	for _, d := range []string{s.Root, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create credentials folder: %w", err)
		}
		if err := checkPrivateDir(d); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return fmt.Errorf("secure credentials folder: %w", err)
		}
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(tokenPath, []byte(token)); err != nil {
		return err
	}
	return writeAtomic(metaPath, append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("write credential: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("secure credential: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write credential: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("write credential: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write credential: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("write credential: %w", err)
	}
	return nil
}

// Find locates the metadata for an agent ID across workspaces.
func (s Store) Find(agentID string) (Metadata, error) {
	if !uuidPattern.MatchString(agentID) {
		return Metadata{}, errors.New("invalid agent ID")
	}
	matches, err := filepath.Glob(filepath.Join(s.Root, "*", agentID+".json"))
	if err != nil || len(matches) == 0 {
		return Metadata{}, ErrNotFound
	}
	if len(matches) > 1 {
		return Metadata{}, errors.New("agent ID stored under more than one workspace")
	}
	data, err := readPrivate(matches[0])
	if err != nil {
		return Metadata{}, err
	}
	var m Metadata
	if err := json.Unmarshal(data, &m); err != nil {
		return Metadata{}, errors.New("credential metadata is corrupt")
	}
	if err := validate(m); err != nil || m.AgentID != agentID ||
		filepath.Base(filepath.Dir(matches[0])) != m.TenantSlug {
		return Metadata{}, errors.New("credential metadata does not match its location")
	}
	return m, nil
}

// Token reads an agent's token, refusing files other users could read.
func (s Store) Token(m Metadata) (string, error) {
	if err := validate(m); err != nil {
		return "", err
	}
	_, tokenPath, _ := s.paths(m.TenantSlug, m.AgentID)
	data, err := readPrivate(tokenPath)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if !tokenPattern.MatchString(token) {
		return "", errors.New("stored agent token is malformed")
	}
	return token, nil
}

// checkPrivateDir refuses a credentials folder that is a symlink or belongs to
// another user, so tokens are never written somewhere the user doesn't control.
func checkPrivateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect credentials folder: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("credentials folder %s must be a real directory, not a symlink", path)
	}
	if !ownedByCurrentUser(info) {
		return fmt.Errorf("credentials folder %s belongs to another user", path)
	}
	return nil
}

func readPrivate(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("credential is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("credential file %s is accessible by other users; run chmod 600 on it", path)
	}
	return os.ReadFile(path)
}

// Delete removes an agent's token and metadata. Missing files are not an error.
func (s Store) Delete(tenantSlug, agentID string) error {
	if err := validate(Metadata{TenantSlug: tenantSlug, AgentID: agentID, Server: "-"}); err != nil {
		return err
	}
	_, tokenPath, metaPath := s.paths(tenantSlug, agentID)
	for _, p := range []string{metaPath, tokenPath} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete credential: %w", err)
		}
	}
	return nil
}
