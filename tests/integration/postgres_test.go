package acceptance

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mindmesh.local/shared/api"
)

// Admin access is exclusively a test fixture capability, never API runtime config.
// No schema/data reset, DROP, TRUNCATE, volume removal, or global clock change.
func databases(t *testing.T) (*pgxpool.Pool, *pgx.Conn, context.Context) {
	t.Helper()
	if os.Getenv("MINDMESH_ACCEPTANCE") != "isolated" || os.Getenv("MINDMESH_DB_FIXTURES") != "allow" {
		t.Skip("database fixture mutation requires explicit isolated/allow opt-ins")
	}
	runtimeURL, adminURL := os.Getenv("MINDMESH_RUNTIME_DATABASE_URL"), os.Getenv("MINDMESH_ADMIN_DATABASE_URL")
	if runtimeURL == "" || adminURL == "" {
		t.Fatal("both supplied database role URLs are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cfg, err := pgxpool.ParseConfig(runtimeURL)
	if err != nil {
		t.Fatal("invalid runtime DB URL (details withheld)")
	}
	cfg.MaxConns = 1 // force physical-connection reuse across tenant transactions
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot initialize runtime pool")
	}
	t.Cleanup(pool.Close)
	if pool.Ping(ctx) != nil {
		t.Fatal("runtime DB unavailable (details withheld)")
	}
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal("admin fixture connection unavailable (details withheld)")
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	return pool, admin, ctx
}

func mustExec(t *testing.T, ctx context.Context, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatal("fixture SQL failed (details withheld)")
	}
}

func tenantTx(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenant string) pgx.Tx {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("cannot start runtime transaction")
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if tenant != "" {
		mustExec(t, ctx, tx, "SELECT set_config('app.tenant_id',$1,true)", tenant)
	}
	return tx
}

func countVisible(t *testing.T, ctx context.Context, tx pgx.Tx, table, id string, want int) {
	t.Helper()
	// table is a fixed internal literal; never accept identifiers from environment.
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM app."+table+" WHERE id=$1", id).Scan(&count); err != nil {
		t.Fatal("runtime metadata read failed (details withheld)")
	}
	if count != want {
		t.Errorf("%s visibility got %d want %d", table, count, want)
	}
}

