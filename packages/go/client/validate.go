package client

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"mindmesh.local/shared/api"
)

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

func validateResponse(output any) error {
	valid := false
	switch result := output.(type) {
	case *api.AuthResponse:
		valid = validSession(result.Session()) && validToken(result.Token)
	case *api.Session:
		valid = validSession(*result)
	case *api.InboxResponse:
		valid = result.Items != nil
		for _, item := range result.Items {
			valid = valid && validRequest(item)
		}
	case *api.Request:
		valid = validRequest(*result)
	case *api.Member:
		valid = validMember(*result)
	case *api.MemberList:
		valid = result.Items != nil
		for _, item := range result.Items {
			valid = valid && validMember(item)
		}
	case *api.InvitationList:
		valid = result.Items != nil
		for _, item := range result.Items {
			valid = valid && validInvitation(item)
		}
	case *api.CreatedInvitation:
		valid = validInvitation(result.Invitation) && inviteCodePattern.MatchString(result.Code)
	case *api.HealthResponse:
		valid = result.Status == "ok"
	case *api.AgentCredential:
		valid = validAgent(result.Agent) && agentTokenPattern.MatchString(result.Token)
	case *api.AgentList:
		valid = result.Items != nil
		for _, agent := range result.Items {
			valid = valid && validAgent(agent)
		}
	}
	if !valid {
		return errors.New("server returned incomplete or invalid response metadata")
	}
	return nil
}

func validSession(session api.Session) bool {
	return validID(session.User.ID) && validID(session.Tenant.ID) &&
		session.User.TenantID == session.Tenant.ID &&
		validRole(session.User.Role) &&
		strings.TrimSpace(session.User.Name) != "" &&
		strings.TrimSpace(session.User.Email) != "" &&
		strings.TrimSpace(session.Tenant.Name) != "" &&
		len(session.Tenant.Slug) >= 3 && len(session.Tenant.Slug) <= 63 &&
		slugPattern.MatchString(session.Tenant.Slug) &&
		!session.ExpiresAt.IsZero() && session.ExpiresAt.After(time.Now())
}

var agentTokenPattern = regexp.MustCompile(`^mma_[A-Za-z0-9_-]{43}$`)

func validAgent(agent api.Agent) bool {
	if !validID(agent.ID) || !validID(agent.TenantID) || !validID(agent.OwnerID) ||
		strings.TrimSpace(agent.Name) == "" || agent.CreatedAt.IsZero() ||
		!agent.ExpiresAt.After(agent.CreatedAt) || len(agent.Scopes) == 0 {
		return false
	}
	known := map[string]bool{}
	for _, scope := range api.AgentScopes {
		known[scope] = true
	}
	for i, scope := range agent.Scopes {
		if !known[scope] || (i > 0 && agent.Scopes[i-1] >= scope) {
			return false // unknown, duplicate, or unsorted
		}
	}
	return true
}

func validID(id string) bool {
	return id != "00000000-0000-0000-0000-000000000000" && uuidPattern.MatchString(id)
}

func validToken(token string) bool {
	if token == "" {
		return false
	}
	for _, character := range token {
		if character < '!' || character > '~' {
			return false
		}
	}
	return true
}
