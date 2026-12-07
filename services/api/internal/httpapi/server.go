// Package httpapi is the thin HTTP transport: it parses requests, calls use
// cases, and maps results to the frozen wire contract.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

const requestTimeout = 10 * time.Second

// Config wires the use cases into the transport.
type Config struct {
	Register *usecase.RegisterTenant
	Login    *usecase.Login
	Session  *usecase.GetSession
	Logout   *usecase.Logout
	Inbox    *usecase.ListFastTrackRequests
	Agents   Agents
	// AuthenticateAgent and WhoAmI serve /mcp.
	AuthenticateAgent *usecase.AuthenticateAgent
	WhoAmI            *usecase.WhoAmI
	Ready             func(context.Context) error
	// Limits are attempts per client address per minute.
	RegisterLimit int
	LoginLimit    int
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
	mux.Handle("POST /v1/auth/login", s.limit(newLimiter(config.LoginLimit, config.Now), s.login))
	mux.HandleFunc("GET /v1/auth/session", s.session)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("GET /v1/fast-track/requests", s.inbox)
	s.agentRoutes(mux)
	mux.Handle("POST /mcp", s.mcpEndpoint())

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		r = r.WithContext(ctx)
		if unrouted(w, r, mux) {
			return
		}
		// Agent management authenticates before inspecting queries, bodies, or
		// IDs. Use cases still validate the session independently, so callers
		// outside HTTP cannot bypass authentication.
		if _, pattern := mux.Handler(r); strings.Contains(pattern, " /v1/agents") {
			if _, err := s.Session.Execute(r.Context(), bearer(r)); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", nil)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// unrouted replaces the mux's plain-text 404 and 405 with the JSON envelope.
func unrouted(w http.ResponseWriter, r *http.Request, mux *http.ServeMux) bool {
	handler, pattern := mux.Handler(r)
	if pattern != "" {
		return false
	}
	// Run the mux's own fallback to learn its status and allowed methods.
	probe := &statusProbe{header: http.Header{}}
	handler.ServeHTTP(probe, r)
	switch probe.status {
	case http.StatusNotFound:
		writeError(w, probe.status, api.CodeNotFound, "Not found.", nil)
	case http.StatusMethodNotAllowed:
		w.Header().Set("Allow", probe.header.Get("Allow"))
		writeError(w, probe.status, api.CodeMethodNotAllowed, "Method not allowed.", nil)
	default:
		return false // for example a path-cleaning redirect
	}
	return true
}

// statusProbe records a response's status and headers and discards its body.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header         { return p.header }
func (p *statusProbe) WriteHeader(status int)      { p.status = status }
func (p *statusProbe) Write(b []byte) (int, error) { return len(b), nil }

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

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var in api.LoginRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.Login.Execute(r.Context(), usecase.LoginInput{TenantSlug: in.TenantSlug, Email: in.Email, Password: in.Password})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse(result))
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	session, err := s.Session.Execute(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse(session))
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	if err := s.Logout.Execute(r.Context(), token); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) inbox(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	items, err := s.Inbox.Execute(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The use case cannot yet return records; the wire list is always [].
	writeJSON(w, http.StatusOK, api.InboxResponse{Items: make([]json.RawMessage, len(items))})
}

// protected requires an empty body and returns the bearer token.
func protected(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !emptyBody(w, r) {
		return "", false
	}
	return bearer(r), true
}

// bearer requires exactly one bearer header. A malformed header yields an empty
// token, which the use cases reject.
func bearer(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	token, found := strings.CutPrefix(values[0], "Bearer ")
	if !found {
		return ""
	}
	return token
}

// fail maps use case errors to stable codes. Unknown errors are never exposed.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *usecase.ValidationError
	var limited *usecase.RateLimitedError
	switch {
	case errors.As(err, &limited):
		writeRateLimited(w, limited.Wait)
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", invalid.Fields)
	case errors.Is(err, usecase.ErrRegistrationDisabled):
		writeError(w, http.StatusForbidden, api.CodeRegistrationDisabled, "Registration is disabled on this server.", nil)
	case errors.Is(err, usecase.ErrSlugTaken):
		writeError(w, http.StatusConflict, api.CodeTenantSlugTaken, "Workspace slug is already in use.",
			map[string]string{"tenantSlug": "Choose a different slug."})
	case errors.Is(err, usecase.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, api.CodeInvalidCredentials, "Workspace, email, or password is incorrect.", nil)
	case errors.Is(err, usecase.ErrUnauthenticated):
		writeError(w, http.StatusUnauthorized, api.CodeUnauthenticated, "Sign in to continue.", nil)
	case errors.Is(err, usecase.ErrNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "Not found.", nil)
	case errors.Is(err, usecase.ErrAgentLimit):
		writeError(w, http.StatusConflict, api.CodeAgentLimitReached, "Agent limit reached. Revoke an agent first.", nil)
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
