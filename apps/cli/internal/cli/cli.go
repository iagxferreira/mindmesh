// Package cli implements the mindmesh command. Dependencies that touch the
// terminal, filesystem, or clock are injected through Env for testing.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"mindmesh.local/shared/credentials"
)

// Version is the build version, set at link time by the Makefile
// (-X mindmesh.local/cli/internal/cli.Version=...). It is reported by
// `mindmesh version` and to MCP peers.
var Version = "dev"

// Env holds the command's side-effecting dependencies.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Password prompts for a password without echoing it.
	Password func(prompt string) (string, error)
	// Store returns the credentials folder.
	Store func() (credentials.Store, error)
	// Getenv reads non-secret defaults such as MINDMESH_SERVER.
	Getenv func(string) string
	// Executable returns the path to this binary, for config snippets.
	Executable func() (string, error)
	HomeDir    func() (string, error)
	WorkingDir func() (string, error)
	Now        func() time.Time
}

// DefaultEnv wires the real terminal, environment, and credentials folder.
func DefaultEnv() Env {
	return Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Password: promptTerminal, Store: credentials.DefaultStore,
		Getenv: os.Getenv, Executable: os.Executable, Now: time.Now,
		HomeDir: os.UserHomeDir, WorkingDir: os.Getwd,
	}
}

const usage = `mindmesh connects coding agents to a Mindmesh server.

Usage:
  mindmesh agent connect  --server URL --workspace SLUG --email EMAIL --name NAME [--scopes LIST]
  mindmesh agent list     --server URL --workspace SLUG --email EMAIL
  mindmesh agent rotate   AGENT_ID --email EMAIL
  mindmesh agent revoke   AGENT_ID --email EMAIL
  mindmesh mcp            --agent AGENT_ID
  mindmesh setup          claude-code|opencode [--project] [--remove]
  mindmesh version

Agent commands sign in with your password (prompted, or --password-stdin), act,
then sign out. Tokens are written to the credentials folder and never printed.
MINDMESH_SERVER, MINDMESH_WORKSPACE and MINDMESH_EMAIL provide flag defaults.
agent connect defaults to scopes knowledge:read,requests:create,requests:read,
requests:respond; override them with --scopes.
`

// errUsage marks errors that should print usage; exit code 2.
var errUsage = errors.New("usage")

// Main runs the command and returns the process exit code.
func Main(ctx context.Context, args []string, env Env) int {
	err := run(ctx, args, env)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(env.Stdout, usage)
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(env.Stderr, "mindmesh: %v\n\n%s", err, usage)
		return 2
	default:
		fmt.Fprintf(env.Stderr, "mindmesh: %v\n", err)
		return 1
	}
}

func run(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: missing command", errUsage)
	}
	switch args[0] {
	case "-h", "--help", "help":
		return flag.ErrHelp
	case "version", "--version":
		fmt.Fprintf(env.Stdout, "mindmesh %s\n", Version)
		return nil
	case "mcp":
		return runMCP(ctx, args[1:], env)
	case "setup":
		return setup(args[1:], env)
	case "agent":
		if len(args) < 2 {
			return fmt.Errorf("%w: missing agent subcommand", errUsage)
		}
		switch args[1] {
		case "connect":
			return agentConnect(ctx, args[2:], env)
		case "list":
			return agentList(ctx, args[2:], env)
		case "rotate":
			return agentRotate(ctx, args[2:], env)
		case "revoke":
			return agentRevoke(ctx, args[2:], env)
		}
		return fmt.Errorf("%w: unknown agent subcommand %q", errUsage, args[1])
	}
	return fmt.Errorf("%w: unknown command %q", errUsage, args[0])
}

// newFlags returns a flag set that reports errors instead of exiting.
func newFlags(name string, env Env) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse parses flags, allowing positional arguments before or after them.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %v", errUsage, err)
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func splitList(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
