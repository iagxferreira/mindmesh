package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
	"mindmesh.local/shared/credentials"
)

// account holds the flags every agent command uses to sign in.
type account struct {
	server, workspace, email string
	passwordStdin            bool
}

func (a *account) register(fs *flag.FlagSet, env Env) {
	fs.StringVar(&a.server, "server", env.Getenv("MINDMESH_SERVER"), "Mindmesh server URL")
	fs.StringVar(&a.workspace, "workspace", env.Getenv("MINDMESH_WORKSPACE"), "workspace slug")
	fs.StringVar(&a.email, "email", env.Getenv("MINDMESH_EMAIL"), "your account email")
	fs.BoolVar(&a.passwordStdin, "password-stdin", false, "read the password from stdin")
}

func (a *account) require() error {
	var missing []string
	for name, value := range map[string]string{"--server": a.server, "--workspace": a.workspace, "--email": a.email} {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%w: missing %s", errUsage, strings.Join(missing, ", "))
	}
	return nil
}

// withSession signs in, runs fn, and always signs out afterwards so no user
// session outlives the command. The session token never leaves this function.
func withSession(ctx context.Context, env Env, a account, fn func(*client.Client, string, api.Session) error) (err error) {
	c, err := client.New(a.server)
	if err != nil {
		return err
	}
	var password string
	if a.passwordStdin {
		password, err = readPasswordLine(env.Stdin)
	} else {
		password, err = env.Password(fmt.Sprintf("Password for %s in %s: ", a.email, a.workspace))
	}
	if err != nil {
		return err
	}
	auth, err := c.Login(ctx, api.LoginRequest{TenantSlug: a.workspace, Email: strings.TrimSpace(a.email), Password: password})
	if err != nil {
		return describe(err)
	}
	defer func() {
		logoutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if logoutErr := c.Logout(logoutCtx, auth.Token); logoutErr != nil {
			fmt.Fprintln(env.Stderr, "warning: could not confirm sign-out; that session expires within 24 hours")
		}
	}()
	return fn(c, auth.Token, auth.Session())
}

// describe turns client errors into short, safe messages.
func describe(err error) error {
	var problem *client.APIError
	if !errors.As(err, &problem) {
		return err
	}
	switch problem.Detail.Code {
	case api.CodeInvalidCredentials:
		return errors.New("workspace, email, or password is incorrect")
	case api.CodeRateLimited:
		return errors.New("too many attempts; wait a minute and try again")
	case api.CodeNotFound:
		return errors.New("agent not found (it may be revoked or belong to someone else)")
	case api.CodeAgentLimitReached:
		return errors.New("you have reached the agent limit; revoke an unused agent first")
	case api.CodeValidationError:
		if len(problem.Detail.Fields) > 0 {
			var fields []string
			for field := range problem.Detail.Fields {
				fields = append(fields, field)
			}
			sort.Strings(fields)
			return fmt.Errorf("the server rejected: %s", clean(strings.Join(fields, ", ")))
		}
	}
	if problem.Detail.Message != "" {
		return errors.New(clean(strings.TrimSuffix(problem.Detail.Message, ".")))
	}
	return err
}

func agentConnect(ctx context.Context, args []string, env Env) error {
	var a account
	var name, scopes string
	fs := newFlags("agent connect", env)
	a.register(fs, env)
	fs.StringVar(&name, "name", "", "agent display name")
	fs.StringVar(&scopes, "scopes", strings.Join([]string{api.ScopeKnowledgeRead, api.ScopeRequestsCreate, api.ScopeRequestsRead, api.ScopeRequestsRespond}, ","), "comma-separated scopes")
	if rest, err := parse(fs, args); err != nil {
		return err
	} else if len(rest) > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, rest[0])
	}
	if err := a.require(); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: missing --name", errUsage)
	}
	store, err := env.Store()
	if err != nil {
		return err
	}
	return withSession(ctx, env, a, func(c *client.Client, session string, s api.Session) error {
		created, err := c.CreateAgent(ctx, session, api.CreateAgentRequest{Name: strings.TrimSpace(name), Scopes: splitList(scopes)})
		if err != nil {
			return describe(err)
		}
		meta := metadataFor(a.server, s.Tenant.Slug, created.Agent)
		if err := store.Save(meta, created.Token); err != nil {
			// Don't leave a live credential nobody holds.
			if revokeErr := c.RevokeAgent(ctx, session, created.Agent.ID); revokeErr != nil {
				return fmt.Errorf("could not save the token (%v), and revoking the new agent %s failed; revoke it manually", err, created.Agent.ID)
			}
			return fmt.Errorf("could not save the token, so the new agent was revoked: %w", err)
		}
		return printConnected(env, store, meta)
	})
}

func metadataFor(server, tenantSlug string, agent api.Agent) credentials.Metadata {
	return credentials.Metadata{
		Server: strings.TrimRight(strings.TrimSpace(server), "/"), TenantSlug: tenantSlug,
		AgentID: agent.ID, Name: agent.Name, Scopes: agent.Scopes, ExpiresAt: agent.ExpiresAt,
	}
}