func TestLivePostgresIsolationAndExpiry(t *testing.T) {
	pool, admin, ctx := databases(t)
	h := live(t)
	a := register(t, h, uniqueSlug(), passwordA)
	b := register(t, h, uniqueSlug(), passwordB)
	var runtimeRole string
	var super, bypass, createRole, createDB bool
	err := pool.QueryRow(ctx, `SELECT current_user, rolsuper, rolbypassrls, rolcreaterole, rolcreatedb
		FROM pg_roles WHERE rolname=current_user`).Scan(&runtimeRole, &super, &bypass, &createRole, &createDB)
	if err != nil {
		t.Fatal("cannot inspect runtime role")
	}
	if super || bypass || createRole || createDB {
		t.Fatal("runtime role has privileged capabilities")
	}
	for _, table := range []string{"tenants", "users", "sessions"} {
		var force, enabled, owns bool
		err := pool.QueryRow(ctx, `SELECT relforcerowsecurity, relrowsecurity, relowner=(SELECT oid FROM pg_roles WHERE rolname=current_user)
			FROM pg_class WHERE oid=$1::regclass`, "app."+table).Scan(&force, &enabled, &owns)
		if err != nil || !force || !enabled || owns {
			t.Fatalf("%s must have forced/enabled RLS and non-owner runtime", table)
		}
	}
	// Ensure exactly one record of each kind before issuing more sessions.
	var tenants, users, sessions int
	err = admin.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM app.tenants WHERE id=$1),
		(SELECT count(*) FROM app.users WHERE tenant_id=$1),
		(SELECT count(*) FROM app.sessions WHERE tenant_id=$1)`, a.Tenant.ID).Scan(&tenants, &users, &sessions)
	if err != nil || tenants != 1 || users != 1 || sessions != 1 {
		t.Fatal("registration did not create exactly one tenant/admin/session")
	}
	status, hdr, data := h.request(t, "POST", "/v1/auth/register", encode(input(a.Tenant.Slug, passwordB)), "", nil)
	errorBody(t, status, hdr, data, 409, api.CodeTenantSlugTaken)
	err = admin.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM app.tenants WHERE slug=$1),
		(SELECT count(*) FROM app.users WHERE tenant_id=$2),
		(SELECT count(*) FROM app.sessions WHERE tenant_id=$2)`, a.Tenant.Slug, a.Tenant.ID).Scan(&tenants, &users, &sessions)
	if err != nil || tenants != 1 || users != 1 || sessions != 1 {
		t.Error("duplicate registration changed fixture cardinalities")
	}
	txMismatch := tenantTx(t, ctx, pool, "")
	_, err = txMismatch.Exec(ctx, `SELECT auth.issue_session($1,$2,$3,now()+interval '1 hour')`, b.Tenant.ID, a.User.ID, make([]byte, 32))
	if err == nil {
		t.Error("session issuance accepted a cross-tenant user pair")
	}
	_ = txMismatch.Rollback(ctx)
	for _, invalid := range []struct {
		digest []byte
		expiry time.Time
	}{{make([]byte, 31), time.Now().Add(time.Hour)}, {make([]byte, 32), time.Now().Add(-time.Minute)}} {
		txInvalid := tenantTx(t, ctx, pool, "")
		_, err = txInvalid.Exec(ctx, `SELECT auth.issue_session($1,$2,$3,$4)`, a.Tenant.ID, a.User.ID, invalid.digest, invalid.expiry)
		if err == nil {
			t.Error("session issuance accepted invalid digest length or past expiry")
		}
		_ = txInvalid.Rollback(ctx)
	}
	for _, tc := range []struct {
		tenant string
		commit bool
	}{{a.Tenant.ID, true}, {"", false}, {b.Tenant.ID, false}, {"", true}, {a.Tenant.ID, false}, {"", false}} {
		tx := tenantTx(t, ctx, pool, tc.tenant)
		for _, fixture := range []api.AuthResponse{a, b} {
			want := 0
			if fixture.Tenant.ID == tc.tenant {
				want = 1
			}
			countVisible(t, ctx, tx, "tenants", fixture.Tenant.ID, want)
			countVisible(t, ctx, tx, "users", fixture.User.ID, want)
		}
		if tc.commit {
			if tx.Commit(ctx) != nil {
				t.Fatal("runtime transaction commit failed")
			}
		} else {
			_ = tx.Rollback(ctx)
		}
	}
	tx := tenantTx(t, ctx, pool, "not-a-uuid")
	var count int
	err = tx.QueryRow(ctx, "SELECT count(*) FROM app.users").Scan(&count)
	if err == nil && count != 0 {
		t.Error("invalid tenant context exposed users")
	}
	_ = tx.Rollback(ctx)

	// Runtime must not read hashes even in its own tenant.
	tx = tenantTx(t, ctx, pool, a.Tenant.ID)
	var hash string
	if tx.QueryRow(ctx, "SELECT password_hash FROM app.users WHERE id=$1", a.User.ID).Scan(&hash) == nil {
		t.Error("runtime can directly read password hashes")
	}
	_ = tx.Rollback(ctx)

	// Prove write policies, not just permission errors. A fixture-only grant and
	// SET LOCAL ROLE live entirely inside an admin transaction that is rolled back.
	// current_user becomes the real runtime role, without changing production ACLs.
	writeTx, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal("cannot start isolated write-policy fixture")
	}
	defer writeTx.Rollback(context.Background())
	role := pgx.Identifier{runtimeRole}.Sanitize()
	mustExec(t, ctx, writeTx, "GRANT UPDATE(name), DELETE ON app.users TO "+role)
	mustExec(t, ctx, writeTx, "SET LOCAL ROLE "+role)
	mustExec(t, ctx, writeTx, "SELECT set_config('app.tenant_id',$1,true)", a.Tenant.ID)
	tag, err := writeTx.Exec(ctx, "UPDATE app.users SET name=name WHERE id=$1", a.User.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("positive write control failed; cannot claim RLS write coverage")
	}
	tag, err = writeTx.Exec(ctx, "UPDATE app.users SET name=name WHERE id=$1", b.User.ID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Error("foreign update was not invisible under runtime role")
	}
	tag, err = writeTx.Exec(ctx, "DELETE FROM app.users WHERE id=$1", b.User.ID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Error("foreign delete was not invisible under runtime role")
	}
	mustExec(t, ctx, writeTx, "SELECT set_config('app.tenant_id','',true)")
	tag, err = writeTx.Exec(ctx, "UPDATE app.users SET name=name WHERE id=$1", a.User.ID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Error("missing-context update did not fail closed")
	}
	mustExec(t, ctx, writeTx, "SELECT set_config('app.tenant_id',$1,true)", a.Tenant.ID)
	// Exercise WITH CHECK by moving an own row to the foreign tenant. Composite
	// constraints may also reject it, so inspect the PG error SQLSTATE.
	mustExec(t, ctx, writeTx, "RESET ROLE")
	mustExec(t, ctx, writeTx, "GRANT UPDATE(tenant_id) ON app.users TO "+role)
	mustExec(t, ctx, writeTx, "SET LOCAL ROLE "+role)
	_, err = writeTx.Exec(ctx, "UPDATE app.users SET tenant_id=$1 WHERE id=$2", b.Tenant.ID, a.User.ID)
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "42501" {
		t.Error("WITH CHECK did not reject foreign tenant assignment with RLS/permission SQLSTATE")
	}
	_ = writeTx.Rollback(ctx)

	// Only this suite's freshly registered token is expired, by digest.
	digest := sha256.Sum256([]byte(a.Token))
	tag, err = admin.Exec(ctx, "UPDATE app.sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1 AND tenant_id=$2", digest[:], a.Tenant.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("cannot expire exactly one isolated session fixture")
	}
	for _, path := range []string{"/v1/auth/session", "/v1/fast-track/requests", "/v1/auth/logout"} {
		method := "GET"
		if strings.HasSuffix(path, "logout") {
			method = "POST"
		}
		status, hdr, data := h.request(t, method, path, "", a.Token, nil)
		errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
	}
}

