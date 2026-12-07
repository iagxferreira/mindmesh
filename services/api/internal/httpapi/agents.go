package httpapi

import (
	"net/http"
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

// Agents are the session-authenticated agent management use cases.
type Agents struct {
	Create *usecase.CreateAgent
	List   *usecase.ListAgents
	Rotate *usecase.RotateAgentCredential
	Revoke *usecase.RevokeAgent
}

func (s *server) agentRoutes(private func(string, access, http.HandlerFunc)) {
	private("POST /v1/agents", forMembers, s.createAgent)
	private("GET /v1/agents", forMembers, s.listAgents)
	private("POST /v1/agents/{id}/credential", forMembers, s.rotateAgent)
	private("DELETE /v1/agents/{id}", forMembers, s.revokeAgent)
}

func (s *server) createAgent(w http.ResponseWriter, r *http.Request) {
	var in api.CreateAgentRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.Agents.Create.Execute(r.Context(), bearer(r), usecase.CreateAgentInput{Name: in.Name, Scopes: in.Scopes})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, credentialResponse(result))
}

func (s *server) listAgents(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	agents, err := s.Agents.List.Execute(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := api.AgentList{Items: make([]api.Agent, len(agents))}
	for i, agent := range agents {
		list.Items[i] = agentResponse(agent)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) rotateAgent(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	result, err := s.Agents.Rotate.Execute(r.Context(), token, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, credentialResponse(result))
}

func (s *server) revokeAgent(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	if err := s.Agents.Revoke.Execute(r.Context(), token, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func agentResponse(a usecase.Agent) api.Agent {
	var lastUsed *time.Time
	if a.LastUsedAt != nil {
		utc := a.LastUsedAt.UTC()
		lastUsed = &utc
	}
	return api.Agent{
		ID: a.ID, TenantID: a.TenantID, OwnerID: a.OwnerID, Name: a.Name, Scopes: a.Scopes,
		CreatedAt: a.CreatedAt.UTC(), ExpiresAt: a.ExpiresAt.UTC(), LastUsedAt: lastUsed,
	}
}

func credentialResponse(c usecase.AgentCredential) api.AgentCredential {
	return api.AgentCredential{Agent: agentResponse(c.Agent), Token: c.Token}
}
