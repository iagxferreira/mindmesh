// Package postgres owns SQL, transactions, and the transaction-local RLS context.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store is the runtime database access of the API server.
type Store struct {
	pool *pgxpool.Pool
}

// Open creates a lazily connecting pool. Every new connection is checked to be a
// restricted role, so privileged credentials fail closed instead of bypassing RLS.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid database URL")
	}
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.AfterConnect = requireRestrictedRole
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases all pooled connections.
func (s *Store) Close() { s.pool.Close() }

// ErrUnsafeRole reports a database credential that could escape tenant isolation.
var ErrUnsafeRole = errors.New("database role is privileged; use the restricted runtime role")

func requireRestrictedRole(ctx context.Context, conn *pgx.Conn) error {
	var unsafe bool
	err := conn.QueryRow(ctx, `
		SELECT r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication
			OR session_user <> current_user
			OR EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member = r.oid)
			OR EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname IN ('app', 'auth') AND c.relowner = r.oid)
		FROM pg_roles r WHERE r.rolname = current_user`).Scan(&unsafe)
	if err != nil {
		return fmt.Errorf("verify database role: %w", err)
	}
	if unsafe {
		return ErrUnsafeRole
	}
	return nil
}

// Ready checks connectivity, applied migrations, and that RLS remains forced.
func (s *Store) Ready(ctx context.Context) error {
	list, err := embeddedMigrations()
	if err != nil {
		return err
	}
	versions := make([]int32, len(list))
	for i, m := range list {
		versions[i] = int32(m.version)
	}
	var ready bool
	err = s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM app.schema_migrations WHERE version = ANY($1)) = cardinality($1::int[])
			AND (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = 'app' AND c.relname IN ('tenants', 'users', 'sessions', 'agents', 'invitations', 'requests', 'request_deferrals', 'request_approvals')
				AND c.relrowsecurity AND c.relforcerowsecurity) = 8`, versions).Scan(&ready)
	if err != nil {
		return fmt.Errorf("check readiness: %w", err)
	}
	if !ready {
		return errors.New("database schema is not ready")
	}
	return nil
}

// setTenant scopes the rest of the transaction to one tenant. The setting is
// local to the transaction, so it cannot survive into another pooled use.
func setTenant(ctx context.Context, tx pgx.Tx, tenantID string) error {
	if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID); err != nil {
		return fmt.Errorf("set tenant context: %w", err)
	}
	return nil
}
