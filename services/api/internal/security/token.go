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

// AgentTokens creates agent credentials: the scanner-friendly prefix followed by
// 256 random bits. The digest covers the whole token.
type AgentTokens struct{}

// NewToken returns the secret token and its digest.
func (AgentTokens) NewToken() (string, []byte, error) {
	random, _, err := Tokens{}.NewToken()
	if err != nil {
		return "", nil, err
	}
	token := api.AgentTokenPrefix + random
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

// Digest returns the digest of a well-formed agent token.
func (AgentTokens) Digest(token string) ([]byte, bool) {
	random, found := strings.CutPrefix(token, api.AgentTokenPrefix)
	if _, ok := (Tokens{}).Digest(random); !found || !ok {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], true
}
