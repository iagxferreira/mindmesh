package main

import (
	"errors"
	"strings"
	"time"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

// InboxResult carries agent-written text. The UI must render it as plain text.
type InboxResult struct {
	Problem  *Problem      `json:"problem,omitempty"`
	Session  *api.Session  `json:"session,omitempty"`
	Requests []api.Request `json:"requests"`
}

type RequestResult struct {
	Problem *Problem     `json:"problem,omitempty"`
	Request *api.Request `json:"request,omitempty"`
}

// Inbox revalidates the session, then lists the requests visible to this user.
func (a *App) Inbox() InboxResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.refresh()
	if current.Problem != nil || current.Session.MustChangePassword {
		return InboxResult{Problem: current.Problem, Session: current.Session}
	}
	lease := a.session.Load()
	if lease == nil {
		return InboxResult{Problem: expired().Problem}
	}
	inbox, err := a.client.Inbox(lease.ctx, a.token)
	if err != nil {
		if lease.ctx.Err() != nil || a.session.Load() != lease {
			return InboxResult{Problem: expired().Problem}
		}
		return InboxResult{Problem: a.protectedFailure(err).Problem}
	}
	if lease.ctx.Err() != nil || a.session.Load() != lease {
		return InboxResult{Problem: expired().Problem}
	}
	return InboxResult{Session: current.Session, Requests: inbox.Items}
}

func (a *App) Answer(id, body string) RequestResult {
	return a.onRequest(id, func() (api.Request, error) {
		return a.client.AnswerRequest(a.ctx, a.token, id, api.AnswerRequest{Body: body})
	})
}

func (a *App) Decline(id, reason string) RequestResult {
	return a.onRequest(id, func() (api.Request, error) {
		return a.client.DeclineRequest(a.ctx, a.token, id, api.DeclineRequest{Reason: reason})
	})
}

// Approve approves the step that was shown. body is the reply text for
// awaiting_reply and empty otherwise.
func (a *App) Approve(id, expectedStatus, body string) RequestResult {
	// A blank body is omitted on the wire, which would approve the unedited draft.
	if expectedStatus == api.RequestAwaitingReply && strings.TrimSpace(body) == "" {
		return RequestResult{Problem: failure(api.CodeValidationError, "Enter the reply you are approving.").Problem}
	}
	return a.onRequest(id, func() (api.Request, error) {
		return a.client.ApproveRequest(a.ctx, a.token, id, api.ApproveRequest{ExpectedStatus: expectedStatus, Body: body})
	})
}

// Defer hides the request until an RFC3339 time; an empty string clears it.
func (a *App) Defer(id, until string) RequestResult {
	input := api.DeferRequest{}
	if until != "" {
		at, err := time.Parse(time.RFC3339, until)
		if err != nil {
			return RequestResult{Problem: failure(api.CodeValidationError, "Choose a valid time.").Problem}
		}
		input.Until = &at
	}
	return a.onRequest(id, func() (api.Request, error) {
		return a.client.DeferRequest(a.ctx, a.token, id, input)
	})
}

func (a *App) onRequest(id string, action func() (api.Request, error)) RequestResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedIn() {
		return RequestResult{Problem: expired().Problem}
	}
	request, err := action()
	if err == nil {
		return RequestResult{Request: &request}
	}
	result := RequestResult{Problem: a.protectedFailure(err).Problem}
	var problem *client.APIError
	if errors.As(err, &problem) && problem.Detail.Code == api.CodeRequestNotOpen {
		// Show who won; failing to load it does not change the outcome.
		if latest, err := a.client.Request(a.ctx, a.token, id); err == nil {
			result.Request = &latest
			if latest.Status != api.RequestAnswered && latest.Status != api.RequestDeclined {
				result.Problem.Message = "This request changed since it was shown. Review it before continuing."
			}
		}
	}
	return result
}
