// Package wire maps domain values to shared transport types used by both the
// HTTP and MCP adapters.
package wire

import (
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	value := t.UTC()
	return &value
}

// Request maps a Fast Track request.
func Request(r usecase.Request) api.Request {
	out := api.Request{
		ID: r.ID, Kind: r.Kind, Status: r.Status, Title: r.Title, Body: r.Body,
		Approvals:     make([]api.Approval, len(r.Approvals)),
		Requester:     api.Requester{AgentID: r.AgentID, AgentName: r.AgentName, OwnerID: r.Owner.ID, OwnerName: r.Owner.Name},
		DeferredUntil: utc(r.DeferredUntil), CreatedAt: r.CreatedAt.UTC(),
	}
	for i, a := range r.Approvals {
		out.Approvals[i] = api.Approval{Step: a.Step, UserID: a.UserID, CreatedAt: a.CreatedAt.UTC()}
	}
	if r.Addressee != nil {
		out.Addressee = &api.Person{ID: r.Addressee.ID, Name: r.Addressee.Name}
	}
	if r.Answer != nil {
		out.Answer = &api.Answer{
			Body: r.Answer.Body, CreatedAt: r.Answer.CreatedAt.UTC(),
			Responder: api.Person{ID: r.Answer.Responder.ID, Name: r.Answer.Responder.Name},
		}
	}
	return out
}
