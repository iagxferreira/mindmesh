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
	// KindPerson is an agent asking people; KindAgent is an agent asking a
	// teammate's agent, with each person approving what crosses their side.
	KindPerson = "person"
	KindAgent  = "agent"

	RequestAwaitingSend       = "awaiting_send"
	RequestAwaitingReceipt    = "awaiting_receipt"
	RequestAwaitingReply      = "awaiting_reply"
	RequestAwaitingAcceptance = "awaiting_acceptance"

	RequestOpen     = "open"
	RequestAnswered = "answered"
	RequestDeclined = "declined"

	// MaxOpenRequests bounds one agent's unfinished requests.
	MaxOpenRequests = 20
	// InboxLimit bounds one listing.
	InboxLimit = 100
	// AgentInboxLimit bounds each list an agent receives; ReplyWindow is how long
	// its finished requests stay in it.
	AgentInboxLimit = 20
	ReplyWindow     = 7 * 24 * time.Hour

	maxTitle    = 200
	maxText     = 8000
	maxDeferral = 30 * 24 * time.Hour

	scopeAsk     = "requests:create"
	scopeRead    = "requests:read"
	scopeRespond = "requests:respond"
)

var (
	ErrRequestNotOpen = errors.New("request is not open")
	ErrRequestLimit   = errors.New("too many open requests")
	ErrOwnAddressee   = errors.New("agent requests cannot address the agent's owner")
)

// approvalTargets is the state each approved step leads to.
var approvalTargets = map[string]string{
	RequestAwaitingSend:       RequestAwaitingReceipt,
	RequestAwaitingReceipt:    RequestOpen,
	RequestAwaitingReply:      RequestAwaitingAcceptance,
	RequestAwaitingAcceptance: RequestAnswered,
}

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

// Approval records a person approving the awaiting step named by Step.
type Approval struct {
	Step, UserID string
	CreatedAt    time.Time
}

// ApprovalStep is one conditional transition. A non-nil Body replaces the reply
// being approved.
type ApprovalStep struct {
	From, To string
	Body     *string
}

// Request is a question from an agent.
type Request struct {
	ID, Kind, Status, Title, Body string
	AgentID, AgentName            string
	Owner                         Person
	Addressee                     *Person // nil addresses the whole workspace
	Answer                        *Answer // nil also when hidden from the viewer
	Approvals                     []Approval
	DeferredUntil                 *time.Time // the viewer's, while in the future
	CreatedAt                     time.Time
}

// Viewer is a person looking at requests.
type Viewer struct {
	TenantID, UserID string
	Now              time.Time
}

// InboxStore enforces visibility and action permissions. Invisible requests are
// ErrNotFound; visible ones the viewer may not act on are ErrForbidden; closed
// or no longer matching ones are ErrRequestNotOpen. Every transition is atomic
// and conditional on the current state.
type InboxStore interface {
	ListRequests(ctx context.Context, viewer Viewer, limit int) ([]Request, error)
	FindRequest(ctx context.Context, viewer Viewer, id string) (Request, error)
	// AnswerRequest records a person's reply to an open request. An agent request
	// then awaits the requester's acceptance; a person request is answered.
	AnswerRequest(ctx context.Context, viewer Viewer, id, body string) (Request, error)
	// DeclineRequest ends a request while the viewer is being waited on.
	DeclineRequest(ctx context.Context, viewer Viewer, id, reason string) (Request, error)
	// ApproveRequest applies step if the request is still in step.From and the
	// viewer is the person being waited on, and records the approval.
	ApproveRequest(ctx context.Context, viewer Viewer, id string, step ApprovalStep) (Request, error)
	// DeferRequest sets or, with nil, clears the viewer's deferral.
	DeferRequest(ctx context.Context, viewer Viewer, id string, until *time.Time) (Request, error)
}

// ListFastTrackRequests lists what the session's user may see.
type ListFastTrackRequests struct {
	Sessions *GetSession
	Requests InboxStore
	Now      func() time.Time
}

// Execute returns unfinished requests first, then newest.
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

// Answer replies to an open request.
func (u *RespondToRequest) Answer(ctx context.Context, token, id, body string) (Request, error) {
	return u.write(ctx, token, id, "body", body, u.Requests.AnswerRequest)
}

// Decline ends the request with a reason.
func (u *RespondToRequest) Decline(ctx context.Context, token, id, reason string) (Request, error) {
	return u.write(ctx, token, id, "reason", reason, u.Requests.DeclineRequest)
}

func (u *RespondToRequest) write(ctx context.Context, token, id, field, text string,
	store func(context.Context, Viewer, string, string) (Request, error),
) (Request, error) {
	v, err := u.open(ctx, token, id)
	if err != nil {
		return Request{}, err
	}
	invalid := validator{}
	text = invalid.text(field, text, maxText)
	if err := invalid.err(); err != nil {
		return Request{}, err
	}
	return store(ctx, v, id, text)
}

