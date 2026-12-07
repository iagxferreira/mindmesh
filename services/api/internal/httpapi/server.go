// Package httpapi is the thin HTTP transport: it parses requests, calls use
// cases, and maps results to the frozen wire contract.
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

const requestTimeout = 10 * time.Second

// Config wires the use cases into the transport.
type Config struct {
	Register *usecase.RegisterTenant
	Ready    func(context.Context) error
	// Limits are attempts per client address per minute.
	RegisterLimit int
	Now           func() time.Time
	Logger        *slog.Logger
}

type server struct{ Config }

// New returns the API handler.
func New(config Config) http.Handler {
	s := &server{config}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("POST /v1/auth/register", s.limit(newLimiter(config.RegisterLimit, config.Now), s.register))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		r = r.WithContext(ctx)
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", nil)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, api.HealthResponse{Status: "ok"})
}

func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Ready(ctx); err != nil {
		s.Logger.Warn("not ready", "error", err)
		writeError(w, http.StatusServiceUnavailable, api.CodeNotReady, "Service is not ready.", nil)
		return
	}
	writeJSON(w, http.StatusOK, api.HealthResponse{Status: "ok"})
}

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	var in api.RegisterRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.Register.Execute(r.Context(), usecase.RegisterInput{
		TenantName: in.TenantName, TenantSlug: in.TenantSlug, Name: in.Name, Email: in.Email, Password: in.Password,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, authResponse(result))
}

// fail maps use case errors to stable codes. Unknown errors are never exposed.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *usecase.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", invalid.Fields)
	case errors.Is(err, usecase.ErrRegistrationDisabled):
		writeError(w, http.StatusForbidden, api.CodeRegistrationDisabled, "Registration is disabled on this server.", nil)
	case errors.Is(err, usecase.ErrSlugTaken):
		writeError(w, http.StatusConflict, api.CodeTenantSlugTaken, "Workspace slug is already in use.",
			map[string]string{"tenantSlug": "Choose a different slug."})
	default:
		s.Logger.Error("request failed", "route", r.Pattern, "error", err)
		writeError(w, http.StatusInternalServerError, api.CodeInternalError, "Something went wrong. Try again.", nil)
	}
}

func sessionResponse(s usecase.Session) api.Session {
	return api.Session{
		User:      api.User{ID: s.User.ID, TenantID: s.User.TenantID, Name: s.User.Name, Email: s.User.Email, Role: s.User.Role},
		Tenant:    api.Tenant{ID: s.Tenant.ID, Name: s.Tenant.Name, Slug: s.Tenant.Slug},
		ExpiresAt: s.ExpiresAt.UTC(),
	}
}

func authResponse(a usecase.Authentication) api.AuthResponse {
	s := sessionResponse(a.Session)
	return api.AuthResponse{Token: a.Token, ExpiresAt: s.ExpiresAt, User: s.User, Tenant: s.Tenant}
}
