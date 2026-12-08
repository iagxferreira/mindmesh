package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
)

const (
	// AgentTTL is the fixed lifetime of an agent credential.
	AgentTTL = 90 * 24 * time.Hour
	// MaxAgents bounds the unrevoked agents of one user, expired ones included.
	MaxAgents = 20
)

var (
	ErrNotFound   = errors.New("not found")
	ErrAgentLimit = errors.New("agent limit reached")
)

// Scopes lists every known agent scope in ascending order.
var Scopes = []string{"knowledge:propose", "knowledge:read", "requests:create", "requests:read", "requests:respond"}

var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Agent is safe agent metadata.
type Agent struct {
	ID, TenantID, OwnerID, Name string
	Scopes                      []string
	CreatedAt, ExpiresAt        time.Time
	LastUsedAt                  *time.Time
}

// AgentCredential is a newly issued agent token. Token is secret.
type AgentCredential struct {
	Agent Agent
	Token string
}

// NewAgent is the validated data of an agent to persist.
type NewAgent struct {
	TenantID, OwnerID, Name string
	Scopes                  []string
	TokenDigest             []byte
	CreatedAt, ExpiresAt    time.Time
}

// AgentStore persists agents. Every operation is limited to one owner within one
// tenant; RotateAgent and DeleteAgent return ErrNotFound for anything else.
type AgentStore interface {
	// CreateAgent returns ErrAgentLimit when the owner already has limit agents,
	// including under concurrent creation.
	CreateAgent(ctx context.Context, agent NewAgent, limit int) (Agent, error)
	ListAgents(ctx context.Context, tenantID, ownerID string) ([]Agent, error)
	RotateAgent(ctx context.Context, tenantID, ownerID, agentID string, tokenDigest []byte, expiresAt time.Time) (Agent, error)
	DeleteAgent(ctx context.Context, tenantID, ownerID, agentID string) error
}

// CreateAgentInput is the unvalidated create request.
type CreateAgentInput struct {
	Name   string
	Scopes []string
}

// CreateAgent registers an agent for the session's user.
type CreateAgent struct {
	Sessions *GetSession
	Agents   AgentStore
	Tokens   TokenGenerator
	Now      func() time.Time
}

// Execute authenticates, validates, and issues the first credential.
func (u *CreateAgent) Execute(ctx context.Context, sessionToken string, in CreateAgentInput) (AgentCredential, error) {
	session, err := u.Sessions.Active(ctx, sessionToken)
	if err != nil {
		return AgentCredential{}, err
	}
	v := validator{}
	name := v.name("name", in.Name)
	scopes := v.scopes("scopes", in.Scopes)
	if err := v.err(); err != nil {
		return AgentCredential{}, err
	}
	token, digest, err := u.Tokens.NewToken()
	if err != nil {
		return AgentCredential{}, fmt.Errorf("generate token: %w", err)
	}
	now := u.Now().UTC().Truncate(time.Microsecond)
	agent, err := u.Agents.CreateAgent(ctx, NewAgent{
		TenantID: session.Tenant.ID, OwnerID: session.User.ID, Name: name, Scopes: scopes,
		TokenDigest: digest, CreatedAt: now, ExpiresAt: now.Add(AgentTTL),
	}, MaxAgents)
	if err != nil {
		return AgentCredential{}, fmt.Errorf("create agent: %w", err)
	}
	return AgentCredential{Agent: agent, Token: token}, nil
}

func (v validator) scopes(field string, values []string) []string {
	sorted := slices.Sorted(slices.Values(values))
	ok := len(sorted) >= 1 && len(sorted) <= len(Scopes) && len(slices.Compact(slices.Clone(sorted))) == len(sorted)
	for _, scope := range sorted {
		ok = ok && slices.Contains(Scopes, scope)
	}
	if !ok {
		v[field] = "Choose 1–5 different known scopes."
	}
	return sorted
}

// ListAgents lists the session user's agents, newest first.
type ListAgents struct {
	Sessions *GetSession
	Agents   AgentStore
}

// Execute returns only the caller's agents.
func (u *ListAgents) Execute(ctx context.Context, sessionToken string) ([]Agent, error) {
	session, err := u.Sessions.Active(ctx, sessionToken)
	if err != nil {
		return nil, err
	}
	agents, err := u.Agents.ListAgents(ctx, session.Tenant.ID, session.User.ID)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	return agents, nil
}

// RotateAgentCredential atomically replaces an agent's token.
type RotateAgentCredential struct {
	Sessions *GetSession
	Agents   AgentStore
	Tokens   TokenGenerator
	Now      func() time.Time
}

// Execute invalidates the previous token and starts a new lifetime.
func (u *RotateAgentCredential) Execute(ctx context.Context, sessionToken, agentID string) (AgentCredential, error) {
	session, err := u.Sessions.Active(ctx, sessionToken)
	if err != nil {
		return AgentCredential{}, err
	}
	if !idPattern.MatchString(agentID) {
		return AgentCredential{}, ErrNotFound
	}
	token, digest, err := u.Tokens.NewToken()
	if err != nil {
		return AgentCredential{}, fmt.Errorf("generate token: %w", err)
	}
	expiresAt := u.Now().UTC().Truncate(time.Microsecond).Add(AgentTTL)
	agent, err := u.Agents.RotateAgent(ctx, session.Tenant.ID, session.User.ID, agentID, digest, expiresAt)
	if err != nil {
		return AgentCredential{}, fmt.Errorf("rotate agent: %w", err)
	}
	return AgentCredential{Agent: agent, Token: token}, nil
}

// RevokeAgent deletes an agent and with it the credential.
type RevokeAgent struct {
	Sessions *GetSession
	Agents   AgentStore
}

// Execute succeeds only once the deletion has committed.
func (u *RevokeAgent) Execute(ctx context.Context, sessionToken, agentID string) error {
	session, err := u.Sessions.Active(ctx, sessionToken)
	if err != nil {
		return err
	}
	if !idPattern.MatchString(agentID) {
		return ErrNotFound
	}
	if err := u.Agents.DeleteAgent(ctx, session.Tenant.ID, session.User.ID, agentID); err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}
	return nil
}