func printConnected(env Env, store credentials.Store, meta credentials.Metadata) error {
	tokenPath, err := store.TokenPath(meta)
	if err != nil {
		return err
	}
	command := "mindmesh"
	if exe, err := env.Executable(); err == nil && exe != "" {
		command = exe
	}
	out := env.Stdout
	fmt.Fprintf(out, "Agent ready: %s (%s)\n", clean(meta.Name), meta.AgentID)
	fmt.Fprintf(out, "Scopes:      %s\n", clean(strings.Join(meta.Scopes, ", ")))
	fmt.Fprintf(out, "Expires:     %s\n", meta.ExpiresAt.Local().Format("2006-01-02"))
	fmt.Fprintf(out, "Token file:  %s (the token is never printed)\n\n", tokenPath)
	fmt.Fprintf(out, "Connect your coding agent with this stdio MCP server:\n\n")
	fmt.Fprintf(out, "  Claude Code:\n    claude mcp add mindmesh -- %s mcp --agent %s\n\n", shellQuote(command), meta.AgentID)
	fmt.Fprintf(out, "  MCP JSON config (mcpServers format):\n")
	fmt.Fprintf(out, "    {\"mcpServers\": {\"mindmesh\": {\"command\": %q, \"args\": [\"mcp\", \"--agent\", %q]}}}\n", command, meta.AgentID)
	return nil
}

// shellQuote returns s quoted for a POSIX shell when it contains characters the
// shell would interpret, so a pasted command survives spaces and metacharacters.
// Ordinary paths are returned unchanged.
func shellQuote(s string) string {
	const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-"
	if s != "" && strings.Trim(s, safe) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func agentList(ctx context.Context, args []string, env Env) error {
	var a account
	fs := newFlags("agent list", env)
	a.register(fs, env)
	if rest, err := parse(fs, args); err != nil {
		return err
	} else if len(rest) > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, rest[0])
	}
	if err := a.require(); err != nil {
		return err
	}
	store, err := env.Store()
	if err != nil {
		return err
	}
	return withSession(ctx, env, a, func(c *client.Client, session string, _ api.Session) error {
		list, err := c.ListAgents(ctx, session)
		if err != nil {
			return describe(err)
		}
		if len(list.Items) == 0 {
			fmt.Fprintln(env.Stdout, "No agents. Create one with: mindmesh agent connect")
			return nil
		}
		w := tabwriter.NewWriter(env.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tSCOPES\tEXPIRES\tLAST USED\tTOKEN ON THIS DEVICE")
		for _, agent := range list.Items {
			lastUsed := "never"
			if agent.LastUsedAt != nil {
				lastUsed = agent.LastUsedAt.Local().Format("2006-01-02 15:04")
			}
			expires := agent.ExpiresAt.Local().Format("2006-01-02")
			if !agent.ExpiresAt.After(env.Now()) {
				expires += " (expired)"
			}
			local := "no"
			if _, err := store.Find(agent.ID); err == nil {
				local = "yes"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", agent.ID, clean(agent.Name), clean(strings.Join(agent.Scopes, ",")), expires, lastUsed, local)
		}
		return w.Flush()
	})
}

// agentTarget resolves the agent ID argument plus account defaults from the
// stored metadata, so rotate/revoke usually need only --email.
func agentTarget(args []string, env Env, name string) (account, string, credentials.Store, *credentials.Metadata, error) {
	var a account
	fs := newFlags(name, env)
	a.register(fs, env)
	rest, err := parse(fs, args)
	if err != nil {
		return a, "", credentials.Store{}, nil, err
	}
	if len(rest) != 1 {
		return a, "", credentials.Store{}, nil, fmt.Errorf("%w: expected one AGENT_ID", errUsage)
	}
	store, err := env.Store()
	if err != nil {
		return a, "", store, nil, err
	}
	var meta *credentials.Metadata
	if m, err := store.Find(rest[0]); err == nil {
		meta = &m
		explicit := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		if !explicit["server"] {
			a.server = m.Server
		}
		if !explicit["workspace"] {
			a.workspace = m.TenantSlug
		}
	} else if !errors.Is(err, credentials.ErrNotFound) {
		return a, "", store, nil, err
	}
	return a, rest[0], store, meta, a.require()
}

func agentRotate(ctx context.Context, args []string, env Env) error {
	a, id, store, _, err := agentTarget(args, env, "agent rotate")
	if err != nil {
		return err
	}
	return withSession(ctx, env, a, func(c *client.Client, session string, s api.Session) error {
		rotated, err := c.RotateAgentCredential(ctx, session, id)
		if err != nil {
			return describe(err)
		}
		meta := metadataFor(a.server, s.Tenant.Slug, rotated.Agent)
		if err := store.Save(meta, rotated.Token); err != nil {
			return fmt.Errorf("the old token is revoked, but the new one could not be saved (%v); run rotate again", err)
		}
		return printConnected(env, store, meta)
	})
}

func agentRevoke(ctx context.Context, args []string, env Env) error {
	a, id, store, meta, err := agentTarget(args, env, "agent revoke")
	if err != nil {
		return err
	}
	return withSession(ctx, env, a, func(c *client.Client, session string, s api.Session) error {
		if err := c.RevokeAgent(ctx, session, id); err != nil {
			return describe(err)
		}
		slug := s.Tenant.Slug
		if meta != nil {
			slug = meta.TenantSlug
		}
		if err := store.Delete(slug, id); err != nil {
			return fmt.Errorf("agent revoked, but its local files could not be removed: %w", err)
		}
		fmt.Fprintf(env.Stdout, "Agent %s revoked; its local token was deleted.\n", id)
		return nil
	})
}

// clean removes control and bidirectional-override characters from
// server-supplied text, so a hostile server can't inject terminal escapes.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
}
