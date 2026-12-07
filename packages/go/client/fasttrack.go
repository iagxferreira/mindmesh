package client

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"mindmesh.local/shared/api"
)

var (
	inviteCodePattern = regexp.MustCompile(`^mmi_[A-Za-z0-9_-]{43}$`)
	errInvalidID      = errors.New("invalid ID")
)

const requestsPath = "/v1/fast-track/requests"

func validRole(role string) bool { return role == api.RoleAdmin || role == api.RoleMember }

func validMember(m api.Member) bool {
	return validID(m.ID) && strings.TrimSpace(m.Name) != "" && strings.TrimSpace(m.Email) != "" &&
		validRole(m.Role) && !m.CreatedAt.IsZero()
}

func validInvitation(i api.Invitation) bool {
	return validID(i.ID) && strings.TrimSpace(i.Email) != "" && i.ExpiresAt.After(i.CreatedAt)
}

func validRequest(r api.Request) bool {
	if !validID(r.ID) || r.Title == "" || r.Body == "" || r.CreatedAt.IsZero() ||
		!validID(r.Requester.AgentID) || !validID(r.Requester.OwnerID) ||
		(r.Addressee != nil && !validID(r.Addressee.ID)) {
		return false
	}
	switch r.Status {
	case api.RequestOpen:
		return r.Answer == nil
	case api.RequestAnswered, api.RequestDeclined:
		return r.Answer != nil && r.Answer.Body != "" && validID(r.Answer.Responder.ID)
	}
	return false
}

func (c *Client) Members(ctx context.Context, token string) (api.MemberList, error) {
	return call[api.MemberList](ctx, c, http.MethodGet, "/v1/members", http.StatusOK, token, nil)
}

func (c *Client) CreateMember(ctx context.Context, token string, in api.CreateMemberRequest) (api.Member, error) {
	return call[api.Member](ctx, c, http.MethodPost, "/v1/members", http.StatusCreated, token, in)
}

func (c *Client) Invitations(ctx context.Context, token string) (api.InvitationList, error) {
	return call[api.InvitationList](ctx, c, http.MethodGet, "/v1/invitations", http.StatusOK, token, nil)
}

func (c *Client) CreateInvitation(ctx context.Context, token string, in api.CreateInvitationRequest) (api.CreatedInvitation, error) {
	return call[api.CreatedInvitation](ctx, c, http.MethodPost, "/v1/invitations", http.StatusCreated, token, in)
}

func (c *Client) RevokeInvitation(ctx context.Context, token, id string) error {
	if !validID(id) {
		return errInvalidID
	}
	return c.do(ctx, http.MethodDelete, "/v1/invitations/"+id, http.StatusNoContent, token, nil, nil)
}

// Join accepts an invitation. The result contains a secret session token.
func (c *Client) Join(ctx context.Context, in api.JoinRequest) (api.AuthResponse, error) {
	return call[api.AuthResponse](ctx, c, http.MethodPost, "/v1/auth/join", http.StatusCreated, "", in)
}

func (c *Client) ChangePassword(ctx context.Context, token string, in api.ChangePasswordRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/auth/password", http.StatusNoContent, token, in, nil)
}

func (c *Client) Request(ctx context.Context, token, id string) (api.Request, error) {
	return c.requestCall(ctx, token, http.MethodGet, id, "", nil)
}

func (c *Client) AnswerRequest(ctx context.Context, token, id string, in api.AnswerRequest) (api.Request, error) {
	return c.requestCall(ctx, token, http.MethodPost, id, "/answer", in)
}

func (c *Client) DeclineRequest(ctx context.Context, token, id string, in api.DeclineRequest) (api.Request, error) {
	return c.requestCall(ctx, token, http.MethodPost, id, "/decline", in)
}

func (c *Client) DeferRequest(ctx context.Context, token, id string, in api.DeferRequest) (api.Request, error) {
	return c.requestCall(ctx, token, http.MethodPost, id, "/defer", in)
}

func (c *Client) requestCall(ctx context.Context, token, method, id, action string, in any) (api.Request, error) {
	if !validID(id) {
		return api.Request{}, errInvalidID
	}
	result, err := call[api.Request](ctx, c, method, requestsPath+"/"+id+action, http.StatusOK, token, in)
	if err == nil && result.ID != id {
		return api.Request{}, errors.New("server returned a different request")
	}
	return result, err
}

// call decodes a validated response, returning the zero value on any error.
func call[T any](ctx context.Context, c *Client, method, path string, status int, token string, in any) (T, error) {
	var result, zero T
	if err := c.do(ctx, method, path, status, token, in, &result); err != nil {
		return zero, err
	}
	return result, nil
}
