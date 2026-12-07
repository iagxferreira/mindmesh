package postgres_test

import (
	"errors"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
)

func TestStoreAgentAccess(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.RegisterTenant(ctx, newTenant("bravo"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	input := newAgent(a, "coder", now)
	agent, err := store.CreateAgent(ctx, input, 20)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := store.FindAgentCredential(ctx, input.TokenDigest)
	if err != nil || identity.AgentID != agent.ID || identity.TenantID != a.Tenant.ID || identity.OwnerID != a.User.ID {
		t.Fatal(identity, err)
	}
	if _, err := store.FindAgentCredential(ctx, digest()); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
	lastUsed := func() time.Time {
		t.Helper()
		list, err := store.ListAgents(ctx, a.Tenant.ID, a.User.ID)
		if err != nil || len(list) != 1 || list[0].LastUsedAt == nil {
			t.Fatal(list, err)
		}
		return *list[0].LastUsedAt
	}
	for _, step := range []struct{ at, want time.Duration }{
		{0, 0}, {59 * time.Second, 0}, {time.Minute, time.Minute}, {90 * time.Second, time.Minute},
	} {
		at := now.Add(step.at)
		if err := store.TouchAgent(ctx, identity, at, at.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := lastUsed(); !got.Equal(now.Add(step.want)) {
			t.Fatalf("after %v: %v", step.at, got.Sub(now))
		}
	}
	profile, err := store.ReadAgentProfile(ctx, identity)
	if err != nil || profile.Agent.ID != agent.ID || profile.Owner != a.User || profile.Tenant != a.Tenant {
		t.Fatal(profile, err)
	}
	// An identity pointed at another tenant finds nothing under RLS.
	foreign := identity
	foreign.TenantID, foreign.OwnerID = b.Tenant.ID, b.User.ID
	if _, err := store.ReadAgentProfile(ctx, foreign); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
	if err := store.DeleteAgent(ctx, a.Tenant.ID, a.User.ID, agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadAgentProfile(ctx, identity); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
}
