package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	RequestOpen     = "open"
	RequestAnswered = "answered"
	RequestDeclined = "declined"

	// MaxOpenRequests bounds one agent's unanswered questions.
	MaxOpenRequests = 20
	// InboxLimit bounds one listing.
	InboxLimit = 100

	maxTitle    = 200
	maxText     = 8000
	maxDeferral = 30 * 24 * time.Hour

	scopeAsk  = "requests:create"
	scopeRead = "requests:read"
)

var (
	ErrRequestNotOpen = errors.New("request is not open")
	ErrRequestLimit   = errors.New("too many open requests")
)

// MissingScopeError names the scope an agent lacks.
type MissingScopeError struct{ Scope string }

func (e *MissingScopeError) Error() string { return "missing scope " + e.Scope }

// Person identifies a member.
type Person struct{ ID, Name string }

// Answer is the outcome of a request; for a decline, Body is the reason.
type Answer struct {
	Body      string
	Responder Person
	CreatedAt time.Time
}

// Request is a question from an agent to people.
type Request struct {
	ID, Status, Title, Body string
	AgentID, AgentName      string
	Owner                   Person
	Addressee               *Person // nil addresses the whole workspace
	Answer                  *Answer
	DeferredUntil           *time.Time // the viewer's, while in the future
	CreatedAt               time.Time
}

// Viewer is a person looking at requests.
type Viewer struct {
	TenantID, UserID string
	Now              time.Time
}

// InboxStore enforces visibility and action permissions. Invisible requests are
// ErrNotFound; visible ones the viewer may not act on are ErrForbidden; closed
// ones are ErrRequestNotOpen.
type InboxStore interface {
	ListRequests(ctx context.Context, viewer Viewer, limit int) ([]Request, error)
	FindRequest(ctx context.Context, viewer Viewer, id string) (Request, error)
	// CloseRequest records the first answer or decline atomically.
	CloseRequest(ctx context.Context, viewer Viewer, id, status, body string) (Request, error)
	// DeferRequest sets or, with nil, clears the viewer's deferral.
	DeferRequest(ctx context.Context, viewer Viewer, id string, until *time.Time) (Request, error)
}

// ListFastTrackRequests lists what the session's user may see.
type ListFastTrackRequests struct {
	Sessions *GetSession
	Requests InboxStore
	Now      func() time.Time
}

// Execute returns open requests first, then newest.
func (u *ListFastTrackRequests) Execute(ctx context.Context, token string) ([]Request, error) {
	session, err := u.Sessions.Active(ctx, token)
	if err != nil {
		return nil, err
	}
	requests, err := u.Requests.ListRequests(ctx, viewer(session, u.Now), InboxLimit)
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	return requests, nil
}

func viewer(session Session, now func() time.Time) Viewer {
	return Viewer{TenantID: session.Tenant.ID, UserID: session.User.ID, Now: now().UTC()}
}

// RespondToRequest reads and acts on one request as a person.
type RespondToRequest struct {
	Sessions *GetSession
	Requests InboxStore
	Now      func() time.Time
}

func (u *RespondToRequest) open(ctx context.Context, token, id string) (Viewer, error) {
	session, err := u.Sessions.Active(ctx, token)
	if err != nil {
		return Viewer{}, err
	}
	if !idPattern.MatchString(id) {
		return Viewer{}, ErrNotFound
	}
	return viewer(session, u.Now), nil
}

// Get returns a visible request.
func (u *RespondToRequest) Get(ctx context.Context, token, id string) (Request, error) {
	v, err := u.open(ctx, token, id)
	if err != nil {
		return Request{}, err
	}
	return u.Requests.FindRequest(ctx, v, id)
}

// Answer closes the request with a reply.
func (u *RespondToRequest) Answer(ctx context.Context, token, id, body string) (Request, error) {
	return u.close(ctx, token, id, RequestAnswered, "body", body)
}

// Decline closes the request with a reason.
func (u *RespondToRequest) Decline(ctx context.Context, token, id, reason string) (Request, error) {
	return u.close(ctx, token, id, RequestDeclined, "reason", reason)
}

