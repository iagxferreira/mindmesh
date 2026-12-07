package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/shared/client"
	"mindmesh.local/shared/credentials"
)

func runMCP(ctx context.Context, args []string, env Env) error {
	var agentID string
	fs := newFlags("mcp", env)
	fs.StringVar(&agentID, "agent", "", "agent ID created by `mindmesh agent connect`")
	if rest, err := parse(fs, args); err != nil {
		return err
	} else if len(rest) > 0 || agentID == "" {
		return fmt.Errorf("%w: mcp needs --agent AGENT_ID", errUsage)
	}
	store, err := env.Store()
	if err != nil {
		return err
	}
	meta, err := store.Find(agentID)
	if errors.Is(err, credentials.ErrNotFound) {
		return fmt.Errorf("no token for agent %s on this device; run `mindmesh agent connect` or `mindmesh agent rotate %s`", agentID, agentID)
	} else if err != nil {
		return err
	}
	if !meta.ExpiresAt.After(env.Now()) {
		return fmt.Errorf("agent %s expired on %s; run `mindmesh agent rotate %s`", agentID, meta.ExpiresAt.Local().Format("2006-01-02"), agentID)
	}
	token, err := store.Token(meta)
	if err != nil {
		return err
	}
	return serveBridge(ctx, meta.Server, token, &mcp.StdioTransport{}, env)
}

// serveBridge connects to the Mindmesh MCP endpoint as a client, re-exposes its
// tools on the local transport, and forwards each call unchanged.
func serveBridge(ctx context.Context, server, token string, local mcp.Transport, env Env) error {
	// client.New enforces HTTPS (or loopback HTTP) and rejects credentials,
	// queries and fragments in the stored server URL.
	if _, err := client.New(server); err != nil {
		return fmt.Errorf("stored server URL is not usable: %w", err)
	}
	base, err := url.Parse(server)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(base.String(), "/") + "/mcp"
	httpClient := &http.Client{
		Transport: &bearerTransport{base: http.DefaultTransport, token: token, host: base.Host, scheme: base.Scheme},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("refusing to follow a redirect with agent credentials")
		},
	}
	remote := mcp.NewClient(&mcp.Implementation{Name: "mindmesh-bridge", Version: Version}, nil)
	connectCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	session, err := remote.Connect(connectCtx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: httpClient, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("cannot connect to Mindmesh at %s (if the agent was revoked or expired, run `mindmesh agent rotate`): %w", server, err)
	}
	defer session.Close()

	bridge := mcp.NewServer(&mcp.Implementation{Name: "mindmesh", Version: Version}, &mcp.ServerOptions{
		Instructions: session.InitializeResult().Instructions,
	})
	count := 0
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list Mindmesh tools: %w", err)
		}
		if err := addForwardedTool(bridge, session, tool); err != nil {
			fmt.Fprintf(env.Stderr, "mindmesh: skipping tool %q from the server: %v\n", clean(tool.Name), err)
			continue
		}
		count++
	}
	// Only discover prompts if advertised; the connection-first API currently
	// exposes tools only. Prompt metadata is forwarded, never executed locally.
	if session.InitializeResult().Capabilities.Prompts != nil {
		for prompt, err := range session.Prompts(ctx, nil) {
			if err != nil {
				return fmt.Errorf("list Mindmesh prompts: %w", err)
			}
			if prompt == nil || prompt.Name == "" {
				return errors.New("server returned an invalid prompt")
			}
			name := prompt.Name
			bridge.AddPrompt(prompt, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				params := *req.Params
				params.Name = name
				return session.GetPrompt(ctx, &params)
			})
		}
	}
	fmt.Fprintf(env.Stderr, "mindmesh: bridging %d tool(s) from %s\n", count, server)
	if err := bridge.Run(ctx, local); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// addForwardedTool re-exposes one server tool. It validates what the SDK would
// otherwise panic on, so a misbehaving server can't crash the bridge.
func addForwardedTool(bridge *mcp.Server, session *mcp.ClientSession, tool *mcp.Tool) (err error) {
	if tool == nil || tool.Name == "" {
		return errors.New("missing name")
	}
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok || schema["type"] != "object" {
		return errors.New("input schema is not a JSON object schema")
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("rejected by the MCP SDK: %v", r)
		}
	}()
	name := tool.Name
	bridge.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return session.CallTool(ctx, &mcp.CallToolParams{
			Meta: req.Params.Meta, Name: name, Arguments: req.Params.Arguments,
			InputResponses: req.Params.InputResponses, RequestState: req.Params.RequestState,
		})
	})
	return nil
}

// bearerTransport adds the agent token only to requests for the configured
// origin, so a misbehaving redirect or link can never carry it elsewhere.
type bearerTransport struct {
	base         http.RoundTripper
	token        string
	host, scheme string
}

func (t *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != t.host || req.URL.Scheme != t.scheme {
		return nil, errors.New("refusing to send agent credentials to another origin")
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(req)
}
