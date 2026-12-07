package usecase

import (
	"context"
	"fmt"
	"time"
)

// lastUsedResolution limits how often an agent's last use is written.
const lastUsedResolution = time.Minute

// AgentIdentity is who an agent credential acts as.
type AgentIdentity struct {
	TenantID, AgentID, OwnerID string
	Scopes                     []string
	ExpiresAt                  time.Time
}

// AgentCredentialStore resolves agent tokens. FindAgentCredential returns
// ErrUnauthenticated for unknown, expired, rotated, or revoked digests.
type AgentCredentialStore interface {
	FindAgentCredential(ctx context.Context, tokenDigest []byte) (AgentIdentity, error)
	// TouchAgent records a use at now, unless one after notAfter is recorded.
	TouchAgent(ctx context.Context, identity AgentIdentity, now, notAfter time.Time) error
}

// AgentThrottle admits an agent's request or says how long it must wait.
type AgentThrottle interface {
	Admit(agentID string) (bool, time.Duration)
}

// AuthenticateAgent turns an agent token into an identity, on every request.
type AuthenticateAgent struct {
	Agents   AgentCredentialStore
	Tokens   TokenDigester
	Throttle AgentThrottle
	Now      func() time.Time
}

// Execute resolves the token, so revocation is immediate, then applies the
// agent's limit before writing anything.
func (u *AuthenticateAgent) Execute(ctx context.Context, token string) (AgentIdentity, error) {
	digest, ok := u.Tokens.Digest(token)
	if !ok {
		return AgentIdentity{}, ErrUnauthenticated
	}
	identity, err := u.Agents.FindAgentCredential(ctx, digest)
	if err != nil {
		return AgentIdentity{}, fmt.Errorf("find agent credential: %w", err)
	}
	now := u.Now().UTC()
	if !now.Before(identity.ExpiresAt) {
		return AgentIdentity{}, ErrUnauthenticated
	}
	if ok, wait := u.Throttle.Admit(identity.AgentID); !ok {
		return AgentIdentity{}, &RateLimitedError{Wait: wait}
	}
	if err := u.Agents.TouchAgent(ctx, identity, now, now.Add(-lastUsedResolution)); err != nil {
		return AgentIdentity{}, fmt.Errorf("record agent use: %w", err)
	}
	return identity, nil
}

// AgentProfile describes an agent, its owner, and its tenant.
type AgentProfile struct {
	Agent  Agent
	Owner  User
	Tenant Tenant
}

// AgentProfileReader returns ErrUnauthenticated if the agent no longer exists.
type AgentProfileReader interface {
	ReadAgentProfile(ctx context.Context, identity AgentIdentity) (AgentProfile, error)
}

// WhoAmI describes the calling agent.
type WhoAmI struct {
	Profiles AgentProfileReader
}

// Execute reads the profile within the identity's tenant.
func (u *WhoAmI) Execute(ctx context.Context, identity AgentIdentity) (AgentProfile, error) {
	profile, err := u.Profiles.ReadAgentProfile(ctx, identity)
	if err != nil {
		return AgentProfile{}, fmt.Errorf("read agent profile: %w", err)
	}
	return profile, nil
}
