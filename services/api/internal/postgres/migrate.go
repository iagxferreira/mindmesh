package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/migrations"
)

// RuntimeRole is the only login the API server uses.
const RuntimeRole = "mindmesh_api"

const migrationLock = 0x6d696e646d657368 // "mindmesh"

type migration struct {
	version int
	name    string
}

func embeddedMigrations() ([]migration, error) {
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	list := make([]migration, 0, len(names))
	for _, name := range names {
		prefix, _, _ := strings.Cut(name, "_")
		version, err := strconv.Atoi(prefix)
		if err != nil {
			return nil, fmt.Errorf("invalid migration name %q", name)
		}
		list = append(list, migration{version: version, name: name})
	}
	return list, nil
}

// Migrate applies pending migrations and ensures the restricted runtime login in
// one transaction. adminURL must be a superuser credential which the API server
// never receives.
func Migrate(ctx context.Context, adminURL, runtimePassword string) error {
	if len(runtimePassword) < 16 {
		return errors.New("runtime database password must be at least 16 characters")
	}
	list, err := embeddedMigrations()
	if err != nil {
		return err
	}
	config, err := pgx.ParseConfig(adminURL)
	if err != nil {
		// The parser error can quote the URL, which holds a credential.
		return errors.New("invalid migration database URL")
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("connect for migration: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))

	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(migrationLock)); err != nil {
			return err
		}
		if err := ensureRuntimeRole(ctx, tx, runtimePassword); err != nil {
			return fmt.Errorf("ensure runtime role: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			CREATE SCHEMA IF NOT EXISTS app;
			CREATE TABLE IF NOT EXISTS app.schema_migrations (
				version integer PRIMARY KEY,
				applied_at timestamptz NOT NULL DEFAULT now()
			)`); err != nil {
			return fmt.Errorf("prepare migration table: %w", err)
		}
		for _, m := range list {
			var applied bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM app.schema_migrations WHERE version = $1)", m.version).Scan(&applied); err != nil {
				return err
			}
			if applied {
				continue
			}
			body, err := migrations.Files.ReadFile(m.name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return fmt.Errorf("apply %s: %w", m.name, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO app.schema_migrations (version) VALUES ($1)", m.version); err != nil {
				return err
			}
		}
		return verifyRoles(ctx, tx)
	})
}

func ensureRuntimeRole(ctx context.Context, tx pgx.Tx, password string) error {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)", RuntimeRole).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, "CREATE ROLE "+RuntimeRole); err != nil {
			return err
		}
	}
	// Utility statements take no bind parameters; the server quotes the literal.
	var statement string
	if err := tx.QueryRow(ctx, `SELECT format(
		'ALTER ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD %L',
		$1::text, $2::text)`, RuntimeRole, password).Scan(&statement); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, statement); err != nil {
		// Never wrap: the statement contains the password.
		return errors.New("cannot set runtime role attributes")
	}
	return nil
}

// verifyRoles rejects pre-existing roles that would weaken the RLS boundary.
func verifyRoles(ctx context.Context, tx pgx.Tx) error {
	var unsafe bool
	err := tx.QueryRow(ctx, `
		SELECT count(*) <> 7
			OR bool_or(r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication
				OR (r.rolcanlogin AND r.rolname <> $1)
				OR EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member = r.oid)
				OR (r.rolname <> $1 AND EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.roleid = r.oid)))
		FROM pg_roles r
		WHERE r.rolname IN ($1, 'mindmesh_register', 'mindmesh_lookup', 'mindmesh_session', 'mindmesh_agent', 'mindmesh_join', 'mindmesh_password')`,
		RuntimeRole).Scan(&unsafe)
	if err != nil {
		return err
	}
	if unsafe {
		return errors.New("database roles have unsafe attributes or memberships")
	}
	return nil
}
