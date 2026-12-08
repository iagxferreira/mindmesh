package postgres_test

import (
	"errors"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
)

func TestStoreSessions(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	newA, newB := newTenant("alpha"), newTenant("bravo")
	a, err := store.RegisterTenant(ctx, newA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.RegisterTenant(ctx, newB)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := store.FindCredentials(ctx, "bravo", "alex@example.com")
	if err != nil || credentials != (usecase.Credentials{TenantID: b.Tenant.ID, UserID: b.User.ID, PasswordHash: "hash-bravo"}) {
		t.Fatal(credentials, err)
	}
	if _, err := store.FindCredentials(ctx, "charlie", "alex@example.com"); !errors.Is(err, usecase.ErrInvalidCredentials) {
		t.Fatal(err)
	}
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	second := digest()
	verified := usecase.Credentials{TenantID: a.Tenant.ID, UserID: a.User.ID, PasswordHash: "hash-alpha"}
	if account, err := store.IssueSession(ctx, verified, second, expires); err != nil || account != a {
		t.Fatal(account, err)
	}
	mismatched := digest()
	foreign := usecase.Credentials{TenantID: a.Tenant.ID, UserID: b.User.ID, PasswordHash: "hash-bravo"}
	if _, err := store.IssueSession(ctx, foreign, mismatched, expires); !errors.Is(err, usecase.ErrInvalidCredentials) {
		t.Fatal("issued a mismatched identity")
	}
	if _, err := store.FindSession(ctx, mismatched); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
	// Alternate tenants repeatedly over the same pool.
	for range 5 {
		for hash, want := range map[string]usecase.Account{string(second): a, string(newB.TokenDigest): b} {
			got, err := store.FindSession(ctx, []byte(hash))
			if err != nil || got.Account != want {
				t.Fatal(got, err)
			}
		}
	}
	if got, _ := store.FindSession(ctx, second); !got.ExpiresAt.Equal(expires) {
		t.Fatal(got.ExpiresAt, expires)
	}
	if ok, err := store.RevokeSession(ctx, second); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := store.RevokeSession(ctx, second); ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := store.FindSession(ctx, second); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
	if _, err := store.FindSession(ctx, newA.TokenDigest); err != nil {
		t.Fatal("other session was revoked", err)
	}
	exec(t, admin, "UPDATE app.sessions SET expires_at = now() WHERE token_hash = $1", newA.TokenDigest)
	if _, err := store.FindSession(ctx, newA.TokenDigest); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
}
