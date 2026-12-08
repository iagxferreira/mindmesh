package api

import "time"

// Agent scopes. See docs/contracts/agents-mcp-v1.md.
const (
	ScopeKnowledgeRead    = "knowledge:read"
	ScopeKnowledgePropose = "knowledge:propose"
	ScopeRequestsCreate   = "requests:create"
	ScopeRequestsRead     = "requests:read"
	ScopeRequestsRespond  = "requests:respond"
)

// AgentScopes lists every known scope in ascending order.
var AgentScopes = []string{
	ScopeKnowledgePropose, ScopeKnowledgeRead,
	ScopeRequestsCreate, ScopeRequestsRead, ScopeRequestsRespond,
}

// AgentTokenPrefix identifies agent credentials, so secret scanners can find leaks.
const AgentTokenPrefix = "mma_"

// Agent is safe metadata. It never contains a token or token digest.
type Agent struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenantId"`
	OwnerID    string     `json:"ownerId"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

type CreateAgentRequest struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// AgentCredential contains a secret. Write Token only to the credentials folder;
// never print, log, or return it through frontend bindings.
type AgentCredential struct {
	Agent Agent  `json:"agent"`
	Token string `json:"token"`
}

type AgentList struct {
	Items []Agent `json:"items"`
}

// WhoAmI is the structured output of the MCP whoami tool.
type WhoAmI struct {
	Agent  WhoAmIAgent `json:"agent"`
	Owner  WhoAmIOwner `json:"owner"`
	Tenant Tenant      `json:"tenant"`
}

type WhoAmIAgent struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Scopes    []string  `json:"scopes"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type WhoAmIOwner struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
