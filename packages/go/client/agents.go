package client

import (
	"context"
	"errors"
	"net/http"

	"mindmesh.local/shared/api"
)

var errInvalidAgentID = errors.New("invalid agent ID")

// CreateAgent registers an agent for the session's user. The returned
// credential contains a secret token.
func (c *Client) CreateAgent(ctx context.Context, sessionToken string, input api.CreateAgentRequest) (api.AgentCredential, error) {
	var result api.AgentCredential
	if err := c.do(ctx, http.MethodPost, "/v1/agents", http.StatusCreated, sessionToken, input, &result); err != nil {
		return api.AgentCredential{}, err
	}
	return result, nil
}

func (c *Client) ListAgents(ctx context.Context, sessionToken string) (api.AgentList, error) {
	var result api.AgentList
	if err := c.do(ctx, http.MethodGet, "/v1/agents", http.StatusOK, sessionToken, nil, &result); err != nil {
		return api.AgentList{}, err
	}
	return result, nil
}

// RotateAgentCredential invalidates the agent's token and returns a new one.
func (c *Client) RotateAgentCredential(ctx context.Context, sessionToken, agentID string) (api.AgentCredential, error) {
	if !validID(agentID) {
		return api.AgentCredential{}, errInvalidAgentID
	}
	var result api.AgentCredential
	if err := c.do(ctx, http.MethodPost, "/v1/agents/"+agentID+"/credential", http.StatusOK, sessionToken, nil, &result); err != nil {
		return api.AgentCredential{}, err
	}
	if result.Agent.ID != agentID {
		return api.AgentCredential{}, errors.New("server returned a credential for a different agent")
	}
	return result, nil
}

// RevokeAgent disables the agent and its credential immediately.
func (c *Client) RevokeAgent(ctx context.Context, sessionToken, agentID string) error {
	if !validID(agentID) {
		return errInvalidAgentID
	}
	return c.do(ctx, http.MethodDelete, "/v1/agents/"+agentID, http.StatusNoContent, sessionToken, nil, nil)
}
