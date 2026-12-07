package usecase

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeCredentials struct {
	identity          AgentIdentity
	findErr, touchErr error
	touches           [][2]time.Time
}

func (f *fakeCredentials) FindAgentCredential(context.Context, []byte) (AgentIdentity, error) {
	return f.identity, f.findErr
}
func (f *fakeCredentials) TouchAgent(_ context.Context, _ AgentIdentity, now, notAfter time.Time) error {
	f.touches = append(f.touches, [2]time.Time{now, notAfter})
	return f.touchErr
}
func (f *fakeCredentials) ReadAgentProfile(_ context.Context, i AgentIdentity) (AgentProfile, error) {
	return AgentProfile{Agent: Agent{ID: i.AgentID}}, f.findErr
}

type throttle struct{ wait time.Duration }

func (t *throttle) Admit(string) (bool, time.Duration) { return t.wait == 0, t.wait }

func TestAuthenticateAgentAndWhoAmI(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	now := fixed
	store := &fakeCredentials{identity: AgentIdentity{AgentID: "a", ExpiresAt: fixed.Add(time.Second)}}
	limit := &throttle{}
	authenticate := &AuthenticateAgent{Agents: store, Tokens: fakeDigester{}, Throttle: limit, Now: func() time.Time { return now }}

	identity, err := authenticate.Execute(ctx, "ok")
	if err != nil || identity.AgentID != "a" {
		t.Fatal(identity, err)
	}
	if len(store.touches) != 1 || !store.touches[0][0].Equal(fixed) || store.touches[0][0].Sub(store.touches[0][1]) != time.Minute {
		t.Fatal(store.touches)
	}
	if profile, err := (&WhoAmI{Profiles: store}).Execute(ctx, identity); err != nil || profile.Agent.ID != "a" {
		t.Fatal(profile, err)
	}
	if _, err := authenticate.Execute(ctx, "malformed"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	now = fixed.Add(time.Second) // at expiry
	if _, err := authenticate.Execute(ctx, "ok"); !errors.Is(err, ErrUnauthenticated) || len(store.touches) != 1 {
		t.Fatal(err)
	}
	now = fixed
	limit.wait = time.Second
	var limited *RateLimitedError
	if got, err := authenticate.Execute(ctx, "ok"); !errors.As(err, &limited) || limited.Wait != time.Second ||
		got.AgentID != "" || len(store.touches) != 1 {
		t.Fatal("throttled agent was written or admitted", got, err, store.touches)
	}
	limit.wait = 0
	store.touchErr = boom
	if got, err := authenticate.Execute(ctx, "ok"); !errors.Is(err, boom) || got.AgentID != "" {
		t.Fatal(got, err)
	}
	store.findErr = boom
	if _, err := authenticate.Execute(ctx, "ok"); !errors.Is(err, boom) {
		t.Fatal("outage must not look like an auth result", err)
	}
}
