package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mindmesh.local/api/internal/usecase"
)

func scanMember(row pgx.CollectableRow) (usecase.Member, error) {
	var m usecase.Member
	err := row.Scan(&m.ID, &m.Name, &m.Email, &m.Role, &m.CreatedAt)
	return m, err
}

func scanInvitation(row pgx.CollectableRow) (usecase.Invitation, error) {
	var i usecase.Invitation
	err := row.Scan(&i.ID, &i.Email, &i.CreatedAt, &i.ExpiresAt)
	return i, err
}

func emailTaken(err error) error {
	var problem *pgconn.PgError
	if errors.As(err, &problem) && problem.ConstraintName == "users_tenant_email_key" {
		return usecase.ErrEmailTaken
	}
	return err
}

// lockEmail serializes invitations and account creation for one address.
func lockEmail(ctx context.Context, tx pgx.Tx, tenantID, email string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "email:"+tenantID+":"+email)
	return err
}

// ListMembers returns the tenant's accounts, oldest first.
func (s *Store) ListMembers(ctx context.Context, tenantID string) ([]usecase.Member, error) {
	var members []usecase.Member
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id, name, email, role, created_at FROM app.users WHERE tenant_id = $1 ORDER BY created_at, id", tenantID)
		if err != nil {
			return err
		}
		members, err = pgx.CollectRows(rows, scanMember)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("select members: %w", err)
	}
	return members, nil
}

// CreateMember inserts an account and drops any pending invitation for it.
func (s *Store) CreateMember(ctx context.Context, in usecase.NewMember) (usecase.Member, error) {
	var member usecase.Member
	err := s.inTenantTx(ctx, in.TenantID, func(tx pgx.Tx) error {
		if err := lockEmail(ctx, tx, in.TenantID, in.Email); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			INSERT INTO app.users (tenant_id, name, email, password_hash, role, must_change_password)
			VALUES ($1, $2, $3, $4, 'member', true)
			RETURNING id, name, email, role, created_at`, in.TenantID, in.Name, in.Email, in.PasswordHash)
		if err != nil {
			return err
		}
		if member, err = pgx.CollectExactlyOneRow(rows, scanMember); err != nil {
			return emailTaken(err)
		}
		_, err = tx.Exec(ctx, "DELETE FROM app.invitations WHERE tenant_id = $1 AND email = $2", in.TenantID, in.Email)
		return err
	})
	if err != nil {
		return usecase.Member{}, fmt.Errorf("insert member: %w", emailTaken(err))
	}
	return member, nil
}

// ListInvitations returns unexpired invitations, newest first.
func (s *Store) ListInvitations(ctx context.Context, tenantID string, now time.Time) ([]usecase.Invitation, error) {
	var invitations []usecase.Invitation
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, email, created_at, expires_at FROM app.invitations
			WHERE tenant_id = $1 AND expires_at > $2 ORDER BY created_at DESC, id`, tenantID, now)
		if err != nil {
			return err
		}
		invitations, err = pgx.CollectRows(rows, scanInvitation)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("select invitations: %w", err)
	}
	return invitations, nil
}

// CreateInvitation replaces the pending invitation for an email.
func (s *Store) CreateInvitation(ctx context.Context, in usecase.NewInvitation) (usecase.Invitation, error) {
	var invitation usecase.Invitation
	err := s.inTenantTx(ctx, in.TenantID, func(tx pgx.Tx) error {
		if err := lockEmail(ctx, tx, in.TenantID, in.Email); err != nil {
			return err
		}
		var member bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM app.users WHERE tenant_id = $1 AND email = $2)", in.TenantID, in.Email).Scan(&member); err != nil {
			return err
		}
		if member {
			return usecase.ErrEmailTaken
		}
		if _, err := tx.Exec(ctx, "DELETE FROM app.invitations WHERE tenant_id = $1 AND email = $2", in.TenantID, in.Email); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			INSERT INTO app.invitations (tenant_id, email, code_hash, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id, email, created_at, expires_at`,
			in.TenantID, in.Email, in.CodeDigest, in.CreatedAt, in.ExpiresAt)
		if err != nil {
			return err
		}
		invitation, err = pgx.CollectExactlyOneRow(rows, scanInvitation)
		return err
	})
	if err != nil {
		return usecase.Invitation{}, fmt.Errorf("insert invitation: %w", err)
	}
	return invitation, nil
}

// DeleteInvitation revokes a pending invitation of this tenant.
func (s *Store) DeleteInvitation(ctx context.Context, tenantID, id string) error {
	err := s.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM app.invitations WHERE tenant_id = $1 AND id = $2", tenantID, id)
		if err == nil && tag.RowsAffected() == 0 {
			return usecase.ErrNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("delete invitation: %w", err)
	}
	return nil
}

// AcceptInvitation joins through the bootstrap function in one transaction.
func (s *Store) AcceptInvitation(ctx context.Context, in usecase.Acceptance) (usecase.Account, error) {
	var account usecase.Account
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var tenantID, userID string
		err := tx.QueryRow(ctx, "SELECT tenant_id, user_id FROM auth.accept_invitation($1, $2, $3, $4, $5, $6)",
			in.TenantSlug, in.CodeDigest, in.Name, in.PasswordHash, in.TokenDigest, in.ExpiresAt,
		).Scan(&tenantID, &userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrInvalidInvitation
		}
		if err != nil {
			return emailTaken(err)
		}
		account, err = readAccount(ctx, tx, tenantID, userID)
		return err
	})
	if err != nil {
		return usecase.Account{}, fmt.Errorf("accept invitation: %w", err)
	}
	return account, nil
}

// SessionPassword reads the verifier of the session's own user.
func (s *Store) SessionPassword(ctx context.Context, tokenDigest []byte) (string, error) {
	var hash *string
	if err := s.pool.QueryRow(ctx, "SELECT auth.session_password($1)", tokenDigest).Scan(&hash); err != nil {
		return "", fmt.Errorf("read session password: %w", err)
	}
	if hash == nil {
		return "", usecase.ErrUnauthenticated
	}
	return *hash, nil
}

// ReplacePassword commits the swap and session revocation together.
func (s *Store) ReplacePassword(ctx context.Context, tokenDigest []byte, currentHash, newHash string) (bool, error) {
	var changed bool
	if err := s.pool.QueryRow(ctx, "SELECT auth.change_password($1, $2, $3)", tokenDigest, currentHash, newHash).Scan(&changed); err != nil {
		return false, fmt.Errorf("change password: %w", err)
	}
	return changed, nil
}
