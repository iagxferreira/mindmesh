package usecase

import (
	"context"
	"fmt"
	"time"
)

// RegisterInput is the unvalidated registration request.
type RegisterInput struct{ TenantName, TenantSlug, Name, Email, Password string }

// NewTenant is the validated data persisted atomically at registration.
type NewTenant struct {
	TenantName, TenantSlug, UserName, Email, PasswordHash string
	TokenDigest                                           []byte
	ExpiresAt                                             time.Time
}

// TenantRegistrar creates tenant, admin, and session together or not at all.
// It returns ErrSlugTaken when the slug already exists.
type TenantRegistrar interface {
	RegisterTenant(ctx context.Context, tenant NewTenant) (Account, error)
}

// RegisterTenant creates a workspace with its admin and first session.
type RegisterTenant struct {
	Enabled   bool
	Tenants   TenantRegistrar
	Passwords PasswordHasher
	Tokens    TokenGenerator
	Now       func() time.Time
}

// Execute validates, hashes, and registers.
func (u *RegisterTenant) Execute(ctx context.Context, in RegisterInput) (Authentication, error) {
	if !u.Enabled {
		return Authentication{}, ErrRegistrationDisabled
	}
	v := validator{}
	tenantName := v.name("tenantName", in.TenantName)
	v.slug("tenantSlug", in.TenantSlug)
	name := v.name("name", in.Name)
	email := v.email("email", in.Email)
	v.password("password", in.Password)
	if err := v.err(); err != nil {
		return Authentication{}, err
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
	account, err := u.Tenants.RegisterTenant(ctx, NewTenant{
		TenantName: tenantName, TenantSlug: in.TenantSlug, UserName: name, Email: email,
		PasswordHash: hash, TokenDigest: digest, ExpiresAt: expiresAt,
	})
	if err != nil {
		return Authentication{}, fmt.Errorf("register tenant: %w", err)
	}
	return Authentication{Token: token, Session: Session{Account: account, ExpiresAt: expiresAt}}, nil
}
