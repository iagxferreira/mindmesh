package usecase

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeMembers struct {
	calls   int
	member  NewMember
	invite  NewInvitation
	accept  Acceptance
	current string
	swapped [2]string
	changed bool
}

func (f *fakeMembers) ListMembers(context.Context, string) ([]Member, error) {
	f.calls++
	return nil, nil
}
func (f *fakeMembers) CreateMember(_ context.Context, m NewMember) (Member, error) {
	f.calls++
	f.member = m
	return Member{}, nil
}
func (f *fakeMembers) ListInvitations(context.Context, string, time.Time) ([]Invitation, error) {
	f.calls++
	return nil, nil
}
func (f *fakeMembers) CreateInvitation(_ context.Context, i NewInvitation) (Invitation, error) {
	f.calls++
	f.invite = i
	return Invitation{Email: i.Email}, nil
}
func (f *fakeMembers) DeleteInvitation(context.Context, string, string) error {
	f.calls++
	return nil
}
func (f *fakeMembers) AcceptInvitation(_ context.Context, a Acceptance) (Account, error) {
	f.calls++
	f.accept = a
	return Account{}, nil
}
func (f *fakeMembers) SessionPassword(context.Context, []byte) (string, error) { return f.current, nil }
func (f *fakeMembers) ReplacePassword(_ context.Context, _ []byte, from, to string) (bool, error) {
	f.swapped = [2]string{from, to}
	return f.changed, nil
}

func sessionAs(role string, mustChange bool) *GetSession {
	accounts := &fakeAccounts{session: Session{
		Account:   Account{User: User{ID: "u", Role: role}, Tenant: Tenant{ID: "tenant"}, MustChangePassword: mustChange},
		ExpiresAt: fixed.Add(time.Hour),
	}}
	return &GetSession{Sessions: accounts, Tokens: fakeDigester{}, Now: func() time.Time { return fixed }}
}

func TestMemberAuthorization(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		role       string
		mustChange bool
		token      string
		list, rest error
	}{
		{RoleAdmin, false, "ok", nil, nil},
		{RoleMember, false, "ok", nil, ErrForbidden},
		{RoleAdmin, true, "ok", ErrPasswordChangeRequired, ErrPasswordChangeRequired},
		{RoleAdmin, false, "malformed", ErrUnauthenticated, ErrUnauthenticated},
	} {
		store := &fakeMembers{}
		members := &Members{Sessions: sessionAs(c.role, c.mustChange), Store: store, Passwords: fakeHasher{}, Codes: fakeTokens{}, Now: func() time.Time { return fixed }}
		_, listErr := members.List(ctx, c.token)
		_, createErr := members.Create(ctx, c.token, CreateMemberInput{" Sam ", "Sam@Example.com", "temporary-password"})
		_, invitationsErr := members.Invitations(ctx, c.token)
		_, code, inviteErr := members.Invite(ctx, c.token, " New@Example.com ")
		revokeErr := members.Revoke(ctx, c.token, agentID)
		if !errors.Is(listErr, c.list) {
			t.Fatal(c, listErr)
		}
		for _, err := range []error{createErr, invitationsErr, inviteErr, revokeErr} {
			if !errors.Is(err, c.rest) {
				t.Fatal(c, err)
			}
		}
		if c.rest != nil && (code != "" || (c.list != nil && store.calls != 0)) {
			t.Fatal("denied request reached storage", c)
		}
		if c.rest == nil {
			if store.member != (NewMember{"tenant", "Sam", "sam@example.com", "hashed:temporary-password"}) ||
				store.invite.Email != "new@example.com" || store.invite.ExpiresAt.Sub(store.invite.CreatedAt) != 7*24*time.Hour || code != "token" {
				t.Fatalf("%+v %+v", store.member, store.invite)
			}
			if !errors.Is(members.Revoke(ctx, "ok", "nope"), ErrNotFound) {
				t.Fatal("malformed id")
			}
		}
	}
}

func TestJoinAndChangePassword(t *testing.T) {
	ctx := context.Background()
	store := &fakeMembers{current: "hashed:current-password", changed: true}
	join := &Join{Invitations: store, Codes: fakeDigester{}, Passwords: fakeHasher{}, Tokens: fakeTokens{}, Now: func() time.Time { return fixed }}
	got, err := join.Execute(ctx, JoinInput{"acme", "code", " Sam ", "joining-password"})
	if err != nil || got.Token != "token" || store.accept.Name != "Sam" || string(store.accept.CodeDigest) != "code" {
		t.Fatal(got, err, store.accept)
	}
	if _, err := join.Execute(ctx, JoinInput{"acme", "malformed", "Sam", "joining-password"}); !errors.Is(err, ErrInvalidInvitation) || store.calls != 1 {
		t.Fatal(err)
	}

	var verified []string
	change := &ChangePassword{Sessions: sessionAs(RoleMember, true), Store: store, Passwords: fakeVerifier{verified: &verified}}
	if err := change.Execute(ctx, "ok", "current-password", "replacement-password"); err != nil ||
		store.swapped != [2]string{"hashed:current-password", "hashed:replacement-password"} {
		t.Fatal(err, store.swapped)
	}
	if err := change.Execute(ctx, "ok", "wrong-password!", "replacement-password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatal(err)
	}
	var invalid *ValidationError
	if err := change.Execute(ctx, "ok", "current-password", "current-password"); !errors.As(err, &invalid) || invalid.Fields["newPassword"] == "" {
		t.Fatal(err)
	}
	store.changed = false
	if err := change.Execute(ctx, "ok", "current-password", "replacement-password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatal(err)
	}
	if err := change.Execute(ctx, "malformed", "x", "y"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
}
