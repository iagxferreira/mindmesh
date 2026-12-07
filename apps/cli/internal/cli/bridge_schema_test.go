package cli

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBridgeSkipsMalformedServerTools(t *testing.T) {
	bridge := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	for name, tool := range map[string]*mcp.Tool{
		"nil":           nil,
		"no-name":       {InputSchema: map[string]any{"type": "object"}},
		"no-schema":     {Name: "a"},
		"string-schema": {Name: "b", InputSchema: map[string]any{"type": "string"}},
		"not-a-map":     {Name: "c", InputSchema: "object"},
	} {
		if err := addForwardedTool(bridge, nil, tool); err == nil {
			t.Errorf("%s: accepted a malformed tool", name)
		}
	}
	if err := addForwardedTool(bridge, nil, &mcp.Tool{Name: "ok", InputSchema: map[string]any{"type": "object"}}); err != nil {
		t.Fatalf("rejected a valid tool: %v", err)
	}
}
