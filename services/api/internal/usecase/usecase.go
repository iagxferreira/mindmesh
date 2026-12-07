// Package usecase holds application policy and orchestration. It knows nothing
// about HTTP or the database driver; adapters implement the ports declared here.
package usecase

import (
	"context"
	"errors"
	"time"
)

// SessionTTL is the fixed session lifetime; there is no sliding refresh.
const SessionTTL = 24 * time.Hour

// Tenant is safe tenant metadata.
type Tenant struct{ ID, Name, Slug string }

// User is safe user metadata.
type User struct{ ID, TenantID, Name, Email, Role string }

// Account is a user together with the tenant that owns it.
type Account struct {
	User               User
	Tenant             Tenant
	MustChangePassword bool
}

// Session is an authenticated account with its expiry.
type Session struct {
	Account
	ExpiresAt time.Time
}

// Authentication is a newly issued session. Token is secret.
type Authentication struct {
	Session
	Token string
}

var (
	ErrRegistrationDisabled = errors.New("registration is disabled")
	ErrSlugTaken            = errors.New("tenant slug is taken")
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrUnauthenticated      = errors.New("unauthenticated")
)

// ValidationError maps input field names to messages that never echo values.
type ValidationError struct{ Fields map[string]string }

func (*ValidationError) Error() string { return "invalid input" }

// RateLimitedError reports when a throttled caller may try again.
type RateLimitedError struct{ Wait time.Duration }

func (*RateLimitedError) Error() string { return "rate limited" }

// PasswordHasher derives password verifiers.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
}

// TokenGenerator creates an opaque token and the digest that may be stored.
type TokenGenerator interface {
	NewToken() (token string, digest []byte, err error)
}

func expiry(now func() time.Time) time.Time {
	return now().UTC().Add(SessionTTL).Truncate(time.Second)
}
