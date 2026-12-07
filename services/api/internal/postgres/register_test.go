package postgres_test

import (
	"errors"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/postgres"
	"mindmesh.local/api/internal/usecase"
)

func openStore(t *testing.T, url string) *postgres.Store {
	t.Helper()
	store, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

func newTenant(slug string) usecase.NewTenant {
	return usecase.NewTenant{
		TenantName: "Workspace " + slug, TenantSlug: slug, UserName: "Alex", Email: "alex@example.com",
		PasswordHash: "hash-" + slug, TokenDigest: digest(), ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestStoreRegisterTenant(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.RegisterTenant(ctx, newTenant("bravo"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Tenant.Slug != "alpha" || a.Tenant.Name != "Workspace alpha" || a.User.TenantID != a.Tenant.ID ||
		a.User.Email != b.User.Email || a.User.ID == b.User.ID || b.Tenant.Slug != "bravo" || a.User.Role != "admin" {
		t.Fatalf("unexpected accounts: %+v %+v", a, b)
	}
	if _, err := store.RegisterTenant(ctx, newTenant("alpha")); !errors.Is(err, usecase.ErrSlugTaken) {
		t.Fatal(err)
	}
	if n := rows(t, admin); n != 6 {
		t.Fatalf("rows: %d", n)
	}
	// A failure while reading metadata, after the inserts, must roll everything back.
	exec(t, admin, "REVOKE SELECT (id, name, slug) ON app.tenants FROM mindmesh_api")
	if _, err := store.RegisterTenant(ctx, newTenant("charlie")); err == nil {
		t.Fatal("expected failure")
	}
	if n := rows(t, admin); n != 6 {
		t.Fatalf("partial registration committed: %d", n)
	}
}
