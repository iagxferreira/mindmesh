// Command mindmesh-api migrates the Mindmesh database.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mindmesh.local/api/internal/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "mindmesh-api:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, env func(string) string) error {
	if len(args) != 1 || args[0] != "migrate" {
		return errors.New("usage: mindmesh-api migrate")
	}
	url, password := env("MIGRATION_DATABASE_URL"), env("MINDMESH_RUNTIME_PASSWORD")
	if url == "" || password == "" {
		return errors.New("MIGRATION_DATABASE_URL and MINDMESH_RUNTIME_PASSWORD are required")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return postgres.Migrate(ctx, url, password)
}
