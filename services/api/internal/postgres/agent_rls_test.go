package postgres_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/pgtest"
)

const insertAgent = `INSERT INTO app.agents (tenant_id, owner_id, name, scopes, token_hash, created_at, expires_at)
	VALUES ($1, $2, 'agent', '{knowledge:read}', $3, now(), now() + interval '1 day')`

func inTenant(t *testing.T, conn *pgx.Conn, tenant string) pgx.Tx {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	exec(t, tx, "SELECT set_config('app.tenant_id', $1, true)", tenant)
	return tx
}

func TestAgentRowsAreTenantIsolated(t *testing.T) {
	db := pgtest.New(t)
	conn := pgtest.Connect(t, db.RuntimeURL)
	a, b := mustRegister(t, conn, "alpha"), mustRegister(t, conn, "bravo")
	hashB := digest()
	tx := inTenant(t, conn, b.tenant)
	exec(t, tx, insertAgent, b.tenant, b.user, hashB)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	rls := func(q pgx.Tx, sql string, args ...any) {
		t.Helper()
		if problem := expectCode(t, q, "42501", sql, args...); !strings.Contains(problem.Message, "row-level security") {
			t.Fatalf("not rejected by RLS: %s", problem.Message)
		}
	}
	// Absent context: nothing visible, nothing writable.
	if count(t, conn, "SELECT count(id) FROM app.agents") != 0 {
		t.Fatal("agents visible without context")
	}
	none := inTenant(t, conn, "")
	rls(none, insertAgent, a.tenant, a.user, digest())
	_ = none.Rollback(ctx)

	tx = inTenant(t, conn, a.tenant)
	if count(t, tx, "SELECT count(id) FROM app.agents") != 0 {
		t.Fatal("foreign agent visible")
	}
	for _, statement := range []string{
		"UPDATE app.agents SET expires_at = now() + interval '9 days' WHERE tenant_id = $1",
		"UPDATE app.agents SET last_used_at = now() WHERE tenant_id = $1",
		"DELETE FROM app.agents WHERE tenant_id = $1",
	} {
		if tag := exec(t, tx, statement, b.tenant); tag.RowsAffected() != 0 {
			t.Fatalf("%s affected foreign rows", statement)
		}
	}
	rls(tx, insertAgent, b.tenant, b.user, digest())
	// Composite owner reference and unique digest.
	expectCode(t, tx, "23503", insertAgent, a.tenant, b.user, digest())
	expectCode(t, tx, "23505", insertAgent, a.tenant, a.user, hashB)
	expectCode(t, tx, "23514", insertAgent, a.tenant, a.user, []byte("short"))
	for _, scopes := range []string{"{}", "{admin}", "{knowledge:read,NULL}"} {
		expectCode(t, tx, "23514", `INSERT INTO app.agents (tenant_id, owner_id, name, scopes, token_hash, created_at, expires_at)
			VALUES ($1, $2, 'a', $3::text[], $4, now(), now() + interval '1 day')`, a.tenant, a.user, scopes, digest())
	}
	exec(t, tx, insertAgent, a.tenant, a.user, digest())
	// Digests can be written, never read; identity columns cannot be rewritten.
	for _, statement := range []string{
		"SELECT token_hash FROM app.agents",
		"SELECT * FROM app.agents",
		"SELECT id FROM app.agents WHERE token_hash = sha256('x')",
		"UPDATE app.agents SET owner_id = owner_id",
		"UPDATE app.agents SET tenant_id = tenant_id",
		"UPDATE app.agents SET scopes = scopes",
		"TRUNCATE app.agents",
		"SET ROLE mindmesh_agent",
	} {
		expectCode(t, tx, "42501", statement)
	}
}

// Column grants keep the tenant fixed; grant it temporarily to prove WITH CHECK.
func TestAgentUpdateCannotMoveTenants(t *testing.T) {
	db := pgtest.New(t)
	runtime := pgtest.Connect(t, db.RuntimeURL)
	a, b := mustRegister(t, runtime, "alpha"), mustRegister(t, runtime, "bravo")
	admin := pgtest.Connect(t, db.AdminURL)
	tx := inTenant(t, admin, a.tenant)
	exec(t, tx, "GRANT UPDATE (tenant_id, owner_id) ON app.agents TO mindmesh_api")
	exec(t, tx, "SET LOCAL ROLE mindmesh_api")
	exec(t, tx, insertAgent, a.tenant, a.user, digest())
	problem := expectCode(t, tx, "42501", "UPDATE app.agents SET tenant_id = $1, owner_id = $2", b.tenant, b.user)
	if !strings.Contains(problem.Message, "row-level security") {
		t.Fatal(problem.Message)
	}
}

func TestResolveAgentToken(t *testing.T) {
	db := pgtest.New(t)
	conn, admin := pgtest.Connect(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a := mustRegister(t, conn, "alpha")
	hash := digest()
	tx := inTenant(t, conn, a.tenant)
	exec(t, tx, insertAgent, a.tenant, a.user, hash)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	resolve := "SELECT count(*) FROM auth.resolve_agent_token($1)"
	if count(t, conn, resolve+" WHERE tenant_id = $2 AND owner_id = $3 AND scopes = '{knowledge:read}'", hash, a.tenant, a.user) != 1 {
		t.Fatal("token did not resolve")
	}
	// Unknown digests and session digests are not agent credentials.
	if count(t, conn, resolve, digest()) != 0 || count(t, conn, resolve, a.hash) != 0 {
		t.Fatal("resolved a non-agent digest")
	}
	if count(t, conn, "SELECT count(*) FROM auth.resolve_session($1)", hash) != 0 {
		t.Fatal("agent digest resolved as a session")
	}
	exec(t, admin, "UPDATE app.agents SET created_at = now() - interval '2 days', expires_at = now() - interval '1 second'")
	if count(t, conn, resolve, hash) != 0 {
		t.Fatal("expired token resolved")
	}
	exec(t, admin, "UPDATE app.agents SET expires_at = now() + interval '1 day'")
	exec(t, admin, "DELETE FROM app.agents")
	if count(t, conn, resolve, hash) != 0 {
		t.Fatal("revoked token resolved")
	}
}
