package main

import (
	"errors"
	"strings"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

// TeamResult is the administrator's view of people and pending invitations.
type TeamResult struct {
	Problem     *Problem         `json:"problem,omitempty"`
	Members     []api.Member     `json:"members,omitempty"`
	Invitations []api.Invitation `json:"invitations,omitempty"`
}

// InviteResult carries an invite code: the one secret React may display, once.
// It is never retained by the bridge or logged.
type InviteResult struct {
	Problem *Problem `json:"problem,omitempty"`
	Email   string   `json:"email,omitempty"`
	ID      string   `json:"id,omitempty"`
	Code    string   `json:"code,omitempty"`
}

// Join accepts an invitation and establishes a session like sign-in does.
func (a *App) Join(input api.JoinRequest) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clearSession()
	if a.client == nil {
		return failure("SERVER_REQUIRED", "Connect to a server before joining a workspace.")
	}
	input.Code = strings.TrimSpace(input.Code)
	auth, err := a.client.Join(a.ctx, input)
	var problem *client.APIError
	if errors.As(err, &problem) {
		return safeFailure(err)
	}
	if err != nil {
		return failure("UNAVAILABLE", "Cannot confirm that you joined. Try signing in with your invited email before using the code again.")
	}
	result := a.establish(auth)
	if result.Problem != nil {
		result.Problem.Message = "Your account may have been created, but its session could not be verified. Try signing in."
	}
	return result
}

// ChangePassword keeps this session; the server revokes the user's others.
func (a *App) ChangePassword(input api.ChangePasswordRequest) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return expired()
	}
	if err := a.client.ChangePassword(a.ctx, a.token, input); err != nil {
		return a.protectedFailure(err)
	}
	result := a.refresh()
	if result.Problem != nil && result.Problem.Code != api.CodeUnauthenticated {
		result.Problem.Message = "Your password was changed, but the workspace could not be loaded. Sign out and sign in with the new password."
	}
	return result
}

func (a *App) Team() TeamResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return TeamResult{Problem: expired().Problem}
	}
	members, err := a.client.Members(a.ctx, a.token)
	if err != nil {
		return TeamResult{Problem: a.protectedFailure(err).Problem}
	}
	invitations, err := a.client.Invitations(a.ctx, a.token)
	if err != nil {
		return TeamResult{Problem: a.protectedFailure(err).Problem}
	}
	return TeamResult{Members: members.Items, Invitations: invitations.Items}
}

func (a *App) CreateMember(input api.CreateMemberRequest) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return expired()
	}
	if _, err := a.client.CreateMember(a.ctx, a.token, input); err != nil {
		return a.protectedFailure(err)
	}
	return Result{}
}

func (a *App) CreateInvitation(input api.CreateInvitationRequest) InviteResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return InviteResult{Problem: expired().Problem}
	}
	created, err := a.client.CreateInvitation(a.ctx, a.token, input)
	if err != nil {
		return InviteResult{Problem: a.protectedFailure(err).Problem}
	}
	return InviteResult{ID: created.Invitation.ID, Email: created.Invitation.Email, Code: created.Code}
}

func (a *App) RevokeInvitation(id string) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return expired()
	}
	if err := a.client.RevokeInvitation(a.ctx, a.token, id); err != nil {
		return a.protectedFailure(err)
	}
	return Result{}
}
