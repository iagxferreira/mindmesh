// Package mcpapi is the MCP transport adapter: tools call use cases. It expects
// an already authenticated agent identity in the request context.
package mcpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

// MaxBodyBytes bounds one MCP request.
const MaxBodyBytes = 1 << 20

const toolWhoAmI = "whoami"

// The newest protocol, and the previous one for client compatibility.
var protocolVersions = []string{"2026-07-28", "2025-11-25"}

type identityKey struct{}

// WithIdentity attaches the authenticated agent to a request context.
func WithIdentity(ctx context.Context, identity usecase.AgentIdentity) context.Context {
	return context.WithValue(ctx, identityKey{}, identity)
}

// NewHandler serves stateless Streamable HTTP with JSON responses.
func NewHandler(whoami *usecase.WhoAmI, logger *slog.Logger) http.Handler {
	schemas := mcp.NewSchemaCache()
	return mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		identity, ok := r.Context().Value(identityKey{}).(usecase.AgentIdentity)
		if !ok {
			return nil // never serve without authentication
		}
		return newServer(identity, whoami, logger, schemas)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: MaxBodyBytes})
}

// newServer is built per request and bound to one identity, so a tool cannot see
// another caller's identity.
func newServer(identity usecase.AgentIdentity, whoami *usecase.WhoAmI, logger *slog.Logger, schemas *mcp.SchemaCache) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "mindmesh", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: "This connection provides only the whoami tool.\n" +
			"Call whoami once to verify the connected workspace and owner, using an empty object as input.\n" +
			"It returns safe metadata about the agent, owner, and workspace.\n" +
			"Question, knowledge, and approval tools are not available yet.\n" +
			"Do not access or request credentials.",
		SupportedProtocolVersions: protocolVersions,
		SchemaCache:               schemas,
		Capabilities:              &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	server.AddReceivingMiddleware(logToolCalls(identity.AgentID, logger))
	mcp.AddTool(server, &mcp.Tool{
		Name:        toolWhoAmI,
		Description: "Call once to verify the connected workspace and owner. Input is an empty object; returns safe agent, owner, and workspace metadata.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, api.WhoAmI, error) {
		profile, err := whoami.Execute(ctx, identity)
		if err != nil {
			// Store errors carry no request data; the client gets a fixed message.
			logger.Error("mcp tool failed", "agent_id", identity.AgentID, "tool", toolWhoAmI, "error", err)
			return nil, api.WhoAmI{}, errors.New("Something went wrong. Try again.")
		}
		return nil, whoAmIResponse(profile), nil
	})
	return server
}

// logToolCalls records who called what, never arguments or results. Unknown tool
// names are caller-controlled and are not logged verbatim.
func logToolCalls(agentID string, logger *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if method != "tools/call" {
				return result, err
			}
			tool := "unknown"
			if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params.Name == toolWhoAmI {
				tool = toolWhoAmI
			}
			outcome := "success"
			if call, ok := result.(*mcp.CallToolResult); err != nil || (ok && call.IsError) {
				outcome = "error"
			}
			logger.Info("mcp tool call", "agent_id", agentID, "tool", tool, "outcome", outcome)
			return result, err
		}
	}
}

func whoAmIResponse(p usecase.AgentProfile) api.WhoAmI {
	return api.WhoAmI{
		Agent:  api.WhoAmIAgent{ID: p.Agent.ID, Name: p.Agent.Name, Scopes: p.Agent.Scopes, ExpiresAt: p.Agent.ExpiresAt.UTC()},
		Owner:  api.WhoAmIOwner{ID: p.Owner.ID, Name: p.Owner.Name, Email: p.Owner.Email},
		Tenant: api.Tenant{ID: p.Tenant.ID, Name: p.Tenant.Name, Slug: p.Tenant.Slug},
	}
}
