package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// LoginInput is the unvalidated login request.
type LoginInput struct{ TenantSlug, Email, Password string }

// Credentials identify one account and its password verifier.
type Credentials struct{ TenantID, UserID, PasswordHash string }

// LoginStore looks up credentials and issues sessions. FindCredentials returns
// ErrInvalidCredentials when no account matches exactly. IssueSession returns it
// when the verified credentials are no longer current, checked atomically with
// the insert.
type LoginStore interface {
	FindCredentials(ctx context.Context, tenantSlug, email string) (Credentials, error)
	IssueSession(ctx context.Context, verified Credentials, tokenDigest []byte, expiresAt time.Time) (Account, error)
}

// PasswordVerifier hashes (for the dummy verifier) and checks passwords.
type PasswordVerifier interface {
	PasswordHasher
	Verify(ctx context.Context, hash, password string) (bool, error)
}

// Login authenticates within one tenant.
type Login struct {
	accounts  LoginStore
	passwords PasswordVerifier
	tokens    TokenGenerator
	now       func() time.Time
	dummyHash string
}

// NewLogin prepares the dummy verifier used when no account matches.
func NewLogin(ctx context.Context, accounts LoginStore, passwords PasswordVerifier, tokens TokenGenerator, now func() time.Time) (*Login, error) {
	secret, _, err := tokens.NewToken()
	if err != nil {
		return nil, err
	}
	dummy, err := passwords.Hash(ctx, secret)
	if err != nil {
		return nil, err
	}
	return &Login{accounts: accounts, passwords: passwords, tokens: tokens, now: now, dummyHash: dummy}, nil
}

// Execute does equal password work whether or not the account exists, and
// reports every mismatch as ErrInvalidCredentials. Other sessions stay valid.
func (u *Login) Execute(ctx context.Context, in LoginInput) (Authentication, error) {
	v := validator{}
	v.slug("tenantSlug", in.TenantSlug)
	email := v.email("email", in.Email)
	v.password("password", in.Password)
	if err := v.err(); err != nil {
		return Authentication{}, err
	}
	credentials, err := u.accounts.FindCredentials(ctx, in.TenantSlug, email)
	found := err == nil
	if errors.Is(err, ErrInvalidCredentials) {
		credentials.PasswordHash = u.dummyHash
	} else if err != nil {
		return Authentication{}, fmt.Errorf("find credentials: %w", err)
	}
	matches, err := u.passwords.Verify(ctx, credentials.PasswordHash, in.Password)
	if err != nil {
		return Authentication{}, fmt.Errorf("verify password: %w", err)
	}
	if !found || !matches {
		return Authentication{}, ErrInvalidCredentials
	}
	token, digest, err := u.tokens.NewToken()
	if err != nil {
		return Authentication{}, fmt.Errorf("generate token: %w", err)
	}
	expiresAt := expiry(u.now)
	account, err := u.accounts.IssueSession(ctx, credentials, digest, expiresAt)
	if err != nil {
		return Authentication{}, fmt.Errorf("issue session: %w", err)
	}
	return Authentication{Token: token, Session: Session{Account: account, ExpiresAt: expiresAt}}, nil
}
