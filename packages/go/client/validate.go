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
		// No request item schema exists in this first slice.
		valid = result.Items != nil && len(result.Items) == 0
	case *api.HealthResponse:
		valid = result.Status == "ok"
	}
	if !valid {
		return errors.New("server returned incomplete or invalid response metadata")
	}
	return nil
}

func validSession(session api.Session) bool {
	return validID(session.User.ID) && validID(session.Tenant.ID) &&
		session.User.TenantID == session.Tenant.ID &&
		session.User.Role == "admin" &&
		strings.TrimSpace(session.User.Name) != "" &&
		strings.TrimSpace(session.User.Email) != "" &&
		strings.TrimSpace(session.Tenant.Name) != "" &&
		len(session.Tenant.Slug) >= 3 && len(session.Tenant.Slug) <= 63 &&
		slugPattern.MatchString(session.Tenant.Slug) &&
		!session.ExpiresAt.IsZero() && session.ExpiresAt.After(time.Now())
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
