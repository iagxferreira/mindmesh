package postgres_test

import (
	"errors"
	"testing"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
)

func TestInviteDuringUncommittedAcceptance(t *testing.T) {
	db := pgtest.New(t)
	store, observer := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	invitation := invitationFor(a, "sam@example.com")
	if _, err := store.CreateInvitation(ctx, invitation); err != nil {
		t.Fatal(err)
	}
	join, err := pgtest.Connect(t, db.RuntimeURL).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer join.Rollback(ctx)
	exec(t, join, "SELECT * FROM auth.accept_invitation('alpha', $1, 'Sam', 'h', $2, now() + interval '1 hour')", invitation.CodeDigest, digest())

	result := make(chan error, 1)
	go func() {
		_, err := store.CreateInvitation(ctx, invitationFor(a, "sam@example.com"))
		result <- err
	}()
	waitFor(t, observer, 1, result)
	if err := join.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, result); !errors.Is(err, usecase.ErrEmailTaken) {
		t.Error("invited an address that was joining:", err)
	}
	if n := count(t, observer, "SELECT count(*) FROM app.invitations"); n != 0 {
		t.Errorf("%d invitation(s) left pending for a member", n)
	}
}

// Acceptance waits for an in-progress replacement without holding the row that
// the replacement deletes, so the two cannot deadlock.
func TestAcceptanceDuringInvitationReplacement(t *testing.T) {
	db := pgtest.New(t)
	store, observer := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	invitation := invitationFor(a, "sam@example.com")
	if _, err := store.CreateInvitation(ctx, invitation); err != nil {
		t.Fatal(err)
	}
	conn := pgtest.Connect(t, db.RuntimeURL)
	replacement := inTenant(t, conn, a.Tenant.ID)
	exec(t, replacement, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "email:"+a.Tenant.ID+":sam@example.com")

	result := make(chan error, 1)
	go func() {
		_, err := store.AcceptInvitation(ctx, acceptance("alpha", invitation.CodeDigest))
		result <- err
	}()
	waitFor(t, observer, 1, result)
	if len(result) != 0 {
		t.Fatal("acceptance ignored the address lock:", <-result)
	}
	exec(t, replacement, "DELETE FROM app.invitations WHERE email = 'sam@example.com'")
	if err := replacement.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, result); !errors.Is(err, usecase.ErrInvalidInvitation) {
		t.Error("replaced code accepted:", err)
	}
}