// Approve approves the step the caller was shown. body, allowed only for a reply,
// replaces the draft.
func (u *RespondToRequest) Approve(ctx context.Context, token, id, expectedStatus string, body *string) (Request, error) {
	v, err := u.open(ctx, token, id)
	if err != nil {
		return Request{}, err
	}
	invalid := validator{}
	step := ApprovalStep{From: expectedStatus, To: approvalTargets[expectedStatus]}
	if step.To == "" {
		invalid["expectedStatus"] = "Use the awaiting status being approved."
	}
	switch {
	case body == nil:
	case expectedStatus != RequestAwaitingReply:
		invalid["body"] = "Only a reply awaiting approval can be edited."
	default:
		text := invalid.text("body", *body, maxText)
		step.Body = &text
	}
	if err := invalid.err(); err != nil {
		return Request{}, err
	}
	return u.Requests.ApproveRequest(ctx, v, id, step)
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
	forbidden := func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) || invisible(r) }
	if !utf8.ValidString(trimmed) || length < 1 || length > limit || strings.ContainsFunc(trimmed, forbidden) {
		v[field] = fmt.Sprintf("Use 1–%d characters without control or invisible formatting characters.", limit)
	}
	return trimmed
}

// invisible reports characters that can hide or reorder text from the person
// approving it: tag characters, bidirectional controls and zero-width space.
func invisible(r rune) bool {
	return r >= 0xE0000 && r <= 0xE007F || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x200B
}

// Teammate is a member an agent can ask.
type Teammate struct {
	Name, Email string
	IsOwner     bool
}

// NewRequest is a validated question. An empty AddresseeEmail addresses everyone.
type NewRequest struct {
	Kind, Title, Body, AddresseeEmail string
	CreatedAt                         time.Time
}

// AgentInbox is what waits for an agent: open agent requests to its owner, and
// its own recently finished requests, both newest first.
type AgentInbox struct{ Incoming, Replies []Request }

// AgentRequestStore serves requests on behalf of one agent.
type AgentRequestStore interface {
	ListTeammates(ctx context.Context, agent AgentIdentity) ([]Teammate, error)
	// CreateRequest returns ErrRequestLimit at limit unfinished requests,
	// ErrNotFound for an unknown addressee, ErrOwnAddressee for an agent request
	// to the agent's owner and ErrUnauthenticated for a revoked agent.
	CreateRequest(ctx context.Context, agent AgentIdentity, request NewRequest, limit int) (Request, error)
	// FindAgentRequest returns only requests this agent created.
	FindAgentRequest(ctx context.Context, agent AgentIdentity, id string) (Request, error)
	// CheckInbox only reads.
	CheckInbox(ctx context.Context, agent AgentIdentity, repliesSince time.Time, limit int) (AgentInbox, error)
	// ReplyRequest drafts a reply to an open agent request addressed to the
	// agent's owner; the first reply wins. It returns ErrNotFound when the agent
	// may not see the request, ErrRequestNotOpen otherwise and ErrUnauthenticated
	// for a revoked agent.
	ReplyRequest(ctx context.Context, agent AgentIdentity, id, body string, now time.Time) (Request, error)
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

// Question is the unvalidated input of Ask. To is a member email, or empty for
// the workspace; Kind defaults to a person request.
type Question struct{ Title, Body, To, Kind string }

// Ask creates a request. An agent request waits for the owner's approval.
func (u *AgentRequests) Ask(ctx context.Context, agent AgentIdentity, question Question) (Request, error) {
	if err := requireScope(agent, scopeAsk); err != nil {
		return Request{}, err
	}
	v := validator{}
	in := NewRequest{
		Kind: question.Kind, Title: v.text("title", question.Title, maxTitle), Body: v.text("body", question.Body, maxText),
		CreatedAt: u.Now().UTC().Truncate(time.Microsecond),
	}
	switch in.Kind {
	case "":
		in.Kind = KindPerson
	case KindPerson, KindAgent:
	default:
		v["kind"] = "Use person or agent."
	}
	if question.To != "" {
		in.AddresseeEmail = v.email("to", question.To)
	} else if in.Kind == KindAgent {
		v["to"] = "An agent request needs a teammate's email."
	}
	if err := v.err(); err != nil {
		return Request{}, err
	}
	request, err := u.Requests.CreateRequest(ctx, agent, in, MaxOpenRequests)
	switch {
	case errors.Is(err, ErrNotFound):
		return Request{}, &ValidationError{Fields: map[string]string{"to": "No member of this workspace has that email."}}
	case errors.Is(err, ErrOwnAddressee):
		return Request{}, &ValidationError{Fields: map[string]string{"to": "Choose a teammate other than your owner."}}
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

// CheckInbox lists what waits for the agent.
func (u *AgentRequests) CheckInbox(ctx context.Context, agent AgentIdentity) (AgentInbox, error) {
	if err := requireScope(agent, scopeRead); err != nil {
		return AgentInbox{}, err
	}
	return u.Requests.CheckInbox(ctx, agent, u.Now().UTC().Add(-ReplyWindow), AgentInboxLimit)
}

// Reply drafts a reply, which the agent's owner must approve before it is sent.
// It returns the whole request, so it needs read as well as respond.
func (u *AgentRequests) Reply(ctx context.Context, agent AgentIdentity, id, body string) (Request, error) {
	for _, scope := range []string{scopeRespond, scopeRead} {
		if err := requireScope(agent, scope); err != nil {
			return Request{}, err
		}
	}
	if !idPattern.MatchString(id) {
		return Request{}, ErrNotFound
	}
	v := validator{}
	body = v.text("body", body, maxText)
	if err := v.err(); err != nil {
		return Request{}, err
	}
	return u.Requests.ReplyRequest(ctx, agent, id, body, u.Now().UTC().Truncate(time.Microsecond))
}
