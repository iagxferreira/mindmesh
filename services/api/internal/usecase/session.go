package usecase

import (
	"context"
	"fmt"
	"time"
)

// TokenDigester digests a presented token, rejecting malformed ones.
type TokenDigester interface {
	Digest(token string) ([]byte, bool)
}

// SessionReader resolves a live session and reads its tenant-scoped account.
// It returns ErrUnauthenticated for unknown, expired, or revoked digests.
type SessionReader interface {
	FindSession(ctx context.Context, tokenDigest []byte) (Session, error)
}

// SessionRevoker reports whether a live session was revoked.
type SessionRevoker interface {
	RevokeSession(ctx context.Context, tokenDigest []byte) (bool, error)
}

// GetSession is the only way to turn a token into an identity.
type GetSession struct {
	Sessions SessionReader
	Tokens   TokenDigester
	Now      func() time.Time
}

// Execute returns the session identified by token.
func (u *GetSession) Execute(ctx context.Context, token string) (Session, error) {
	digest, ok := u.Tokens.Digest(token)
	if !ok {
		return Session{}, ErrUnauthenticated
	}
	session, err := u.Sessions.FindSession(ctx, digest)
	if err != nil {
		return Session{}, fmt.Errorf("find session: %w", err)
	}
	if !u.Now().Before(session.ExpiresAt) {
		return Session{}, ErrUnauthenticated
	}
	return session, nil
}

// Active is Execute for everything a pending password change must block.
func (u *GetSession) Active(ctx context.Context, token string) (Session, error) {
	session, err := u.Execute(ctx, token)
	if err == nil && session.MustChangePassword {
		return Session{}, ErrPasswordChangeRequired
	}
	return session, err
}

// Logout revokes only the presented session.
type Logout struct {
	Sessions SessionRevoker
	Tokens   TokenDigester
}

// Execute succeeds only once revocation has been committed.
func (u *Logout) Execute(ctx context.Context, token string) error {
	digest, ok := u.Tokens.Digest(token)
	if !ok {
		return ErrUnauthenticated
	}
	revoked, err := u.Sessions.RevokeSession(ctx, digest)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if !revoked {
		return ErrUnauthenticated
	}
	return nil
}

// FastTrackRequest has no fields: inbox records are not part of this slice.
type FastTrackRequest struct{}

// ListFastTrackRequests lists the authenticated tenant's inbox, empty for now.
type ListFastTrackRequests struct {
	Sessions *GetSession
}

// Execute authenticates before returning the empty inbox.
func (u *ListFastTrackRequests) Execute(ctx context.Context, token string) ([]FastTrackRequest, error) {
	if _, err := u.Sessions.Active(ctx, token); err != nil {
		return nil, err
	}
	return []FastTrackRequest{}, nil
}
