package acceptance

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mindmesh.local/shared/api"
)

func assertAgentDatabase(t *testing.T, pool *pgxpool.Pool, ctx context.Context, a, b api.AuthResponse, foreign credentialFixture) {
	t.Helper()
	for _, statement := range []string{
		"SELECT token_hash FROM app.agents",
		"UPDATE app.agents SET last_used_at=now() WHERE token_hash=$1",
		"UPDATE app.agents SET token_hash=token_hash",
		"UPDATE app.agents SET expires_at=expires_at RETURNING token_hash",
	} {
		tx := tenantTx(t, ctx, pool, b.Tenant.ID)
		var err error
		if statement == "UPDATE app.agents SET last_used_at=now() WHERE token_hash=$1" {
			_, err = tx.Exec(ctx, statement, make([]byte, 32))
		} else {
			_, err = tx.Exec(ctx, statement)
		}
		requireState(t, err, "42501")
		_ = tx.Rollback(ctx)
	}
	tx := tenantTx(t, ctx, pool, "")
	var count int
	if tx.QueryRow(ctx, "SELECT count(*) FROM app.agents").Scan(&count) != nil {
		t.Fatal("runtime context-free agents read failed")
	}
	check(t, count == 0, "context-free runtime read exposed agents")
	_ = tx.Rollback(ctx)

	tx = tenantTx(t, ctx, pool, b.Tenant.ID)
	if tx.QueryRow(ctx, "SELECT count(*) FROM app.agents WHERE tenant_id<>$1", b.Tenant.ID).Scan(&count) != nil {
		t.Fatal("runtime foreign visibility query failed")
	}
	check(t, count == 0, "foreign agents visible under RLS")
	if tx.QueryRow(ctx, "SELECT count(*) FROM app.agents WHERE tenant_id=$1", b.Tenant.ID).Scan(&count) != nil {
		t.Fatal("positive RLS read control failed")
	}
	check(t, count > 0, "positive RLS read control found no own agents")
	tag, err := tx.Exec(ctx, "UPDATE app.agents SET last_used_at=now() WHERE id=$1", foreign.Agent.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("positive own-agent write control failed")
	}
	tag, err = tx.Exec(ctx, "DELETE FROM app.agents WHERE tenant_id<>$1", b.Tenant.ID)
	check(t, err == nil && tag.RowsAffected() == 0, "RLS allowed foreign delete")
	_, err = tx.Exec(ctx, `INSERT INTO app.agents(tenant_id,owner_id,name,scopes,token_hash,created_at,expires_at)
		VALUES($1,$2,'QA foreign','{requests:read}',$3,now(),now()+interval '1 day')`,
		a.Tenant.ID, a.User.ID, make([]byte, 32))
	requireState(t, err, "42501")
	_ = tx.Rollback(ctx)

	tx = tenantTx(t, ctx, pool, b.Tenant.ID)
	digest := sha256.Sum256([]byte(uniqueSlug()))
	_, err = tx.Exec(ctx, `INSERT INTO app.agents(tenant_id,owner_id,name,scopes,token_hash,created_at,expires_at)
		VALUES($1,$2,'QA mismatched owner','{requests:read}',$3,now(),now()+interval '1 day')`,
		b.Tenant.ID, a.User.ID, digest[:])
	requireState(t, err, "23503")
	_ = tx.Rollback(ctx)

	// Same physical pooled connection, no context after commit/rollback.
	tx = tenantTx(t, ctx, pool, "")
	if tx.QueryRow(ctx, "SELECT count(*) FROM app.agents").Scan(&count) != nil {
		t.Fatal("pooled reuse agents read failed")
	}
	check(t, count == 0, "pooled connection retained tenant context")
	_ = tx.Rollback(ctx)

	var enabled, forced, owns bool
	if pool.QueryRow(ctx, `SELECT relrowsecurity,relforcerowsecurity,
		relowner IN (SELECT oid FROM pg_roles WHERE rolname IN (current_user,'mindmesh_agent'))
		FROM pg_class WHERE oid='app.agents'::regclass`).Scan(&enabled, &forced, &owns) != nil {
		t.Fatal("cannot inspect agents RLS")
	}
	check(t, enabled && forced && !owns, "agents RLS/ownership violates contract")
	var definer, safeOwner, assume, canExecute, publicExecute bool
	var owner string
	var config []string
	err = pool.QueryRow(ctx, `SELECT p.prosecdef,r.rolname,
		NOT(r.rolcanlogin OR r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb),
		pg_has_role(current_user,r.oid,'MEMBER'),
		has_function_privilege(current_user,p.oid,'EXECUTE'),
		EXISTS(SELECT 1 FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
		  WHERE acl.grantee=0 AND acl.privilege_type='EXECUTE'),p.proconfig
		FROM pg_proc p JOIN pg_roles r ON r.oid=p.proowner
		WHERE p.oid='auth.resolve_agent_token(bytea)'::regprocedure`).
		Scan(&definer, &owner, &safeOwner, &assume, &canExecute, &publicExecute, &config)
	if err != nil {
		t.Fatal("cannot inspect agent resolver privileges")
	}
	check(t, definer && owner == "mindmesh_agent" && safeOwner && !assume && canExecute && !publicExecute, "agent resolver grants/owner violate contract")
	check(t, len(config) == 1 && config[0] == "search_path=pg_catalog, pg_temp", "agent resolver search_path not pinned")
	for _, digest := range []any{nil, make([]byte, 31), make([]byte, 32)} {
		if pool.QueryRow(ctx, "SELECT count(*) FROM auth.resolve_agent_token($1)", digest).Scan(&count) != nil {
			t.Fatal("invalid/unknown digest probe failed")
		}
		check(t, count == 0, "unknown or invalid digest resolved an agent")
	}
	activeDigest := sha256.Sum256([]byte(foreign.Token))
	if pool.QueryRow(ctx, "SELECT count(*) FROM auth.resolve_agent_token($1)", activeDigest[:]).Scan(&count) != nil {
		t.Fatal("positive resolver control failed")
	}
	check(t, count == 1, "live agent digest does not resolve")
	unrelated, err := pgx.Connect(ctx, os.Getenv("MINDMESH_UNRELATED_DATABASE_URL"))
	if err != nil {
		t.Fatal("unrelated CONNECT-only fixture unavailable (details withheld)")
	}
	defer unrelated.Close(context.Background())
	_, err = unrelated.Exec(ctx, "SELECT * FROM auth.resolve_agent_token($1)", activeDigest[:])
	requireState(t, err, "42501")
	_, err = unrelated.Exec(ctx, "SELECT id FROM app.agents")
	requireState(t, err, "42501")
}
