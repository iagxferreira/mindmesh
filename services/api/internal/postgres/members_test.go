package postgres_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
)

func invitationFor(account usecase.Account, email string) usecase.NewInvitation {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return usecase.NewInvitation{TenantID: account.Tenant.ID, Email: email, CodeDigest: digest(), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
}

func acceptance(slug string, code []byte) usecase.Acceptance {
	return usecase.Acceptance{
		TenantSlug: slug, Name: "Joiner", PasswordHash: "joined-hash", CodeDigest: code,
		TokenDigest: digest(), ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestInvitationsAndMembers(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, _ := store.RegisterTenant(ctx, newTenant("alpha"))
	b, err := store.RegisterTenant(ctx, newTenant("bravo"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateInvitation(ctx, invitationFor(a, a.User.Email)); !errors.Is(err, usecase.ErrEmailTaken) {
		t.Fatal(err)
	}
	first, second := invitationFor(a, "sam@example.com"), invitationFor(a, "sam@example.com")
	old, err := store.CreateInvitation(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.CreateInvitation(ctx, second)
	if err != nil || current.ID == old.ID {
		t.Fatal(current, err)
	}
	if list, err := store.ListInvitations(ctx, a.Tenant.ID, time.Now()); err != nil || len(list) != 1 || list[0].ID != current.ID {
		t.Fatal(list, err)
	}
	if list, _ := store.ListInvitations(ctx, a.Tenant.ID, time.Now().Add(2*time.Hour)); len(list) != 0 {
		t.Fatal("expired invitation listed")
	}
	if list, _ := store.ListInvitations(ctx, b.Tenant.ID, time.Now()); len(list) != 0 {
		t.Fatal("foreign invitation listed")
	}
	if err := store.DeleteInvitation(ctx, b.Tenant.ID, current.ID); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	// Replaced code, wrong workspace, and unknown workspace are all unusable.
	for _, attempt := range []usecase.Acceptance{
		acceptance("alpha", first.CodeDigest), acceptance("bravo", second.CodeDigest), acceptance("nobody", second.CodeDigest),
	} {
		if _, err := store.AcceptInvitation(ctx, attempt); !errors.Is(err, usecase.ErrInvalidInvitation) {
			t.Fatal(err)
		}
	}
	joined, err := store.AcceptInvitation(ctx, acceptance("alpha", second.CodeDigest))
	if err != nil || joined.User.Role != "member" || joined.User.Email != "sam@example.com" || joined.Tenant != a.Tenant || joined.MustChangePassword {
		t.Fatal(joined, err)
	}
	if _, err := store.AcceptInvitation(ctx, acceptance("alpha", second.CodeDigest)); !errors.Is(err, usecase.ErrInvalidInvitation) {
		t.Fatal("code reused", err)
	}
	// Expired and revoked codes.
	expired := invitationFor(a, "late@example.com")
	invitation, err := store.CreateInvitation(ctx, expired)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, admin, "UPDATE app.invitations SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 second'")
	if _, err := store.AcceptInvitation(ctx, acceptance("alpha", expired.CodeDigest)); !errors.Is(err, usecase.ErrInvalidInvitation) {
		t.Fatal(err)
	}
	if err := store.DeleteInvitation(ctx, a.Tenant.ID, invitation.ID); err != nil {
		t.Fatal(err)
	}
	member, err := store.CreateMember(ctx, usecase.NewMember{TenantID: a.Tenant.ID, Name: "Kim", Email: "kim@example.com", PasswordHash: "temp"})
	if err != nil || member.Role != "member" {
		t.Fatal(member, err)
	}
	if _, err := store.CreateMember(ctx, usecase.NewMember{TenantID: a.Tenant.ID, Name: "Kim", Email: "kim@example.com", PasswordHash: "x"}); !errors.Is(err, usecase.ErrEmailTaken) {
		t.Fatal(err)
	}
	if members, err := store.ListMembers(ctx, a.Tenant.ID); err != nil || len(members) != 3 {
		t.Fatal(members, err)
	}
	if members, _ := store.ListMembers(ctx, b.Tenant.ID); len(members) != 1 {
		t.Fatal("foreign members visible")
	}
}

func TestInvitationSingleUseRace(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, err := store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	invitation := invitationFor(a, "sam@example.com")
	if _, err := store.CreateInvitation(ctx, invitation); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	var wg sync.WaitGroup
	for range cap(results) {
		wg.Go(func() {
			_, err := store.AcceptInvitation(ctx, acceptance("alpha", invitation.CodeDigest))
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else if !errors.Is(err, usecase.ErrInvalidInvitation) {
			t.Fatal(err)
		}
	}
	if winners != 1 || count(t, admin, "SELECT count(*) FROM app.users") != 2 || count(t, admin, "SELECT count(*) FROM app.sessions") != 2 {
		t.Fatal("invitation used", winners, "times")
	}
}

func TestPasswordChangeAndRuntimeLimits(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	newA := newTenant("alpha")
	a, err := store.RegisterTenant(ctx, newA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateMember(ctx, usecase.NewMember{TenantID: a.Tenant.ID, Name: "Kim", Email: "kim@example.com", PasswordHash: "temp"}); err != nil {
		t.Fatal(err)
	}
	credentials, err := store.FindCredentials(ctx, "alpha", "kim@example.com")
	if err != nil {
		t.Fatal(err)
	}
	keep, other := digest(), digest()
	for _, hash := range [][]byte{keep, other} {
		account, err := store.IssueSession(ctx, a.Tenant.ID, credentials.UserID, hash, time.Now().Add(time.Hour))
		if err != nil || !account.MustChangePassword {
			t.Fatal(account, err)
		}
	}
	if hash, err := store.SessionPassword(ctx, keep); err != nil || hash != "temp" {
		t.Fatal(hash, err)
	}
	if _, err := store.SessionPassword(ctx, digest()); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal(err)
	}
	if changed, err := store.ReplacePassword(ctx, keep, "stale", "new"); changed || err != nil {
		t.Fatal("swapped a stale hash", err)
	}
	if changed, err := store.ReplacePassword(ctx, keep, "temp", "new"); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if session, err := store.FindSession(ctx, keep); err != nil || session.MustChangePassword {
		t.Fatal(session, err)
	}
	if _, err := store.FindSession(ctx, other); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal("other session survived", err)
	}
	if _, err := store.FindSession(ctx, newA.TokenDigest); err != nil {
		t.Fatal("another user's session was revoked", err)
	}

	conn := pgtest.Connect(t, db.RuntimeURL)
	b := mustRegister(t, conn, "bravo")
	tx := inTenant(t, conn, a.Tenant.ID)
	for _, statement := range []string{
		"SELECT password_hash FROM app.users", "UPDATE app.users SET role = 'admin'",
		"UPDATE app.users SET password_hash = 'x'", "SELECT code_hash FROM app.invitations",
		"UPDATE app.invitations SET email = 'a@b.co'", "SET ROLE mindmesh_join", "SET ROLE mindmesh_password",
	} {
		expectCode(t, tx, "42501", statement)
	}
	insert := "INSERT INTO app.users (tenant_id, name, email, password_hash, role, must_change_password) VALUES ($1,'n',$2,'h',$3,$4)"
	expectCode(t, tx, "42501", insert, a.Tenant.ID, "x@example.com", "admin", true)
	expectCode(t, tx, "42501", insert, a.Tenant.ID, "x@example.com", "member", false)
	expectCode(t, tx, "42501", insert, b.tenant, "x@example.com", "member", true)
	expectCode(t, tx, "42501", `INSERT INTO app.invitations (tenant_id, email, code_hash, created_at, expires_at)
		VALUES ($1, 'x@example.com', $2, now(), now() + interval '1 hour')`, b.tenant, digest())
	if count(t, admin, "SELECT count(*) FROM app.users WHERE role = 'admin'") != 2 {
		t.Fatal("unexpected admin")
	}
}
