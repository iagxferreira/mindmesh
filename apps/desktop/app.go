package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

// sessionLease is the cancellable context for one signed-in session's
// background refreshes. Sign out cancels it before taking mu.
type sessionLease struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// App exposes actions, never the HTTP client or authentication secrets.
type App struct {
	mu        sync.Mutex
	ctx       context.Context
	client    *client.Client
	token     string
	expiresAt time.Time
	session   atomic.Pointer[sessionLease]

	userID      string
	notify      notifier // nil disables background polling
	pollEvery   time.Duration
	sendTimeout time.Duration
	notified    map[string]bool // user/request/status, kept until the app exits
}

type Problem struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type Result struct {
	Problem *Problem     `json:"problem,omitempty"`
	Session *api.Session `json:"session,omitempty"`
}

func NewApp() *App {
	return &App{ctx: context.Background(), pollEvery: pollInterval, sendTimeout: sendTimeout, notified: map[string]bool{}}
}
func (a *App) startup(ctx context.Context) { a.ctx = ctx }

func (a *App) SetServer(serverURL string) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.client = nil
	a.clearSession()
	c, err := client.New(serverURL)
	if err != nil {
		return Result{Problem: &Problem{Code: "SERVER_URL", Message: "Use an HTTPS server URL, or HTTP on localhost for development.", Fields: map[string]string{"serverURL": "Enter a server URL without credentials, query, or fragment."}}}
	}
	if err := c.Health(a.ctx); err != nil {
		return Result{Problem: &Problem{Code: "UNAVAILABLE", Message: "Cannot reach this server. Check the address and connection, then retry."}}
	}
	a.client = c
	return Result{}
}

func (a *App) Register(input api.RegisterRequest) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clearSession()
	if a.client == nil {
		return failure("SERVER_REQUIRED", "Connect to a server before creating a workspace.")
	}
	auth, err := a.client.Register(a.ctx, input)
	if err != nil {
		return safeFailure(err)
	}
	result := a.establish(auth)
	if result.Problem != nil && result.Problem.Code != api.CodeUnauthenticated {
		result.Problem.Message = "Your workspace may have been created, but its session could not be verified. Try signing in; do not automatically repeat registration."
	}
	return result
}

// establish does not commit a token until both protected endpoints validate.
func (a *App) establish(auth api.AuthResponse) Result {
	if strings.TrimSpace(auth.Token) == "" || !validSession(auth.Session()) {
		return failure("UNEXPECTED_RESPONSE", "The server returned an invalid session. Try signing in again.")
	}
	session, err := a.client.Session(a.ctx, auth.Token)
	if err != nil {
		return safeFailure(err)
	}
	if !validSession(session) || session != auth.Session() {
		return failure("UNEXPECTED_RESPONSE", "The server returned inconsistent session details. Try signing in again.")
	}
	if session.MustChangePassword {
		// The server blocks every other endpoint until the password changes.
		a.startSession(session.User.ID)
		a.token = auth.Token
		a.expiresAt = session.ExpiresAt
		return Result{Session: &session}
	}
	if _, err := a.client.Inbox(a.ctx, auth.Token); err != nil {
		return safeFailure(err)
	}
	a.startSession(session.User.ID)
	a.token = auth.Token
	a.expiresAt = session.ExpiresAt
	return Result{Session: &session}
}

func (a *App) Login(input api.LoginRequest) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clearSession()
	if a.client == nil {
		return failure("SERVER_REQUIRED", "Connect to a server before signing in.")
	}
	auth, err := a.client.Login(a.ctx, input)
	if err != nil {
		return safeFailure(err)
	}
	return a.establish(auth)
}

func (a *App) Session() Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refresh()
}

// refresh revalidates the session without loading anything else.
func (a *App) refresh() Result {
	if !a.signedIn() {
		return expired()
	}
	lease := a.session.Load()
	if lease == nil {
		return expired()
	}
	session, err := a.client.Session(lease.ctx, a.token)
	stale := lease.ctx.Err() != nil || a.session.Load() != lease
	if err != nil {
		if stale {
			return expired()
		}
		return a.protectedFailure(err)
	}
	if stale {
		// Signing out happened while the response was in flight. Never surface it.
		return expired()
	}
	if !validSession(session) {
		a.clearSession()
		return failure(api.CodeUnauthenticated, "Your session could not be verified. Sign in again.")
	}
	a.expiresAt = session.ExpiresAt
	return Result{Session: &session}
}

// startSession records the cancellable context used by automatic refreshes and
// starts background polling. The caller sets the token while still holding mu.
func (a *App) startSession(userID string) {
	a.cancelRefresh()
	ctx, cancel := context.WithCancel(a.ctx)
	lease := &sessionLease{ctx: ctx, cancel: cancel}
	a.userID = userID
	a.session.Store(lease)
	if a.notify != nil {
		go a.poll(lease, a.pollEvery)
	}
}

// cancelRefresh stops an in-flight refresh without waiting for the bridge lock
// it holds. Until a new session starts, later refreshes fail closed.
func (a *App) cancelRefresh() {
	if lease := a.session.Swap(nil); lease != nil {
		lease.cancel()
	}
}