func (u *RespondToRequest) close(ctx context.Context, token, id, status, field, text string) (Request, error) {
	v, err := u.open(ctx, token, id)
	if err != nil {
		return Request{}, err
	}
	invalid := validator{}
	text = invalid.text(field, text, maxText)
	if err := invalid.err(); err != nil {
		return Request{}, err
	}
	return u.Requests.CloseRequest(ctx, v, id, status, text)
}

// Defer postpones the request for this viewer only.
func (u *RespondToRequest) Defer(ctx context.Context, token, id string, until *time.Time) (Request, error) {
	v, err := u.open(ctx, token, id)
	if err != nil {
		return Request{}, err
	}
	if until != nil && (!until.After(v.Now) || until.Sub(v.Now) > maxDeferral) {
		return Request{}, &ValidationError{Fields: map[string]string{"until": "Choose a time within the next 30 days."}}
	}
	return u.Requests.DeferRequest(ctx, v, id, until)
}

// text trims and bounds multi-line text.
func (v validator) text(field, value string, limit int) string {
	trimmed := strings.TrimSpace(value)
	length := utf8.RuneCountInString(trimmed)
	control := func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }
	if !utf8.ValidString(trimmed) || length < 1 || length > limit || strings.ContainsFunc(trimmed, control) {
		v[field] = fmt.Sprintf("Use 1–%d characters without control characters.", limit)
	}
	return trimmed
}

// Teammate is a member an agent can ask.
type Teammate struct {
	Name, Email string
	IsOwner     bool
}

// NewRequest is a validated question. An empty AddresseeEmail addresses everyone.
type NewRequest struct {
	Title, Body, AddresseeEmail string
	CreatedAt                   time.Time
}

// AgentRequestStore serves requests on behalf of one agent.
type AgentRequestStore interface {
	ListTeammates(ctx context.Context, agent AgentIdentity) ([]Teammate, error)
	// CreateRequest returns ErrRequestLimit at limit open requests, ErrNotFound for
	// an unknown addressee and ErrUnauthenticated for a revoked agent.
	CreateRequest(ctx context.Context, agent AgentIdentity, request NewRequest, limit int) (Request, error)
	// FindAgentRequest returns only requests this agent created.
	FindAgentRequest(ctx context.Context, agent AgentIdentity, id string) (Request, error)
}

// AgentRequests are the agent side of Fast Track, gated by scope.
type AgentRequests struct {
	Requests AgentRequestStore
	Now      func() time.Time
}

func requireScope(agent AgentIdentity, scope string) error {
	if !slices.Contains(agent.Scopes, scope) {
		return &MissingScopeError{Scope: scope}
	}
	return nil
}

// Teammates lists the workspace's people.
func (u *AgentRequests) Teammates(ctx context.Context, agent AgentIdentity) ([]Teammate, error) {
	if err := requireScope(agent, scopeAsk); err != nil {
		return nil, err
	}
	return u.Requests.ListTeammates(ctx, agent)
}

// Ask creates a request. to is a member email, or empty for the workspace.
func (u *AgentRequests) Ask(ctx context.Context, agent AgentIdentity, title, body, to string) (Request, error) {
	if err := requireScope(agent, scopeAsk); err != nil {
		return Request{}, err
	}
	v := validator{}
	in := NewRequest{Title: v.text("title", title, maxTitle), Body: v.text("body", body, maxText), CreatedAt: u.Now().UTC().Truncate(time.Microsecond)}
	if to != "" {
		in.AddresseeEmail = v.email("to", to)
	}
	if err := v.err(); err != nil {
		return Request{}, err
	}
	request, err := u.Requests.CreateRequest(ctx, agent, in, MaxOpenRequests)
	if errors.Is(err, ErrNotFound) {
		return Request{}, &ValidationError{Fields: map[string]string{"to": "No member of this workspace has that email."}}
	}
	return request, err
}

// Get returns one of the agent's own requests.
func (u *AgentRequests) Get(ctx context.Context, agent AgentIdentity, id string) (Request, error) {
	if err := requireScope(agent, scopeRead); err != nil {
		return Request{}, err
	}
	if !idPattern.MatchString(id) {
		return Request{}, ErrNotFound
	}
	return u.Requests.FindAgentRequest(ctx, agent, id)
}
