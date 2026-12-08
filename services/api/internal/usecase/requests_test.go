package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeRequests struct {
	calls     int
	created   NewRequest
	closed    [2]string
	createErr error
}

func (f *fakeRequests) ListRequests(_ context.Context, _ Viewer, limit int) ([]Request, error) {
	f.calls++
	if limit != 100 {
		return nil, errors.New("limit")
	}
	return []Request{}, nil
}
func (f *fakeRequests) FindRequest(context.Context, Viewer, string) (Request, error) {
	f.calls++
	return Request{}, nil
}
func (f *fakeRequests) CloseRequest(_ context.Context, _ Viewer, _, status, body string) (Request, error) {
	f.calls++
	f.closed = [2]string{status, body}
	return Request{}, nil
}
func (f *fakeRequests) DeferRequest(context.Context, Viewer, string, *time.Time) (Request, error) {
	f.calls++
	return Request{}, nil
}
func (f *fakeRequests) ListTeammates(context.Context, AgentIdentity) ([]Teammate, error) {
	f.calls++
	return nil, nil
}
func (f *fakeRequests) CreateRequest(_ context.Context, _ AgentIdentity, n NewRequest, limit int) (Request, error) {
	f.calls++
	f.created = n
	if limit != 20 {
		return Request{}, errors.New("limit")
	}
	return Request{}, f.createErr
}
func (f *fakeRequests) FindAgentRequest(context.Context, AgentIdentity, string) (Request, error) {
	f.calls++
	return Request{}, nil
}

func TestRespondToRequest(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	now := func() time.Time { return fixed }
	respond := &RespondToRequest{Sessions: sessionAs(RoleMember, false), Requests: store, Now: now}
	if _, err := respond.Answer(ctx, "ok", agentID, "  line one\n\tline two  "); err != nil || store.closed != [2]string{"answered", "line one\n\tline two"} {
		t.Fatal(err, store.closed)
	}
	if _, err := respond.Decline(ctx, "ok", agentID, strings.Repeat("é", 8000)); err != nil || store.closed[0] != "declined" {
		t.Fatal(err)
	}
	var invalid *ValidationError
	for _, text := range []string{"", " \n ", "a\x00b", "a\r\nb", "a\x1bb", strings.Repeat("a", 8001)} {
		if _, err := respond.Answer(ctx, "ok", agentID, text); !errors.As(err, &invalid) {
			t.Fatalf("%q: %v", text, err)
		}
	}
	soon, far, past := fixed.Add(30*24*time.Hour), fixed.Add(30*24*time.Hour+time.Second), fixed
	for _, c := range []struct {
		until *time.Time
		ok    bool
	}{{nil, true}, {&soon, true}, {&far, false}, {&past, false}} {
		if _, err := respond.Defer(ctx, "ok", agentID, c.until); (err == nil) != c.ok {
			t.Fatal(c.until, err)
		}
	}
	if _, err := respond.Get(ctx, "ok", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	respond.Sessions = sessionAs(RoleMember, true)
	if _, err := respond.Get(ctx, "ok", agentID); !errors.Is(err, ErrPasswordChangeRequired) {
		t.Fatal(err)
	}
}

func TestAgentRequests(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	requests := &AgentRequests{Requests: store, Now: func() time.Time { return fixed }}
	none := AgentIdentity{Scopes: []string{"knowledge:read"}}
	var scope *MissingScopeError
	_, teammatesErr := requests.Teammates(ctx, none)
	_, askErr := requests.Ask(ctx, none, "t", "b", "")
	_, getErr := requests.Get(ctx, none, agentID)
	for err, want := range map[error]string{teammatesErr: "requests:create", askErr: "requests:create", getErr: "requests:read"} {
		if !errors.As(err, &scope) || scope.Scope != want {
			t.Fatal(err)
		}
	}
	if store.calls != 0 {
		t.Fatal("unscoped call reached storage")
	}
	agent := AgentIdentity{Scopes: []string{scopeAsk, scopeRead}}
	if _, err := requests.Ask(ctx, agent, " Title ", " Body ", " Kim@Example.com "); err != nil ||
		store.created.Title != "Title" || store.created.Body != "Body" || store.created.AddresseeEmail != "kim@example.com" {
		t.Fatal(err, store.created)
	}
	var invalid *ValidationError
	if _, err := requests.Ask(ctx, agent, strings.Repeat("a", 201), "", "nobody"); !errors.As(err, &invalid) || len(invalid.Fields) != 3 {
		t.Fatal(err)
	}
	store.createErr = ErrNotFound
	if _, err := requests.Ask(ctx, agent, "t", "b", "gone@example.com"); !errors.As(err, &invalid) || invalid.Fields["to"] == "" {
		t.Fatal(err)
	}
	if _, err := requests.Get(ctx, agent, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
