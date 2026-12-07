package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"mindmesh.local/shared/api"
)

const tokenBytes = 32

// Tokens creates opaque 256-bit session tokens. Only their SHA-256 is stored.
type Tokens struct{}

// NewToken returns the secret token and its digest.
func (t Tokens) NewToken() (string, []byte, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

// Digest returns the digest of a well-formed token.
func (Tokens) Digest(token string) ([]byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(tokenBytes) {
		return nil, false
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(token); err != nil {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], true
}

// AgentTokens creates agent credentials. The scanner-friendly prefix is followed
// by 256 random bits, and the digest covers the whole token.
type AgentTokens struct{}

// NewToken returns the secret token and its digest.
func (AgentTokens) NewToken() (string, []byte, error) { return prefixed(api.AgentTokenPrefix).new() }

// Digest returns the digest of a well-formed agent token.
func (AgentTokens) Digest(token string) ([]byte, bool) {
	return prefixed(api.AgentTokenPrefix).digest(token)
}

// InviteCodes creates single-use invite codes in the same shape.
type InviteCodes struct{}

// NewToken returns the secret code and its digest.
func (InviteCodes) NewToken() (string, []byte, error) { return prefixed(api.InviteCodePrefix).new() }

// Digest returns the digest of a well-formed invite code.
func (InviteCodes) Digest(code string) ([]byte, bool) {
	return prefixed(api.InviteCodePrefix).digest(code)
}

type prefixed string

func (p prefixed) new() (string, []byte, error) {
	random, _, err := Tokens{}.NewToken()
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256([]byte(string(p) + random))
	return string(p) + random, sum[:], nil
}

func (p prefixed) digest(token string) ([]byte, bool) {
	random, found := strings.CutPrefix(token, string(p))
	if _, ok := (Tokens{}).Digest(random); !found || !ok {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], true
}
