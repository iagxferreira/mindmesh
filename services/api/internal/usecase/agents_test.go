package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeAgents struct {
	created []NewAgent
	calls   [][]string
	limit   int
	expires time.Time
	err     error
}

func (f *fakeAgents) CreateAgent(_ context.Context, n NewAgent, limit int) (Agent, error) {
	f.created, f.limit = append(f.created, n), limit
	return Agent{Name: n.Name}, f.err
}
func (f *fakeAgents) ListAgents(_ context.Context, tenant, owner string) ([]Agent, error) {
	f.calls = append(f.calls, []string{tenant, owner})
	return nil, f.err
}
func (f *fakeAgents) RotateAgent(_ context.Context, tenant, owner, id string, _ []byte, expires time.Time) (Agent, error) {
	f.calls, f.expires = append(f.calls, []string{tenant, owner, id}), expires
	return Agent{ID: id}, f.err
}
func (f *fakeAgents) DeleteAgent(_ context.Context, tenant, owner, id string) error {
	f.calls = append(f.calls, []string{tenant, owner, id})
	return f.err
}

const agentID = "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1"

func agentSessions() *GetSession {
	accounts := &fakeAccounts{session: Session{
		Account:   Account{User: User{ID: "owner"}, Tenant: Tenant{ID: "tenant"}},
		ExpiresAt: fixed.Add(time.Hour),
	}}
	return &GetSession{Sessions: accounts, Tokens: fakeDigester{}, Now: func() time.Time { return fixed }}
}

func TestCreateAgent(t *testing.T) {
	ctx := context.Background()
	store := &fakeAgents{}
	create := &CreateAgent{Sessions: agentSessions(), Agents: store, Tokens: fakeTokens{}, Now: func() time.Time { return fixed }}

	got, err := create.Execute(ctx, "ok", CreateAgentInput{Name: "  Coder ", Scopes: []string{"requests:read", "knowledge:read"}})
	if err != nil || got.Token != "token" {
		t.Fatal(got, err)
	}
	n := store.created[0]
	if n.TenantID != "tenant" || n.OwnerID != "owner" || n.Name != "Coder" || store.limit != 20 ||
		!slices.Equal(n.Scopes, []string{"knowledge:read", "requests:read"}) ||
		!n.CreatedAt.Equal(fixed.Truncate(time.Microsecond)) || n.ExpiresAt.Sub(n.CreatedAt) != 90*24*time.Hour {
		t.Fatalf("%+v", n)
	}
	for _, bad := range []CreateAgentInput{
		{"", Scopes[:1]}, {"a\nb", Scopes[:1]}, {strings.Repeat("é", 101), Scopes[:1]},
		{"a", nil}, {"a", []string{}}, {"a", []string{""}}, {"a", []string{"admin"}},
		{"a", []string{"knowledge:read", "knowledge:read"}}, {"a", append(slices.Clone(Scopes), "requests:read")},
	} {
		var invalid *ValidationError
		if _, err := create.Execute(ctx, "ok", bad); !errors.As(err, &invalid) || len(invalid.Fields) != 1 {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, err := create.Execute(ctx, "malformed", CreateAgentInput{"a", Scopes}); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	if len(store.created) != 1 {
		t.Fatal("rejected input reached storage")
	}
	store.err = ErrAgentLimit
	if got, err := create.Execute(ctx, "ok", CreateAgentInput{"a", Scopes}); !errors.Is(err, ErrAgentLimit) || got.Token != "" {
		t.Fatal(got, err)
	}
}

func TestListRotateRevokeUseSessionIdentity(t *testing.T) {
	ctx := context.Background()
	store := &fakeAgents{}
	list := &ListAgents{Sessions: agentSessions(), Agents: store}
	rotate := &RotateAgentCredential{Sessions: agentSessions(), Agents: store, Tokens: fakeTokens{}, Now: func() time.Time { return fixed }}
	revoke := &RevokeAgent{Sessions: agentSessions(), Agents: store}

	if _, err := list.Execute(ctx, "ok"); err != nil {
		t.Fatal(err)
	}
	if got, err := rotate.Execute(ctx, "ok", agentID); err != nil || got.Token != "token" {
		t.Fatal(got, err)
	}
	if err := revoke.Execute(ctx, "ok", agentID); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"tenant", "owner"}, {"tenant", "owner", agentID}, {"tenant", "owner", agentID}}
	if !slices.EqualFunc(store.calls, want, slices.Equal) || !store.expires.Equal(fixed.Truncate(time.Microsecond).Add(AgentTTL)) {
		t.Fatal(store.calls, store.expires)
	}
	for _, id := range []string{"", "x", strings.ToUpper(agentID), agentID + "'", "{" + agentID + "}"} {
		_, rotateErr := rotate.Execute(ctx, "ok", id)
		if !errors.Is(rotateErr, ErrNotFound) || !errors.Is(revoke.Execute(ctx, "ok", id), ErrNotFound) {
			t.Errorf("%q: %v", id, rotateErr)
		}
	}
	// Authentication comes before any hint about the ID.
	if err := revoke.Execute(ctx, "malformed", "x"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	if len(store.calls) != 3 {
		t.Fatal("rejected request reached storage")
	}
	store.err = ErrNotFound
	if got, err := rotate.Execute(ctx, "ok", agentID); !errors.Is(err, ErrNotFound) || got.Token != "" {
		t.Fatal(got, err)
	}
}
