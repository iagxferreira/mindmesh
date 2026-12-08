package usecase

import (
	"context"
	"fmt"
	"time"
)

// JoinInput is the unvalidated public request to accept an invitation.
type JoinInput struct{ TenantSlug, Code, Name, Password string }

// Acceptance is the validated data of a join.
type Acceptance struct {
	TenantSlug, Name, PasswordHash string
	CodeDigest, TokenDigest        []byte
	ExpiresAt                      time.Time
}

// InvitationAcceptor consumes an invitation and creates the member and session
// atomically. It returns ErrInvalidInvitation when nothing usable matches.
type InvitationAcceptor interface {
	AcceptInvitation(ctx context.Context, acceptance Acceptance) (Account, error)
}

// Join turns an invite code into an account.
type Join struct {
	Invitations InvitationAcceptor
	Codes       TokenDigester
	Passwords   PasswordHasher
	Tokens      TokenGenerator
	Now         func() time.Time
}

// Execute validates and accepts.
func (u *Join) Execute(ctx context.Context, in JoinInput) (Authentication, error) {
	v := validator{}
	v.slug("tenantSlug", in.TenantSlug)
	name := v.name("name", in.Name)
	v.password("password", in.Password)
	if err := v.err(); err != nil {
		return Authentication{}, err
	}
	code, ok := u.Codes.Digest(in.Code)
	if !ok {
		return Authentication{}, ErrInvalidInvitation
	}
	hash, err := u.Passwords.Hash(ctx, in.Password)
	if err != nil {
		return Authentication{}, fmt.Errorf("hash password: %w", err)
	}
	token, digest, err := u.Tokens.NewToken()
	if err != nil {
		return Authentication{}, fmt.Errorf("generate token: %w", err)
	}
	expiresAt := expiry(u.Now)
	account, err := u.Invitations.AcceptInvitation(ctx, Acceptance{
		TenantSlug: in.TenantSlug, Name: name, PasswordHash: hash, CodeDigest: code, TokenDigest: digest, ExpiresAt: expiresAt,
	})
	if err != nil {
		return Authentication{}, fmt.Errorf("accept invitation: %w", err)
	}
	return Authentication{Token: token, Session: Session{Account: account, ExpiresAt: expiresAt}}, nil
}