func TestLiveBootstrapPrivileges(t *testing.T) {
	pool, _, ctx := databases(t)
	signatures := []string{
		"auth.register_tenant(text,text,text,text,text,bytea,timestamp with time zone)",
		"auth.lookup_credentials(text,text)",
		"auth.issue_session(uuid,uuid,bytea,timestamp with time zone)",
		"auth.resolve_session(bytea)",
		"auth.revoke_session(bytea)",
		"auth.accept_invitation(text,bytea,text,text,bytea,timestamp with time zone)",
		"auth.session_password(bytea)",
		"auth.change_password(bytea,text,text)",
	}
	for _, signature := range signatures {
		var definer, ownerSafe, canAssume, runtimeExecute, publicExecute bool
		var config []string
		err := pool.QueryRow(ctx, `SELECT p.prosecdef,
			NOT (r.rolcanlogin OR r.rolsuper OR r.rolbypassrls),
			pg_has_role(current_user,r.oid,'MEMBER'),
			has_function_privilege(current_user,p.oid,'EXECUTE'),
			EXISTS(SELECT 1 FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) a
			       WHERE a.grantee=0 AND a.privilege_type='EXECUTE'),
			p.proconfig
			FROM pg_proc p JOIN pg_roles r ON r.oid=p.proowner WHERE p.oid=$1::regprocedure`, signature).
			Scan(&definer, &ownerSafe, &canAssume, &runtimeExecute, &publicExecute, &config)
		if err != nil {
			t.Fatal("missing approved bootstrap signature or inaccessible catalog")
		}
		if !definer || !ownerSafe || canAssume || !runtimeExecute || publicExecute {
			t.Error("bootstrap definer/owner/execute grants violate contract")
		}
		// Require an explicit path with pg_temp last; concrete trusted schema list
		// is reviewed separately against SQL rather than inferred from this string.
		pinned := false
		for _, setting := range config {
			if strings.HasPrefix(setting, "search_path=") && strings.HasSuffix(strings.TrimSpace(setting), "pg_temp") {
				pinned = true
			}
		}
		if !pinned {
			t.Error("bootstrap search_path is not pinned with pg_temp last")
		}
	}
	tx := tenantTx(t, ctx, pool, "")
	// 31 bytes must never resolve; either zero rows or an explicit SQL error is safe.
	var user string
	err := tx.QueryRow(ctx, "SELECT user_id FROM auth.resolve_session($1)", make([]byte, 31)).Scan(&user)
	if err == nil {
		t.Error("invalid-length token digest resolved")
	}
	_ = tx.Rollback(ctx)
	tx = tenantTx(t, ctx, pool, "")
	_, err = tx.Exec(ctx, `SELECT auth.issue_session($1,$2,$3,now()+interval '1 hour')`,
		"00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", make([]byte, 32))
	if err == nil {
		t.Error("session issuance accepted nonexistent identity pair")
	}
	_ = tx.Rollback(ctx)
}

func TestLiveUnrelatedRoleDenied(t *testing.T) {
	_, _, ctx := databases(t)
	url := os.Getenv("MINDMESH_UNRELATED_DATABASE_URL")
	if url == "" {
		t.Skip("supply an existing unrelated least-privilege role URL for negative execution checks")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("unrelated-role database unavailable (details withheld)")
	}
	defer conn.Close(context.Background())
	for _, call := range []string{
		`SELECT * FROM auth.lookup_credentials('qa-missing','missing@example.com')`,
		`SELECT * FROM auth.resolve_session(decode(repeat('00',32),'hex'))`,
		`SELECT auth.revoke_session(decode(repeat('00',32),'hex'))`,
		`SELECT auth.issue_session('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000002',decode(repeat('00',32),'hex'),now()+interval '1 hour')`,
		`SELECT * FROM auth.register_tenant('QA forbidden','qa-forbidden','QA','qa@example.com','not-a-real-hash',decode(repeat('00',32),'hex'),now()+interval '1 hour')`,
		`SELECT * FROM auth.accept_invitation('qa-missing', decode(repeat('00',32),'hex'), 'QA', 'not-a-real-hash', decode(repeat('00',32),'hex'), now()+interval '1 hour')`,
		`SELECT auth.session_password(decode(repeat('00',32),'hex'))`,
		`SELECT auth.change_password(decode(repeat('00',32),'hex'), 'not-a-real-hash', 'also-not-a-real-hash')`,
	} {
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal("cannot start unrelated-role probe")
		}
		_, err = tx.Exec(ctx, call)
		var pgErr interface{ SQLState() string }
		if !errors.As(err, &pgErr) || pgErr.SQLState() != "42501" {
			t.Error("unrelated role was not denied bootstrap execution with insufficient_privilege")
		}
		// Roll back even an unexpectedly successful registration.
		_ = tx.Rollback(ctx)
	}
}
