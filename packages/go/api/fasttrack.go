package api

import "time"

// See docs/contracts/fast-track-v1.md and fast-track-v2.md.

const (
	RoleAdmin  = "admin"
	RoleMember = "member"

	RequestKindPerson = "person"
	RequestKindAgent  = "agent"

	RequestAwaitingSend       = "awaiting_send"
	RequestAwaitingReceipt    = "awaiting_receipt"
	RequestAwaitingReply      = "awaiting_reply"
	RequestAwaitingAcceptance = "awaiting_acceptance"

	RequestOpen     = "open"
	RequestAnswered = "answered"
	RequestDeclined = "declined"

	InviteCodePrefix = "mmi_"
)

type Member struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

type MemberList struct {
	Items []Member `json:"items"`
}

type CreateMemberRequest struct {
	Name              string `json:"name"`
	Email             string `json:"email"`
	TemporaryPassword string `json:"temporaryPassword"`
}

type Invitation struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type InvitationList struct {
	Items []Invitation `json:"items"`
}

type CreateInvitationRequest struct {
	Email string `json:"email"`
}

// CreatedInvitation contains a secret code that is shown once.
type CreatedInvitation struct {
	Invitation Invitation `json:"invitation"`
	Code       string     `json:"code"`
}

type JoinRequest struct {
	TenantSlug string `json:"tenantSlug"`
	Code       string `json:"code"`
	Name       string `json:"name"`
	Password   string `json:"password"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Requester struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName"`
}

type Answer struct {
	Body      string    `json:"body"`
	Responder Person    `json:"responder"`
	CreatedAt time.Time `json:"createdAt"`
}

// Approval records a person approving one agent-request step. Step is the
// awaiting_* status that was approved.
type Approval struct {
	Step      string    `json:"step"`
	UserID    string    `json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

type Request struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Status        string     `json:"status"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	Requester     Requester  `json:"requester"`
	Addressee     *Person    `json:"addressee"`
	Answer        *Answer    `json:"answer"`
	Approvals     []Approval `json:"approvals"`
	DeferredUntil *time.Time `json:"deferredUntil"`
	CreatedAt     time.Time  `json:"createdAt"`
}

type AnswerRequest struct {
	Body string `json:"body"`
}

type DeclineRequest struct {
	Reason string `json:"reason"`
}

type DeferRequest struct {
	Until *time.Time `json:"until"`
}

// ApproveRequest approves the step named by ExpectedStatus. Body may replace
// the draft only when approving awaiting_reply.
type ApproveRequest struct {
	ExpectedStatus string `json:"expectedStatus"`
	Body           string `json:"body,omitempty"`
}

// MCP tool payloads.

type Teammate struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	IsOwner bool   `json:"isOwner"`
}

type TeammateList struct {
	Teammates []Teammate `json:"teammates"`
}

type AskTeammateInput struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	To    string `json:"to,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type GetRequestInput struct {
	ID string `json:"id"`
}

type RequestResult struct {
	Request Request `json:"request"`
}

// CheckInboxInput is the empty input of the check_inbox tool.
type CheckInboxInput struct{}

// CheckInboxResult is the check_inbox output: open incoming agent requests and
// this agent's recently finished requests, newest first.
type CheckInboxResult struct {
	Incoming []Request `json:"incoming"`
	Replies  []Request `json:"replies"`
}

type ReplyRequestInput struct {
	ID   string `json:"id"`
	Body string `json:"body"`
}
