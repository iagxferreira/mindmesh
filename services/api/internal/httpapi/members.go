package httpapi

import (
	"net/http"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

func (s *server) listMembers(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	members, err := s.Members.List(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := api.MemberList{Items: make([]api.Member, len(members))}
	for i, member := range members {
		list.Items[i] = memberResponse(member)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) createMember(w http.ResponseWriter, r *http.Request) {
	var in api.CreateMemberRequest
	if !decode(w, r, &in) {
		return
	}
	member, err := s.Members.Create(r.Context(), bearer(r), usecase.CreateMemberInput{
		Name: in.Name, Email: in.Email, TemporaryPassword: in.TemporaryPassword,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, memberResponse(member))
}

func (s *server) listInvitations(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	invitations, err := s.Members.Invitations(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := api.InvitationList{Items: make([]api.Invitation, len(invitations))}
	for i, invitation := range invitations {
		list.Items[i] = invitationResponse(invitation)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) createInvitation(w http.ResponseWriter, r *http.Request) {
	var in api.CreateInvitationRequest
	if !decode(w, r, &in) {
		return
	}
	invitation, code, err := s.Members.Invite(r.Context(), bearer(r), in.Email)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, api.CreatedInvitation{Invitation: invitationResponse(invitation), Code: code})
}

func (s *server) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	if err := s.Members.Revoke(r.Context(), token, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) join(w http.ResponseWriter, r *http.Request) {
	var in api.JoinRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.Join.Execute(r.Context(), usecase.JoinInput{
		TenantSlug: in.TenantSlug, Code: in.Code, Name: in.Name, Password: in.Password,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, authResponse(result))
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	// Authenticate before parsing; the use case checks again.
	if _, err := s.Session.Execute(r.Context(), token); err != nil {
		s.fail(w, r, err)
		return
	}
	var in api.ChangePasswordRequest
	if !decode(w, r, &in) {
		return
	}
	if err := s.Password.Execute(r.Context(), token, in.CurrentPassword, in.NewPassword); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func memberResponse(m usecase.Member) api.Member {
	return api.Member{ID: m.ID, Name: m.Name, Email: m.Email, Role: m.Role, CreatedAt: m.CreatedAt.UTC()}
}

func invitationResponse(i usecase.Invitation) api.Invitation {
	return api.Invitation{ID: i.ID, Email: i.Email, CreatedAt: i.CreatedAt.UTC(), ExpiresAt: i.ExpiresAt.UTC()}
}
