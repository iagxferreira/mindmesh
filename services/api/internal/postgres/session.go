package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/usecase"
)

// FindCredentials returns the verifier of exactly one tenant account.
func (s *Store) FindCredentials(ctx context.Context, tenantSlug, email string) (usecase.Credentials, error) {
	var c usecase.Credentials
	err := s.pool.QueryRow(ctx,
		"SELECT tenant_id, user_id, password_hash FROM auth.lookup_credentials($1, $2)", tenantSlug, email,
	).Scan(&c.TenantID, &c.UserID, &c.PasswordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return usecase.Credentials{}, usecase.ErrInvalidCredentials
	}
	if err != nil {
		return usecase.Credentials{}, fmt.Errorf("lookup credentials: %w", err)
	}
	return c, nil
}

// IssueSession stores a digest for a verified account and returns its metadata,
// unless its password verifier has been replaced since it was read.
func (s *Store) IssueSession(ctx context.Context, verified usecase.Credentials, tokenDigest []byte, expiresAt time.Time) (usecase.Account, error) {
	var account usecase.Account
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var issued bool
		err := tx.QueryRow(ctx, "SELECT auth.issue_verified_session($1, $2, $3, $4, $5)",
			verified.TenantID, verified.UserID, verified.PasswordHash, tokenDigest, expiresAt,
		).Scan(&issued)
		if err != nil {
			return err
		}
		if !issued {
			return usecase.ErrInvalidCredentials
		}
		account, err = readAccount(ctx, tx, verified.TenantID, verified.UserID)
		return err
	})
	if err != nil {
		return usecase.Account{}, fmt.Errorf("issue session: %w", err)
	}
	return account, nil
}

// FindSession resolves a digest, then reads metadata under that tenant's RLS
// context in the same transaction.
func (s *Store) FindSession(ctx context.Context, tokenDigest []byte) (usecase.Session, error) {
	var session usecase.Session
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var tenantID, userID string
		err := tx.QueryRow(ctx,
			"SELECT tenant_id, user_id, expires_at FROM auth.resolve_session($1)", tokenDigest,
		).Scan(&tenantID, &userID, &session.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		session.Account, err = readAccount(ctx, tx, tenantID, userID)
		return err
	})
	if err != nil {
		return usecase.Session{}, fmt.Errorf("find session: %w", err)
	}
	session.ExpiresAt = session.ExpiresAt.UTC()
	return session, nil
}

// RevokeSession deletes a live session; the statement commits on its own.
func (s *Store) RevokeSession(ctx context.Context, tokenDigest []byte) (bool, error) {
	var revoked bool
	if err := s.pool.QueryRow(ctx, "SELECT auth.revoke_session($1)", tokenDigest).Scan(&revoked); err != nil {
		return false, fmt.Errorf("revoke session: %w", err)
	}
	return revoked, nil
}
