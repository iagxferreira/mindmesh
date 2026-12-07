package security

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestArgon2id(t *testing.T) {
	ctx := context.Background()
	h := NewArgon2id(1)
	first, err := h.Hash(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := h.Hash(ctx, "correct horse battery")
	if first == second || !strings.HasPrefix(first, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(first, "correct") {
		t.Fatal("unexpected encoding or reused salt")
	}
	for password, want := range map[string]bool{"correct horse battery": true, "correct horse batterY": false, "correct horse battery ": false} {
		if ok, err := h.Verify(ctx, first, password); err != nil || ok != want {
			t.Errorf("%q: %v %v", password, ok, err)
		}
	}
	for _, bad := range []string{
		"", "plain", strings.Replace(first, "argon2id", "argon2i", 1),
		strings.Replace(first, "m=19456", "m=4294967295", 1), strings.Replace(first, "t=2", "t=100", 1),
		strings.Replace(first, "p=1", "p=0", 1), strings.Replace(first, "p=1", "p=1x", 1), first[:len(first)-30],
	} {
		if ok, err := h.Verify(ctx, bad, "correct horse battery"); ok || err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := h.Hash(cancelled, "correct horse battery"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func BenchmarkArgon2id(b *testing.B) {
	h := NewArgon2id(1)
	for b.Loop() {
		if _, err := h.Hash(context.Background(), "correct horse battery"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestTokens(t *testing.T) {
	tokens := Tokens{}
	a, digestA, err := tokens.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _, _ := tokens.NewToken()
	again, ok := tokens.Digest(a)
	if a == b || len(a) != 43 || len(digestA) != 32 || !ok || !bytes.Equal(again, digestA) {
		t.Fatal("bad token")
	}
	for _, bad := range []string{"", "short", a + "x", a[:42] + "=", a[:42] + " "} {
		if _, ok := tokens.Digest(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAgentTokens(t *testing.T) {
	agents := AgentTokens{}
	token, digest, err := agents.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	again, ok := agents.Digest(token)
	if len(token) != 47 || !strings.HasPrefix(token, "mma_") || strings.Contains(token, "=") || !ok || !bytes.Equal(again, digest) {
		t.Fatal("bad agent token")
	}
	session, _, _ := Tokens{}.NewToken()
	if _, ok := agents.Digest(session); ok {
		t.Fatal("session token accepted as agent token")
	}
	if _, ok := (Tokens{}).Digest(token); ok {
		t.Fatal("agent token accepted as session token")
	}
	for _, bad := range []string{"", "mma_", token[:46], token + "a", "MMA_" + token[4:], "mmb_" + token[4:]} {
		if _, ok := agents.Digest(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
