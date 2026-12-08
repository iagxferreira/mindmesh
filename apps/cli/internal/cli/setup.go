package cli

import (
	"fmt"
	"path/filepath"

	"mindmesh.local/cli/internal/guidance"
)

func setup(args []string, env Env) error {
	flags := newFlags("setup", env)
	project := flags.Bool("project", false, "install guidance into the current project's client directory")
	remove := flags.Bool("remove", false, "remove only unchanged guidance files installed by mindmesh")
	rest, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || (rest[0] != "claude-code" && rest[0] != "opencode") {
		return fmt.Errorf("%w: setup needs claude-code or opencode", errUsage)
	}
	client := rest[0]
	var root string
	if *project {
		cwd, err := env.WorkingDir()
		if err != nil {
			return err
		}
		dir := ".claude"
		if client == "opencode" {
			dir = ".opencode"
		}
		root = filepath.Join(cwd, dir)
	} else {
		home, err := env.HomeDir()
		if err != nil {
			return err
		}
		root = filepath.Join(home, ".claude")
		if client == "opencode" {
			config := env.Getenv("XDG_CONFIG_HOME")
			if config == "" || !filepath.IsAbs(config) {
				config = filepath.Join(home, ".config")
			}
			root = filepath.Join(config, "opencode")
		}
	}
	paths, err := guidance.Apply(root, client, Version, *remove)
	if err != nil {
		return err
	}
	verb := "Installed"
	if *remove {
		verb = "Removed"
	}
	fmt.Fprintf(env.Stdout, "%s %d guidance files for %s in %s\n", verb, len(paths), client, root)
	for _, path := range paths {
		fmt.Fprintln(env.Stdout, " ", path)
	}
	if !*remove {
		fmt.Fprintln(env.Stdout, "Configure your existing MCP connection as 'mindmesh' using the command printed by `mindmesh agent connect`.")
		fmt.Fprintln(env.Stdout, "Load the mindmesh skill or ask mindmesh-connector to verify the agent, owner, workspace and scopes.")
		fmt.Fprintln(env.Stdout, "The skill covers asking teammates, checking the inbox and drafting replies; knowledge tools are not available yet.")
		if client == "opencode" {
			fmt.Fprintln(env.Stdout, "OpenCode: connect with `opencode mcp add mindmesh -- mindmesh mcp --agent <id>` (add --global for user-wide availability).")
		}
		fmt.Fprintln(env.Stdout, "Client MCP configuration, permissions and credential files were not changed.")
	}
	return nil
}
