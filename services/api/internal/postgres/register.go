package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mindmesh.local/api/internal/usecase"
)

// RegisterTenant creates the tenant, admin, and session in one transaction.
func (s *Store) RegisterTenant(ctx context.Context, in usecase.NewTenant) (usecase.Account, error) {
	var account usecase.Account
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var tenantID, userID string
		err := tx.QueryRow(ctx,
			"SELECT tenant_id, user_id FROM auth.register_tenant($1, $2, $3, $4, $5, $6, $7)",
			in.TenantName, in.TenantSlug, in.UserName, in.Email, in.PasswordHash, in.TokenDigest, in.ExpiresAt,
		).Scan(&tenantID, &userID)
		if err != nil {
			return err
		}
		account, err = readAccount(ctx, tx, tenantID, userID)
		return err
	})
	var problem *pgconn.PgError
	if errors.As(err, &problem) && problem.ConstraintName == "tenants_slug_key" {
		return usecase.Account{}, usecase.ErrSlugTaken
	}
	if err != nil {
		return usecase.Account{}, fmt.Errorf("register tenant: %w", err)
	}
	return account, nil
}

// readAccount enters the tenant context and reads safe metadata under RLS.
func readAccount(ctx context.Context, tx pgx.Tx, tenantID, userID string) (usecase.Account, error) {
	var a usecase.Account
	if err := setTenant(ctx, tx, tenantID); err != nil {
		return a, err
	}
	err := tx.QueryRow(ctx, `
		SELECT t.id, t.name, t.slug, u.id, u.tenant_id, u.name, u.email, u.role, u.must_change_password
		FROM app.users AS u
		JOIN app.tenants AS t ON t.id = u.tenant_id
		WHERE u.tenant_id = $1 AND u.id = $2`, tenantID, userID,
	).Scan(&a.Tenant.ID, &a.Tenant.Name, &a.Tenant.Slug,
		&a.User.ID, &a.User.TenantID, &a.User.Name, &a.User.Email, &a.User.Role, &a.MustChangePassword)
	return a, err
}
