package postgres_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/postgres"
)

var ctx = context.Background()

type querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type account struct {
	tenant, user string
	hash         []byte
}

func digest() []byte {
	sum := sha256.Sum256([]byte(rand.Text()))
	return sum[:]
}

const registerSQL = "SELECT tenant_id, user_id FROM auth.register_tenant($1,$2,$3,$4,$5,$6,$7)"

func register(q querier, slug string, hash []byte, expires time.Time) (account, error) {
	a := account{hash: hash}
	err := q.QueryRow(ctx, registerSQL, "Workspace", slug, "Alex", "alex@example.com", "stored-hash-"+slug, hash, expires).
		Scan(&a.tenant, &a.user)
	return a, err
}

func mustRegister(t *testing.T, q querier, slug string) account {
	t.Helper()
	a, err := register(q, slug, digest(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func exec(t *testing.T, q querier, sql string, args ...any) pgconn.CommandTag {
	t.Helper()
	tag, err := q.Exec(ctx, sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return tag
}

func count(t *testing.T, q querier, sql string, args ...any) (n int) {
	t.Helper()
	if err := q.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// expectCode runs a statement in a savepoint when needed and requires a SQLSTATE.
func expectCode(t *testing.T, q interface {
	Begin(context.Context) (pgx.Tx, error)
}, code, sql string, args ...any) *pgconn.PgError {
	t.Helper()
	tx, err := q.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, sql, args...)
	var problem *pgconn.PgError
	if !errors.As(err, &problem) || problem.Code != code {
		t.Fatalf("%s: want SQLSTATE %s, got %v", sql, code, err)
	}
	return problem
}

func TestRuntimeRoleIsRestricted(t *testing.T) {
	db := pgtest.New(t)
	conn := pgtest.Connect(t, db.RuntimeURL)
	a := mustRegister(t, conn, "alpha")

	if n := count(t, conn, `SELECT count(*) FROM pg_roles r WHERE rolname = current_user AND current_user = 'mindmesh_api'
		AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication)
		AND NOT EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member = r.oid)`); n != 1 {
		t.Fatal("runtime role is privileged")
	}
	for _, statement := range []string{
		"SELECT password_hash FROM app.users",
		"SELECT * FROM app.users",
		"SELECT * FROM app.sessions",
		"INSERT INTO app.tenants (name, slug) VALUES ('x', 'xyz')",
		"UPDATE app.users SET name = 'x'",
		"DELETE FROM app.tenants",
		"DELETE FROM app.sessions",
		"INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at) VALUES (sha256('x'), gen_random_uuid(), gen_random_uuid(), now())",
		"TRUNCATE app.sessions",
		"DELETE FROM app.schema_migrations",
		"CREATE TABLE public.x (i int)",
		"CREATE TABLE auth.x (i int)",
		"CREATE TEMP TABLE x (i int)",
		"CREATE SCHEMA x",
		"SET ROLE mindmesh_register",
		"SET ROLE mindmesh_lookup",
		"SET ROLE mindmesh_session",
		"CREATE OR REPLACE FUNCTION auth.revoke_session(p_token_hash bytea) RETURNS boolean LANGUAGE sql AS 'SELECT true'",
		"ALTER TABLE app.users DISABLE ROW LEVEL SECURITY",
		"DROP POLICY users_isolation ON app.users",
	} {
		expectCode(t, conn, "42501", statement)
	}
	// row_security=off must not turn policies off for the runtime.
	exec(t, conn, "SET row_security = off")
	expectCode(t, conn, "42501", "SELECT id FROM app.users")
	if a.tenant == "" {
		t.Fatal("no tenant")
	}
}

func TestContextScopesReadsAndFailsClosed(t *testing.T) {
	db := pgtest.New(t)
	conn := pgtest.Connect(t, db.RuntimeURL)
	a, b := mustRegister(t, conn, "alpha"), mustRegister(t, conn, "bravo")
	visible := "SELECT (SELECT count(id) FROM app.tenants) + (SELECT count(id) FROM app.users)"

	if n := count(t, conn, visible); n != 0 {
		t.Fatalf("absent context saw %d rows", n)
	}
	for _, value := range []string{"", "00000000-0000-0000-0000-000000000000"} {
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, tx, "SELECT set_config('app.tenant_id', $1, true)", value)
		if n := count(t, tx, visible); n != 0 {
			t.Fatalf("context %q saw %d rows", value, n)
		}
		_ = tx.Rollback(ctx)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, tx, "SELECT set_config('app.tenant_id', 'not-a-uuid', true)")
	expectCode(t, tx, "22P02", "SELECT id FROM app.users")
	_ = tx.Rollback(ctx)

	for _, pair := range [][2]account{{a, b}, {b, a}} {
		own, foreign := pair[0], pair[1]
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, tx, "SELECT set_config('app.tenant_id', $1, true)", own.tenant)
		if n := count(t, tx, visible); n != 2 {
			t.Fatalf("own context saw %d rows", n)
		}
		if n := count(t, tx, "SELECT count(id) FROM app.users WHERE tenant_id = $1 OR id = $2", foreign.tenant, foreign.user); n != 0 {
			t.Fatal("foreign user visible")
		}
		if n := count(t, tx, "SELECT count(id) FROM app.tenants WHERE id = $1", foreign.tenant); n != 0 {
			t.Fatal("foreign tenant visible")
		}
		_ = tx.Rollback(ctx)
	}
}

// The runtime holds no write grants today. These grants exist only inside a
// rolled-back transaction, proving the policies themselves block foreign writes.
func TestPoliciesBlockForeignWrites(t *testing.T) {
	db := pgtest.New(t)
	runtime := pgtest.Connect(t, db.RuntimeURL)
	a, b := mustRegister(t, runtime, "alpha"), mustRegister(t, runtime, "bravo")
	admin := pgtest.Connect(t, db.AdminURL)
	tx, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec(t, tx, "GRANT SELECT, INSERT, UPDATE, DELETE ON app.tenants, app.users, app.sessions TO mindmesh_api")
	exec(t, tx, "SET LOCAL ROLE mindmesh_api")

	insertUser := "INSERT INTO app.users (tenant_id, name, email, password_hash, role, must_change_password) VALUES ($1, 'n', $2, 'h', 'member', true)"
	insertSession := "INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at) VALUES ($1, $2, $3, now() + interval '1 hour')"
	rls := func(sql string, args ...any) {
		t.Helper()
		if problem := expectCode(t, tx, "42501", sql, args...); !strings.Contains(problem.Message, "row-level security") {
			t.Fatalf("not rejected by RLS: %s", problem.Message)
		}
	}
	// Missing context permits no writes.
	rls(insertUser, a.tenant, "new@example.com")
	rls("INSERT INTO app.tenants (name, slug) VALUES ('x', 'charlie')")
	if tag := exec(t, tx, "DELETE FROM app.tenants"); tag.RowsAffected() != 0 {
		t.Fatal("deleted without context")
	}

	exec(t, tx, "SELECT set_config('app.tenant_id', $1, true)", a.tenant)
	for _, statement := range []string{
		"UPDATE app.tenants SET name = 'stolen' WHERE id = $1",
		"UPDATE app.users SET name = 'stolen' WHERE tenant_id = $1",
		"UPDATE app.sessions SET expires_at = now() WHERE tenant_id = $1",
		"DELETE FROM app.sessions WHERE tenant_id = $1",
		"DELETE FROM app.users WHERE tenant_id = $1",
		"DELETE FROM app.tenants WHERE id = $1",
	} {
		if tag := exec(t, tx, statement, b.tenant); tag.RowsAffected() != 0 {
			t.Fatalf("%s affected foreign rows", statement)
		}
	}
	rls(insertUser, b.tenant, "new@example.com")
	rls(insertSession, digest(), b.tenant, b.user)
	rls("INSERT INTO app.tenants (name, slug) VALUES ('x', 'charlie')")
	rls("UPDATE app.users SET tenant_id = $1 WHERE id = $2", b.tenant, a.user)
	rls("UPDATE app.sessions SET tenant_id = $1, user_id = $2", b.tenant, b.user)
	rls("UPDATE app.tenants SET id = gen_random_uuid()")
	// Allowed own-tenant writes work, and composite references still hold.
	exec(t, tx, insertUser, a.tenant, "second@example.com")
	exec(t, tx, insertSession, digest(), a.tenant, a.user)
	expectCode(t, tx, "23503", insertSession, digest(), a.tenant, b.user)
}

func TestContextDoesNotLeakAcrossPooledUse(t *testing.T) {
	db := pgtest.New(t)
	a := mustRegister(t, pgtest.Connect(t, db.RuntimeURL), "alpha")
	config, err := pgxpool.ParseConfig(db.RuntimeURL)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pid := count(t, pool, "SELECT pg_backend_pid()")
	for _, end := range []string{"COMMIT", "ROLLBACK", "failed statement"} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, tx, "SELECT set_config('app.tenant_id', $1, true)", a.tenant)
		if n := count(t, tx, "SELECT count(id) FROM app.users"); n != 1 {
			t.Fatal("context not applied")
		}
		switch end {
		case "COMMIT":
			err = tx.Commit(ctx)
		case "ROLLBACK":
			err = tx.Rollback(ctx)
		default:
			_, _ = tx.Exec(ctx, "SELECT 1/0")
			err = tx.Rollback(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		if n := count(t, pool, "SELECT count(id) FROM app.users"); n != 0 {
			t.Fatalf("context leaked after %s", end)
		}
		if got := count(t, pool, "SELECT pg_backend_pid()"); got != pid {
			t.Fatal("connection was not reused; test is inconclusive")
		}
	}
}

func rows(t *testing.T, admin *pgx.Conn) int {
	t.Helper()
	return count(t, admin, "SELECT (SELECT count(*) FROM app.tenants) + (SELECT count(*) FROM app.users) + (SELECT count(*) FROM app.sessions)")
}

func TestRegisterFunctionIsAtomic(t *testing.T) {
	db := pgtest.New(t)
	conn, admin := pgtest.Connect(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	future := time.Now().Add(time.Hour)
	first := mustRegister(t, conn, "alpha")
	if n := count(t, admin, `SELECT count(*) FROM app.sessions s JOIN app.users u ON u.id = s.user_id AND u.tenant_id = s.tenant_id
		JOIN app.tenants t ON t.id = u.tenant_id WHERE s.token_hash = $1 AND t.id = $2 AND u.id = $3
		AND t.slug = 'alpha' AND u.role = 'admin' AND u.email = 'alex@example.com'`, first.hash, first.tenant, first.user); n != 1 {
		t.Fatal("registration rows are inconsistent")
	}
	before := rows(t, admin)
	failures := []struct {
		code, slug string
		hash       []byte
		expires    time.Time
	}{
		{"23505", "alpha", digest(), future},                       // duplicate slug
		{"23505", "bravo", first.hash, future},                     // fails on the last insert
		{"23514", "bravo", []byte("short"), future},                // digest length
		{"23514", "Bad Slug", digest(), future},                    // slug syntax
		{"22023", "bravo", digest(), time.Now().Add(-time.Second)}, // already expired
	}
	for _, f := range failures {
		expectCode(t, conn, f.code, registerSQL, "W", f.slug, "N", "a@example.com", "h", f.hash, f.expires)
		if got := rows(t, admin); got != before {
			t.Fatalf("partial registration after %s: %d != %d", f.code, got, before)
		}
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustRegister(t, tx, "bravo")
	_ = tx.Rollback(ctx)
	if got := rows(t, admin); got != before {
		t.Fatal("rollback left rows")
	}
}

func TestConcurrentSlugRace(t *testing.T) {
	db := pgtest.New(t)
	admin := pgtest.Connect(t, db.AdminURL)
	conns := make([]*pgx.Conn, 6)
	for i := range conns {
		conns[i] = pgtest.Connect(t, db.RuntimeURL)
	}
	results := make(chan error, len(conns))
	var wg sync.WaitGroup
	for _, conn := range conns {
		wg.Go(func() {
			_, err := register(conn, "contested", digest(), time.Now().Add(time.Hour))
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		var problem *pgconn.PgError
		if err == nil {
			winners++
		} else if !errors.As(err, &problem) || problem.ConstraintName != "tenants_slug_key" {
			t.Fatal(err)
		}
	}
	if winners != 1 || rows(t, admin) != 3 {
		t.Fatalf("winners=%d rows=%d", winners, rows(t, admin))
	}
}

func TestSessionFunctions(t *testing.T) {
	db := pgtest.New(t)
	conn, admin := pgtest.Connect(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a, b := mustRegister(t, conn, "alpha"), mustRegister(t, conn, "bravo")

	var tenant, user, passwordHash string
	lookup := "SELECT tenant_id, user_id, password_hash FROM auth.lookup_credentials($1, $2)"
	if err := conn.QueryRow(ctx, lookup, "bravo", "alex@example.com").Scan(&tenant, &user, &passwordHash); err != nil {
		t.Fatal(err)
	}
	if tenant != b.tenant || user != b.user || passwordHash != "stored-hash-bravo" {
		t.Fatal("lookup crossed tenants")
	}
	for _, args := range [][2]string{{"charlie", "alex@example.com"}, {"alpha", "other@example.com"}, {"%", "%"}} {
		if err := conn.QueryRow(ctx, lookup, args[0], args[1]).Scan(&tenant, &user, &passwordHash); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("lookup %v: %v", args, err)
		}
	}

	issue := "SELECT auth.issue_session($1, $2, $3, $4)"
	future := time.Now().Add(time.Hour)
	expectCode(t, conn, "23503", issue, a.tenant, b.user, digest(), future)
	expectCode(t, conn, "23503", issue, b.tenant, a.user, digest(), future)
	expectCode(t, conn, "22023", issue, a.tenant, a.user, digest(), time.Now().Add(-time.Second))
	expectCode(t, conn, "23514", issue, a.tenant, a.user, []byte("short"), future)
	second := digest()
	exec(t, conn, issue, a.tenant, a.user, second, future)

	verifiedIssue := "SELECT auth.issue_verified_session($1, $2, $3, $4, $5)::int"
	for _, args := range [][3]string{
		{a.tenant, a.user, "stored-hash-bravo"},
		{a.tenant, b.user, "stored-hash-bravo"},
		{b.tenant, a.user, "stored-hash-alpha"},
	} {
		hash := digest()
		if count(t, conn, verifiedIssue, args[0], args[1], args[2], hash, future) != 0 ||
			count(t, admin, "SELECT count(*) FROM app.sessions WHERE token_hash = $1", hash) != 0 {
			t.Fatal("issued without a current matching credential", args)
		}
	}
	expectCode(t, conn, "22023", verifiedIssue, a.tenant, a.user, "stored-hash-alpha", digest(), time.Now().Add(-time.Second))
	expectCode(t, conn, "23514", verifiedIssue, a.tenant, a.user, "stored-hash-alpha", []byte("short"), future)
	if count(t, conn, verifiedIssue, a.tenant, a.user, "stored-hash-alpha", digest(), future) != 1 {
		t.Fatal("current credential was refused")
	}

	resolve := "SELECT count(*) FROM auth.resolve_session($1)"
	if n := count(t, conn, resolve+" WHERE tenant_id = $2 AND user_id = $3", second, a.tenant, a.user); n != 1 {
		t.Fatal("session did not resolve to its identity")
	}
	if count(t, conn, resolve, digest()) != 0 {
		t.Fatal("unknown digest resolved")
	}
	revoke := func(hash []byte) (ok bool) {
		t.Helper()
		if err := conn.QueryRow(ctx, "SELECT auth.revoke_session($1)", hash).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !revoke(second) || revoke(second) || count(t, conn, resolve, second) != 0 {
		t.Fatal("revocation failed")
	}
	if count(t, conn, resolve, a.hash) != 1 || count(t, conn, resolve, b.hash) != 1 {
		t.Fatal("revocation removed other sessions")
	}
	exec(t, admin, "UPDATE app.sessions SET expires_at = now() - interval '1 second' WHERE token_hash = $1", a.hash)
	if count(t, conn, resolve, a.hash) != 0 || revoke(a.hash) {
		t.Fatal("expired session still usable")
	}
}

func TestBootstrapPrivileges(t *testing.T) {
	db := pgtest.New(t)
	admin := pgtest.Connect(t, db.AdminURL)

	if n := count(t, admin, `SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		JOIN pg_roles r ON r.oid = p.proowner
		WHERE n.nspname = 'auth' AND p.prosecdef AND p.proconfig = ARRAY['search_path=pg_catalog, pg_temp']
		AND NOT (r.rolcanlogin OR r.rolsuper OR r.rolbypassrls)
		AND has_function_privilege('mindmesh_api', p.oid, 'EXECUTE')
		AND NOT EXISTS (SELECT 1 FROM aclexplode(p.proacl) acl WHERE acl.grantee = 0)`); n != 10 {
		t.Fatalf("hardened functions: %d", n)
	}
	if count(t, admin, "SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'auth'") != 10 {
		t.Fatal("unexpected function in auth schema")
	}
	if count(t, admin, `SELECT count(*) FROM pg_proc
		WHERE oid = 'auth.issue_verified_session(uuid,uuid,text,bytea,timestamptz)'::regprocedure
		AND proowner = 'mindmesh_password'::regrole`) != 1 {
		t.Fatal("verified issuance has an unexpected owner")
	}
	if count(t, admin, `SELECT count(*) FROM pg_proc
		WHERE oid = 'auth.accept_invitation(text,bytea,text,text,bytea,timestamptz)'::regprocedure
		AND proowner = 'mindmesh_join'::regrole`) != 1 {
		t.Fatal("invitation acceptance has an unexpected owner")
	}
	if count(t, admin, `SELECT count(*) FROM pg_class c JOIN pg_roles r ON r.oid = c.relowner
		WHERE r.rolname LIKE 'mindmesh\_%'`) != 0 {
		t.Fatal("a runtime or function role owns relations")
	}
	if count(t, admin, `SELECT count(*) FROM pg_class WHERE relnamespace = 'app'::regnamespace
		AND relname IN ('tenants','users','sessions','agents','invitations','requests','request_deferrals') AND relrowsecurity AND relforcerowsecurity`) != 7 {
		t.Fatal("RLS not forced")
	}

	tx, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	unrelated := "mm_unrelated_" + strings.ToLower(rand.Text()[:12])
	exec(t, tx, "CREATE ROLE "+unrelated)
	exec(t, tx, "GRANT USAGE ON SCHEMA auth TO "+unrelated)
	exec(t, tx, "SET LOCAL ROLE "+unrelated)
	for _, call := range []string{
		"SELECT auth.register_tenant('a','abc','a','a@b.co','h',sha256('x'),now() + interval '1 hour')",
		"SELECT auth.lookup_credentials('abc','a@b.co')",
		"SELECT auth.issue_session(gen_random_uuid(),gen_random_uuid(),sha256('x'),now() + interval '1 hour')",
		"SELECT auth.resolve_session(sha256('x'))",
		"SELECT auth.revoke_session(sha256('x'))",
		"SELECT auth.issue_verified_session(gen_random_uuid(),gen_random_uuid(),'h',sha256('x'),now() + interval '1 hour')",
		"SELECT auth.resolve_agent_token(sha256('x'))",
		"SELECT auth.accept_invitation('abc',sha256('c'),'n','h',sha256('t'),now() + interval '1 hour')",
		"SELECT auth.session_password(sha256('x'))",
		"SELECT auth.change_password(sha256('x'),'a','b')",
	} {
		expectCode(t, tx, "42501", call)
	}
	exec(t, tx, "RESET ROLE")

	// Each owner is confined to its own workflow.
	for role, statements := range map[string][]string{
		"mindmesh_register": {"SELECT id FROM app.users", "SELECT id FROM app.tenants", "DELETE FROM app.tenants", "UPDATE app.users SET name = 'x'"},
		"mindmesh_lookup":   {"SELECT tenant_id FROM app.sessions", "SELECT name FROM app.users", "DELETE FROM app.users", "INSERT INTO app.tenants (name, slug) VALUES ('a','abc')"},
		"mindmesh_session":  {"SELECT id FROM app.users", "SELECT id FROM app.tenants", "UPDATE app.sessions SET expires_at = now()", "SELECT id FROM app.agents"},
		"mindmesh_join":     {"SELECT id FROM app.users", "SELECT password_hash FROM app.users", "UPDATE app.users SET name = 'x'", "SELECT id FROM app.agents"},
		"mindmesh_password": {"SELECT email FROM app.users", "UPDATE app.users SET role = 'admin'", "DELETE FROM app.users",
			"SELECT id FROM app.tenants", "SELECT id FROM app.invitations", "UPDATE app.sessions SET expires_at = now()"},
		"mindmesh_agent": {"SELECT name FROM app.agents", "DELETE FROM app.agents", "UPDATE app.agents SET last_used_at = now()",
			"SELECT id FROM app.users", "SELECT tenant_id FROM app.sessions"},
	} {
		exec(t, tx, "SET LOCAL ROLE "+role)
		for _, statement := range statements {
			expectCode(t, tx, "42501", statement)
		}
		exec(t, tx, "RESET ROLE")
	}
}

func TestMigrationAndReadiness(t *testing.T) {
	db := pgtest.Empty(t)
	db.Migrate(t)
	db.Migrate(t) // idempotent

	store, err := postgres.Open(ctx, db.RuntimeURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	admin := pgtest.Connect(t, db.AdminURL)
	exec(t, admin, "ALTER TABLE app.users NO FORCE ROW LEVEL SECURITY")
	if store.Ready(ctx) == nil {
		t.Fatal("ready without forced RLS")
	}
	exec(t, admin, "ALTER TABLE app.users FORCE ROW LEVEL SECURITY")
	exec(t, admin, "DELETE FROM app.schema_migrations")
	if store.Ready(ctx) == nil {
		t.Fatal("ready without migrations")
	}

	privileged, err := postgres.Open(ctx, db.AdminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer privileged.Close()
	if err := privileged.Ready(ctx); !errors.Is(err, postgres.ErrUnsafeRole) {
		t.Fatalf("superuser accepted as runtime: %v", err)
	}
}

func TestUnmigratedDatabaseIsNotReady(t *testing.T) {
	db := pgtest.Empty(t)
	// The login may not exist or have a password yet; either way, not ready.
	store, err := postgres.Open(ctx, db.RuntimeURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if store.Ready(ctx) == nil {
		t.Fatal("unmigrated database is ready")
	}
}
