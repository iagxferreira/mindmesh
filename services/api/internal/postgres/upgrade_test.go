package postgres_test

import (
	"os"
	"slices"
	"testing"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/api/migrations"
)

// Rows written before agent requests existed keep behaving as person requests,
// and existing agents gain no scope.
func TestUpgradeKeepsExistingRequestsAndScopes(t *testing.T) {
	db := pgtest.Empty(t)
	// Roles are cluster-wide: take the same lock as pgtest.Migrate.
	lock := pgtest.Connect(t, os.Getenv("MINDMESH_TEST_DATABASE_URL"))
	exec(t, lock, "SELECT pg_advisory_lock(7423001)")
	admin := pgtest.Connect(t, db.AdminURL)
	exec(t, admin, `DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'mindmesh_api') THEN CREATE ROLE mindmesh_api; END IF;
	END $$`)
	exec(t, admin, `CREATE SCHEMA app;
		CREATE TABLE app.schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`)
	for version, name := range []string{
		"0001_tenant_auth.sql", "0002_agents.sql", "0003_members.sql", "0004_requests.sql",
		"0005_verified_session.sql", "0006_invitation_lock.sql",
	} {
		sql, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, admin, string(sql))
		exec(t, admin, "INSERT INTO app.schema_migrations (version) VALUES ($1)", version+1)
	}
	var tenant, user, agent, id string
	if err := admin.QueryRow(ctx, "INSERT INTO app.tenants (name, slug) VALUES ('Old', 'old') RETURNING id").Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO app.users (tenant_id, name, email, password_hash, role)
		VALUES ($1, 'Alex', 'alex@example.com', 'h', 'admin') RETURNING id`, tenant).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO app.agents (tenant_id, owner_id, name, scopes, token_hash, created_at, expires_at)
		VALUES ($1, $2, 'old', '{knowledge:propose,knowledge:read,requests:create,requests:read}', $3, now(), now() + interval '1 day')
		RETURNING id`, tenant, user, digest()).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO app.requests
		(tenant_id, agent_id, agent_name, owner_id, title, body, status, answer_body, responder_id, answered_at, created_at)
		VALUES ($1, $2, 'old', $3, 't', 'b', 'answered', 'a', $3, now(), now()) RETURNING id`, tenant, agent, user).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_unlock(7423001)"); err != nil {
		t.Fatal(err)
	}

	db.Migrate(t)
	store := openStore(t, db.RuntimeURL)
	if err := store.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	identity := usecase.AgentIdentity{TenantID: tenant, AgentID: agent, OwnerID: user}
	got, err := store.FindAgentRequest(ctx, identity, id)
	if err != nil || got.Kind != usecase.KindPerson || got.Status != "answered" || body(got) != "a" ||
		got.Approvals == nil || len(got.Approvals) != 0 {
		t.Fatal(got, err)
	}
	agents, err := store.ListAgents(ctx, tenant, user)
	if err != nil || len(agents) != 1 || slices.Contains(agents[0].Scopes, "requests:respond") {
		t.Fatal(agents, err)
	}
	// All five scopes are now accepted.
	exec(t, admin, "UPDATE app.agents SET scopes = $2 WHERE id = $1", agent, usecase.Scopes)
}
