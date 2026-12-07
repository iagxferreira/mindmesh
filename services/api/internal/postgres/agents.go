package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/usecase"
)

const agentColumns = "id, tenant_id, owner_id, name, scopes, created_at, expires_at, last_used_at"

func scanAgent(row pgx.CollectableRow) (usecase.Agent, error) {
	var a usecase.Agent
	err := row.Scan(&a.ID, &a.TenantID, &a.OwnerID, &a.Name, &a.Scopes, &a.CreatedAt, &a.ExpiresAt, &a.LastUsedAt)
	return a, err
}

// inTenantTx runs fn in one transaction scoped to a tenant.
func (s *Store) inTenantTx(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := setTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// CreateAgent inserts an agent unless the owner is at the limit.
func (s *Store) CreateAgent(ctx context.Context, in usecase.NewAgent, limit int) (usecase.Agent, error) {
	var agent usecase.Agent
	err := s.inTenantTx(ctx, in.TenantID, func(tx pgx.Tx) error {
		// Serialize creation per owner so concurrent requests cannot pass the count.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "agents:"+in.OwnerID); err != nil {
			return err
		}
		var owned int
		if err := tx.QueryRow(ctx, "SELECT count(id) FROM app.agents WHERE owner_id = $1", in.OwnerID).Scan(&owned); err != nil {
			return err
		}
		if owned >= limit {
			return usecase.ErrAgentLimit
		}
		rows, err := tx.Query(ctx, `
			INSERT INTO app.agents (tenant_id, owner_id, name, scopes, token_hash, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING `+agentColumns,
			in.TenantID, in.OwnerID, in.Name, in.Scopes, in.TokenDigest, in.CreatedAt, in.ExpiresAt)
		if err != nil {
			return err
		}
		agent, err = pgx.CollectExactlyOneRow(rows, scanAgent)
		return err
	})
	if err != nil {
		return usecase.Agent{}, fmt.Errorf("insert agent: %w", err)
	}
	return agent, nil
}

// ListAgents returns one owner's agents, newest first.
func (s *Store) ListAgents(ctx context.Context, tenantID, ownerID string) ([]usecase.Agent, error) {
	var agents []usecase.Agent
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			"SELECT "+agentColumns+" FROM app.agents WHERE owner_id = $1 ORDER BY created_at DESC, id DESC", ownerID)
		if err != nil {
			return err
		}
		agents, err = pgx.CollectRows(rows, scanAgent)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("select agents: %w", err)
	}
	return agents, nil
}

// RotateAgent replaces the digest and expiry in one statement.
func (s *Store) RotateAgent(ctx context.Context, tenantID, ownerID, agentID string, tokenDigest []byte, expiresAt time.Time) (usecase.Agent, error) {
	var agent usecase.Agent
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE app.agents SET token_hash = $3, expires_at = $4
			WHERE id = $1 AND owner_id = $2
			RETURNING `+agentColumns, agentID, ownerID, tokenDigest, expiresAt)
		if err != nil {
			return err
		}
		agent, err = pgx.CollectExactlyOneRow(rows, scanAgent)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrNotFound
		}
		return err
	})
	if err != nil {
		return usecase.Agent{}, fmt.Errorf("update agent: %w", err)
	}
	return agent, nil
}

// DeleteAgent removes one of the owner's agents.
func (s *Store) DeleteAgent(ctx context.Context, tenantID, ownerID, agentID string) error {
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM app.agents WHERE id = $1 AND owner_id = $2", agentID, ownerID)
		if err == nil && tag.RowsAffected() == 0 {
			return usecase.ErrNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("delete agent: %w", err)
	}
	return nil
}
