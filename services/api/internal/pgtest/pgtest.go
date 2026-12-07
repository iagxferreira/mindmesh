// Package pgtest provisions isolated databases on a real PostgreSQL server.
//
// MINDMESH_TEST_DATABASE_URL must be a superuser URL of a DISPOSABLE cluster:
// the cluster-wide mindmesh_api password is overwritten by these tests.
package pgtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/postgres"
)

const runtimePassword = "test-only-runtime-password"

// Database holds connection URLs of one freshly created database.
type Database struct {
	AdminURL   string
	RuntimeURL string
}

// New creates an empty database, migrates it, and drops it after the test.
func New(t testing.TB) Database {
	t.Helper()
	db := Empty(t)
	db.Migrate(t)
	return db
}

// Migrate applies migrations, serialized because roles are cluster-wide.
func (db Database) Migrate(t testing.TB) {
	t.Helper()
	ctx := testContext(t)
	lock := Connect(t, os.Getenv("MINDMESH_TEST_DATABASE_URL"))
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_lock(7423001)"); err != nil {
		t.Fatal(err)
	}
	defer lock.Close(ctx)
	if err := postgres.Migrate(ctx, db.AdminURL, runtimePassword); err != nil {
		t.Fatal(err)
	}
}

// Empty creates a database without migrations.
func Empty(t testing.TB) Database {
	t.Helper()
	raw := os.Getenv("MINDMESH_TEST_DATABASE_URL")
	if raw == "" {
		if os.Getenv("MINDMESH_REQUIRE_POSTGRES") != "" {
			t.Fatal("MINDMESH_TEST_DATABASE_URL is required")
		}
		t.Skip("MINDMESH_TEST_DATABASE_URL not set: real PostgreSQL test NOT run")
	}
	admin, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid MINDMESH_TEST_DATABASE_URL")
	}
	name := "mm_test_" + strings.ToLower(rand.Text()[:16])
	ctx := testContext(t)
	root := Connect(t, raw)
	if _, err := root.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, raw)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	admin.Path = "/" + name
	runtime := *admin
	runtime.User = url.UserPassword(postgres.RuntimeRole, runtimePassword)
	return Database{AdminURL: admin.String(), RuntimeURL: runtime.String()}
}

// Connect opens a single connection closed at the end of the test.
func Connect(t testing.TB, databaseURL string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(testContext(t), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func testContext(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}
