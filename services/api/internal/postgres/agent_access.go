package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/usecase"
)

// FindAgentCredential resolves a digest through the narrow bootstrap function.
func (s *Store) FindAgentCredential(ctx context.Context, tokenDigest []byte) (usecase.AgentIdentity, error) {
	var i usecase.AgentIdentity
	err := s.pool.QueryRow(ctx,
		"SELECT tenant_id, agent_id, owner_id, scopes, expires_at FROM auth.resolve_agent_token($1)", tokenDigest,
	).Scan(&i.TenantID, &i.AgentID, &i.OwnerID, &i.Scopes, &i.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return usecase.AgentIdentity{}, usecase.ErrUnauthenticated
	}
	if err != nil {
		return usecase.AgentIdentity{}, fmt.Errorf("resolve agent token: %w", err)
	}
	return i, nil
}

// TouchAgent updates last_used_at only when the recorded use is old enough.
func (s *Store) TouchAgent(ctx context.Context, i usecase.AgentIdentity, now, notAfter time.Time) error {
	err := s.inTenantTx(ctx, i.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE app.agents SET last_used_at = $3
			WHERE id = $1 AND owner_id = $2 AND (last_used_at IS NULL OR last_used_at <= $4)`,
			i.AgentID, i.OwnerID, now, notAfter)
		return err
	})
	if err != nil {
		return fmt.Errorf("update last use: %w", err)
	}
	return nil
}

// ReadAgentProfile reads the agent, owner, and tenant under that tenant's RLS.
func (s *Store) ReadAgentProfile(ctx context.Context, i usecase.AgentIdentity) (usecase.AgentProfile, error) {
	var p usecase.AgentProfile
	err := s.inTenantTx(ctx, i.TenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT a.id, a.tenant_id, a.owner_id, a.name, a.scopes, a.created_at, a.expires_at, a.last_used_at,
				u.id, u.tenant_id, u.name, u.email, u.role, t.id, t.name, t.slug
			FROM app.agents AS a
			JOIN app.users AS u ON u.tenant_id = a.tenant_id AND u.id = a.owner_id
			JOIN app.tenants AS t ON t.id = a.tenant_id
			WHERE a.id = $1 AND a.owner_id = $2`, i.AgentID, i.OwnerID,
		).Scan(&p.Agent.ID, &p.Agent.TenantID, &p.Agent.OwnerID, &p.Agent.Name, &p.Agent.Scopes,
			&p.Agent.CreatedAt, &p.Agent.ExpiresAt, &p.Agent.LastUsedAt,
			&p.Owner.ID, &p.Owner.TenantID, &p.Owner.Name, &p.Owner.Email, &p.Owner.Role,
			&p.Tenant.ID, &p.Tenant.Name, &p.Tenant.Slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrUnauthenticated
		}
		return err
	})
	if err != nil {
		return usecase.AgentProfile{}, fmt.Errorf("select agent profile: %w", err)
	}
	return p, nil
}
