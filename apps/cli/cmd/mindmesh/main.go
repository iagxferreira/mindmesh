// Command mindmesh registers coding agents and bridges them to Mindmesh over MCP.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"mindmesh.local/cli/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Main(ctx, os.Args[1:], cli.DefaultEnv()))
}
