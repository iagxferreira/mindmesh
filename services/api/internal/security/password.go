// Package security adapts maintained cryptography to the use case ports.
package security

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// OWASP's Argon2id baseline: 19 MiB, two iterations, one lane.
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	saltLength     = 16
	keyLength      = 32
)

// Argon2id hashes passwords with bounded concurrency, so memory use is bounded.
type Argon2id struct{ slots chan struct{} }

// NewArgon2id allows at most concurrency simultaneous derivations.
func NewArgon2id(concurrency int) *Argon2id {
	return &Argon2id{slots: make(chan struct{}, max(concurrency, 1))}
}

type params struct {
	memory, time uint32
	threads      uint8
}

func (a *Argon2id) derive(ctx context.Context, password string, salt []byte, p params, length uint32) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case a.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-a.slots }()
	return argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, length), nil
}

// Hash returns a self-describing PHC string with a random salt.
func (a *Argon2id) Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	p := params{argonMemoryKiB, argonTime, argonThreads}
	key, err := a.derive(ctx, password, salt, p, keyLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.memory, p.time, p.threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

var errMalformedHash = errors.New("malformed or out-of-bounds password hash")

// Verify compares in constant time. Stored parameters are bounded before use.
func (a *Argon2id) Verify(ctx context.Context, encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false, errMalformedHash
	}
	var p params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil ||
		parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.time, p.threads) ||
		p.threads < 1 || p.threads > 4 || p.time < 1 || p.time > 4 ||
		p.memory < 8*uint32(p.threads) || p.memory > 64*1024 {
		return false, errMalformedHash
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < saltLength || len(salt) > 64 {
		return false, errMalformedHash
	}
	want, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, errMalformedHash
	}
	got, err := a.derive(ctx, password, salt, p, uint32(len(want)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
