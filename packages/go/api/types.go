// Package api defines transport types shared by the server and desktop bridge.
// AuthResponse contains a secret and must never be returned through Wails bindings.
package api

import (
	"encoding/json"
	"time"
)

type Tenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type User struct {
	ID       string `json:"id"`
	TenantID string `json:"tenantId"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
}

type RegisterRequest struct {
	TenantName string `json:"tenantName"`
	TenantSlug string `json:"tenantSlug"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

type LoginRequest struct {
	TenantSlug string `json:"tenantSlug"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

// Session is safe metadata; it intentionally has no token field.
type Session struct {
	User      User      `json:"user"`
	Tenant    Tenant    `json:"tenant"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type AuthResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	User      User      `json:"user"`
	Tenant    Tenant    `json:"tenant"`
}

func (a AuthResponse) Session() Session {
	return Session{User: a.User, Tenant: a.Tenant, ExpiresAt: a.ExpiresAt}
}

// InboxResponse is empty in the initial slice. Real request payloads are deferred.
// The desktop should expose a safe empty-state view rather than raw JSON bindings.
type InboxResponse struct {
	Items []json.RawMessage `json:"items"`
}

type ErrorDetail struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

type HealthResponse struct {
	Status string `json:"status"`
}

const (
	CodeValidationError      = "VALIDATION_ERROR"
	CodeInvalidCredentials   = "INVALID_CREDENTIALS"
	CodeUnauthenticated      = "UNAUTHENTICATED"
	CodeTenantSlugTaken      = "TENANT_SLUG_TAKEN"
	CodeRegistrationDisabled = "REGISTRATION_DISABLED"
	CodeRateLimited          = "RATE_LIMITED"
	CodeInternalError        = "INTERNAL_ERROR"
	CodeNotReady             = "NOT_READY"
	CodeNotFound             = "NOT_FOUND"
	CodeMethodNotAllowed     = "METHOD_NOT_ALLOWED"
	CodeAgentLimitReached    = "AGENT_LIMIT_REACHED"
)
