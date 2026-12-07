package postgres_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
)

func newAgent(account usecase.Account, name string, at time.Time) usecase.NewAgent {
	return usecase.NewAgent{
		TenantID: account.Tenant.ID, OwnerID: account.User.ID, Name: name, Scopes: []string{"knowledge:read"},
		TokenDigest: digest(), CreatedAt: at, ExpiresAt: at.Add(usecase.AgentTTL),
	}
}

func TestStoreAgentsAreOwnerScoped(t *testing.T) {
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
	// A second user in tenant A: RLS alone would not separate these two.
	colleague := a
	if err := admin.QueryRow(ctx, `INSERT INTO app.users (tenant_id, name, email, password_hash, role)
		VALUES ($1, 'Sam', 'sam@example.com', 'h', 'admin') RETURNING id`, a.Tenant.ID).Scan(&colleague.User.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	input := newAgent(a, "first", now)
	first, err := store.CreateAgent(ctx, input, 20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateAgent(ctx, newAgent(a, "second", now.Add(time.Millisecond)), 20)
	if err != nil {
		t.Fatal(err)
	}
	if first.OwnerID != a.User.ID || first.TenantID != a.Tenant.ID || first.LastUsedAt != nil ||
		!first.ExpiresAt.Equal(input.ExpiresAt) || !slices.Equal(first.Scopes, input.Scopes) {
		t.Fatalf("%+v", first)
	}
	if count(t, admin, "SELECT count(*) FROM app.agents WHERE id = $1 AND token_hash = $2", first.ID, input.TokenDigest) != 1 {
		t.Fatal("digest not stored")
	}
	list, err := store.ListAgents(ctx, a.Tenant.ID, a.User.ID)
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatal(list, err)
	}
	for _, other := range []usecase.Account{colleague, b} {
		if list, err := store.ListAgents(ctx, other.Tenant.ID, other.User.ID); err != nil || len(list) != 0 {
			t.Fatal("foreign agents listed", list, err)
		}
		if _, err := store.RotateAgent(ctx, other.Tenant.ID, other.User.ID, first.ID, digest(), now.Add(time.Hour)); !errors.Is(err, usecase.ErrNotFound) {
			t.Fatal(err)
		}
		if err := store.DeleteAgent(ctx, other.Tenant.ID, other.User.ID, first.ID); !errors.Is(err, usecase.ErrNotFound) {
			t.Fatal(err)
		}
	}
	replacement := digest()
	rotated, err := store.RotateAgent(ctx, a.Tenant.ID, a.User.ID, first.ID, replacement, now.Add(time.Hour))
	if err != nil || rotated.ID != first.ID || !rotated.ExpiresAt.Equal(now.Add(time.Hour)) || !rotated.CreatedAt.Equal(first.CreatedAt) {
		t.Fatal(rotated, err)
	}
	resolve := "SELECT count(*) FROM auth.resolve_agent_token($1)"
	if count(t, admin, resolve, input.TokenDigest) != 0 || count(t, admin, resolve, replacement) != 1 {
		t.Fatal("rotation did not swap tokens")
	}
	if err := store.DeleteAgent(ctx, a.Tenant.ID, a.User.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteAgent(ctx, a.Tenant.ID, a.User.ID, first.ID); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if count(t, admin, resolve, replacement) != 0 {
		t.Fatal("revoked token resolves")
	}
}

func TestAgentLimitUnderConcurrency(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	const limit, attempts = 3, 12
	results := make(chan error, attempts)
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			_, err := store.CreateAgent(ctx, newAgent(a, "racer", time.Now()), limit)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	created := 0
	for err := range results {
		if err == nil {
			created++
		} else if !errors.Is(err, usecase.ErrAgentLimit) {
			t.Fatal(err)
		}
	}
	if created != limit || count(t, admin, "SELECT count(*) FROM app.agents") != limit {
		t.Fatalf("created %d, limit %d", created, limit)
	}
}
