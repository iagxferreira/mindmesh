package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/postgres"
	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
)

const temporaryPassword = "temporary-password"

// plainVerifier treats the stored verifier as the password and runs a hook after
// a successful comparison, which is where a concurrent change can interleave.
type plainVerifier struct{ verified func() }

func (plainVerifier) Hash(_ context.Context, password string) (string, error) { return password, nil }

func (v *plainVerifier) Verify(_ context.Context, hash, password string) (bool, error) {
	if v.verified != nil {
		v.verified()
	}
	return hash == password, nil
}

type rotationFixture struct {
	db       pgtest.Database
	store    *postgres.Store
	observer *pgx.Conn
	login    *usecase.Login
	verifier *plainVerifier
	// session is the digest of the session that changes the password.
	session []byte
}

func newRotationFixture(t *testing.T) rotationFixture {
	t.Helper()
	db := pgtest.New(t)
	f := rotationFixture{db: db, store: openStore(t, db.RuntimeURL), observer: pgtest.Connect(t, db.AdminURL), verifier: &plainVerifier{}}
	a, err := f.store.RegisterTenant(ctx, newTenant("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateMember(ctx, usecase.NewMember{TenantID: a.Tenant.ID, Name: "Kim", Email: "kim@example.com", PasswordHash: temporaryPassword}); err != nil {
		t.Fatal(err)
	}
	f.login, err = usecase.NewLogin(ctx, f.store, f.verifier, security.Tokens{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.signIn()
	if err != nil {
		t.Fatal(err)
	}
	f.session, _ = security.Tokens{}.Digest(first.Token)
	return f
}

func (f rotationFixture) signIn() (usecase.Authentication, error) {
	return f.login.Execute(ctx, usecase.LoginInput{TenantSlug: "alpha", Email: "kim@example.com", Password: temporaryPassword})
}

// onlyRotatingSessionRemains counts the member's sessions.
func (f rotationFixture) onlyRotatingSessionRemains(t *testing.T) {
	t.Helper()
	if n := count(t, f.observer, `SELECT count(*) FROM app.sessions s JOIN app.users u ON u.id = s.user_id
		WHERE u.email = 'kim@example.com' AND s.token_hash <> $1`, f.session); n != 0 {
		t.Fatalf("%d session(s) from the replaced password survived", n)
	}
	if _, err := f.store.FindSession(ctx, f.session); err != nil {
		t.Fatal("the rotating session was lost", err)
	}
}

// waitFor polls until done reports true or enough backends wait on a lock.
func waitFor[T any](t *testing.T, observer *pgx.Conn, waiters int, done <-chan T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if len(done) > 0 || count(t, observer, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") >= waiters {
			return
		}
	}
	t.Fatal("neither finished nor blocked")
}

func receive[T any](t *testing.T, from <-chan T) (value T) {
	t.Helper()
	select {
	case value = <-from:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
	}
	return value
}

func TestLoginAfterCommittedPasswordChange(t *testing.T) {
	f := newRotationFixture(t)
	f.verifier.verified = func() {
		if changed, err := f.store.ReplacePassword(ctx, f.session, temporaryPassword, "replacement-password"); !changed || err != nil {
			t.Error("rotation failed", changed, err)
		}
	}
	got, err := f.signIn()
	if !errors.Is(err, usecase.ErrInvalidCredentials) || got.Token != "" {
		t.Error("a replaced password issued a session:", err)
	}
	f.onlyRotatingSessionRemains(t)
}

// The change is applied but not yet committed when the session is issued.
func TestLoginDuringUncommittedPasswordChange(t *testing.T) {
	f := newRotationFixture(t)
	rotation, err := pgtest.Connect(t, f.db.RuntimeURL).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rotation.Rollback(ctx)
	applied := make(chan struct{})
	f.verifier.verified = func() {
		defer close(applied)
		if n := count(t, rotation, "SELECT auth.change_password($1, $2, 'replacement-password')::int", f.session, temporaryPassword); n != 1 {
			t.Error("rotation failed")
		}
	}
	result := make(chan error, 1)
	go func() {
		_, err := f.signIn()
		result <- err
	}()
	receive(t, applied)
	waitFor(t, f.observer, 1, result)
	if err := rotation.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, result); !errors.Is(err, usecase.ErrInvalidCredentials) {
		t.Error("a replaced password issued a session:", err)
	}
	f.onlyRotatingSessionRemains(t)
}

// The session is inserted but not yet committed when the password changes, so
// the change must wait for it and then revoke it.
func TestPasswordChangeDuringSessionIssuance(t *testing.T) {
	f := newRotationFixture(t)
	gate, err := pgtest.Connect(t, f.db.AdminURL).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback(ctx)
	// Issuance reads tenant metadata after inserting; the change never does.
	locked := make(chan struct{})
	f.verifier.verified = func() {
		defer close(locked)
		exec(t, gate, "LOCK TABLE app.tenants IN ACCESS EXCLUSIVE MODE")
	}

	type outcome struct {
		auth usecase.Authentication
		err  error
	}
	issued := make(chan outcome, 1)
	go func() {
		auth, err := f.signIn()
		issued <- outcome{auth, err}
	}()
	receive(t, locked)
	waitFor(t, f.observer, 1, issued)
	rotated := make(chan error, 1)
	go func() {
		changed, err := f.store.ReplacePassword(ctx, f.session, temporaryPassword, "replacement-password")
		if err == nil && !changed {
			err = errors.New("password not changed")
		}
		rotated <- err
	}()
	waitFor(t, f.observer, 2, rotated)
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	login := receive(t, issued)
	if login.err != nil {
		t.Fatal("login that preceded the change failed", login.err)
	}
	if err := receive(t, rotated); err != nil {
		t.Fatal(err)
	}
	f.onlyRotatingSessionRemains(t)
}