func (a *App) Logout() Result {
	// Cancel before locking: a refresh holds mu while waiting for the server.
	a.cancelRefresh()
	a.mu.Lock()
	defer a.mu.Unlock()
	token := a.token
	a.clearSession() // Clear even if revocation times out or fails.
	if token == "" || a.client == nil {
		return Result{}
	}
	if err := a.client.Logout(a.ctx, token); err != nil {
		return failure("REVOCATION_UNCONFIRMED", "You are signed out on this device, but server revocation was not confirmed. The server session may remain valid until it expires.")
	}
	return Result{}
}

// signedIn drops an expired token before anything can use it.
func (a *App) signedIn() bool {
	if a.client != nil && a.token != "" && a.expiresAt.After(time.Now()) {
		return true
	}
	a.clearSession()
	return false
}

func expired() Result {
	return failure(api.CodeUnauthenticated, "Your session has expired or is no longer valid. Sign in again.")
}

func (a *App) clearSession() {
	a.cancelRefresh()
	a.token = ""
	a.expiresAt = time.Time{}
}

func (a *App) protectedFailure(err error) Result {
	result := safeFailure(err)
	var problem *client.APIError
	if !errors.As(err, &problem) {
		return failure("UNAVAILABLE", "Cannot reach the server. A change may or may not have been saved; check before retrying.")
	}
	// A wrong current password is also 401, but leaves the session valid.
	if problem.Detail.Code == api.CodeUnauthenticated || (problem.Status == 401 && problem.Detail.Code != api.CodeInvalidCredentials) {
		a.clearSession()
		return failure(api.CodeUnauthenticated, "Your session has expired or is no longer valid. Sign in again.")
	}
	return result
}

var canonicalID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var slug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validSession(s api.Session) bool {
	return canonicalID.MatchString(s.User.ID) && canonicalID.MatchString(s.Tenant.ID) &&
		s.User.TenantID == s.Tenant.ID && (s.User.Role == api.RoleAdmin || s.User.Role == api.RoleMember) &&
		strings.TrimSpace(s.User.Name) != "" && strings.TrimSpace(s.User.Email) != "" &&
		strings.TrimSpace(s.Tenant.Name) != "" && len(s.Tenant.Slug) >= 3 &&
		len(s.Tenant.Slug) <= 63 && slug.MatchString(s.Tenant.Slug) && s.ExpiresAt.After(time.Now())
}

func failure(code, message string) Result {
	return Result{Problem: &Problem{Code: code, Message: message}}
}

// Never send arbitrary transport/server error strings to the browser.
func safeFailure(err error) Result {
	var problem *client.APIError
	if errors.As(err, &problem) {
		messages := map[string]string{
			api.CodeValidationError:      "Check the highlighted fields and try again.",
			api.CodeTenantSlugTaken:      "This workspace slug is already in use. Choose another slug or sign in.",
			api.CodeRegistrationDisabled: "Workspace registration is disabled on this server. Ask your administrator for access.",
			api.CodeInvalidCredentials:   "Workspace, email, or password is incorrect.",
			api.CodeUnauthenticated:      "Your session has expired or is no longer valid. Sign in again.",
			api.CodeRateLimited:          "Too many attempts. Wait a little before trying again.",
			api.CodeInternalError:        "The server could not complete the request. Try again shortly.",
			api.CodeForbidden:            "You do not have permission to do that.",
			api.CodeNotFound:             "That item no longer exists, or you can no longer see it.",
			api.CodeEmailTaken:           "That email already belongs to a member of this workspace.",
			api.CodeInvalidInvitation:    "This invite code is not valid for that workspace. It may be used, expired, or revoked. Ask your administrator for a new one.",
			api.CodePasswordChange:       "Choose a new password to continue.",
			api.CodeRequestNotOpen:       "Someone already answered or declined this request.",
		}
		if message, ok := messages[problem.Detail.Code]; ok {
			result := failure(problem.Detail.Code, message)
			if problem.Detail.Code == api.CodeValidationError || problem.Detail.Code == api.CodeTenantSlugTaken {
				// Fixed field hints avoid reflecting a compromised server's values/secrets.
				hints := map[string]string{"tenantName": "Use 1–100 characters.", "tenantSlug": "Use 3–63 lowercase letters, digits, or single hyphens.", "name": "Use 1–100 characters.", "email": "Enter a valid email address.", "password": "Use at least 12 characters, and no more than 128.", "temporaryPassword": "Use at least 12 characters, and no more than 128.", "newPassword": "Use a different password of 12 to 128 characters.", "currentPassword": "Enter your current password.", "code": "Paste the whole invite code.", "body": "Use 1 to 8000 characters, without control characters.", "reason": "Use 1 to 8000 characters, without control characters.", "until": "Choose a time within 30 days."}
				result.Problem.Fields = map[string]string{}
				for field := range problem.Detail.Fields {
					if hint, ok := hints[field]; ok {
						result.Problem.Fields[field] = hint
					}
				}
			}
			return result
		}
		return failure("UNEXPECTED_RESPONSE", "The server returned an unexpected response. Check the server version and try again.")
	}
	return failure("UNAVAILABLE", "Cannot complete the request. Check your connection and server, then retry. If you were creating a workspace, it may already exist; try signing in first.")
}
