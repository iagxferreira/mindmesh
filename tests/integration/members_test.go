package acceptance

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

// TestLiveMembers covers fast-track-v1 part 1 against a real API and database:
// invitations, admin-only routes, and the forced password change.
func TestLiveMembers(t *testing.T) {
	agentEnvironment(t)
	_, admin, ctx := databases(t)
	h := live(t)
	owner := asAccount(register(t, h, uniqueSlug(), passwordA))
	foreign := asAccount(register(t, h, uniqueSlug(), passwordB))
	background := context.Background()

	t.Run("invitation-single-use-expiry-revocation", func(t *testing.T) {
		created, err := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: " Invitee@Example.com "})
		if err != nil {
			t.Fatal("invitation failed (details withheld)")
		}
		check(t, len(created.Code) == 47 && strings.HasPrefix(created.Code, "mmi_"), "invite code does not have the frozen shape")
		check(t, created.Invitation.Email == "invitee@example.com", "invitation email not normalized")
		check(t, created.Invitation.ExpiresAt.Sub(created.Invitation.CreatedAt) == 7*24*time.Hour, "invitation lifetime is not 7 days")
		status, _, data := h.request(t, "GET", "/v1/invitations", "", owner.token, nil)
		var list api.InvitationList
		strict(t, data, &list) // strict: no code or digest field may appear
		check(t, status == 200 && len(list.Items) == 1 && list.Items[0].ID == created.Invitation.ID, "pending invitation not listed")
		check(t, !strings.Contains(string(data), created.Code), "invitation list leaked the code")

		// Every unusable combination is the same 401 without detail.
		var reference string
		for _, attempt := range []struct{ slug, code string }{
			{foreign.auth.Tenant.Slug, created.Code}, {uniqueSlug(), created.Code},
			{owner.auth.Tenant.Slug, "mmi_" + strings.Repeat("A", 43)}, {owner.auth.Tenant.Slug, "not-a-code"},
			{owner.auth.Tenant.Slug, strings.TrimPrefix(created.Code, "mmi_")},
		} {
			status, hdr, data := joinStatus(t, h, attempt.slug, attempt.code, "QA Invitee")
			detail := errorBody(t, status, hdr, data, 401, "INVALID_INVITATION")
			if reference == "" {
				reference = encode(detail)
			}
			check(t, encode(detail) == reference, "invalid invitation responses differ")
		}
		status, _, data = joinStatus(t, h, owner.auth.Tenant.Slug, created.Code, "QA Invitee")
		var joined api.AuthResponse
		strict(t, data, &joined)
		check(t, status == 201 && joined.User.Email == "invitee@example.com" && joined.User.Role == api.RoleMember &&
			!joined.MustChangePassword && joined.Tenant.ID == owner.auth.Tenant.ID, "join did not create the invited member")
		status, hdr, data := joinStatus(t, h, owner.auth.Tenant.Slug, created.Code, "QA Invitee again")
		errorBody(t, status, hdr, data, 401, "INVALID_INVITATION")
		list, err = h.api.Invitations(background, owner.token)
		check(t, err == nil && len(list.Items) == 0, "accepted invitation still pending")
		_, err = h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "invitee@example.com"})
		expectAPIError(t, err, 409, "EMAIL_TAKEN")

		// A new invitation for the same email replaces the pending one.
		first, _ := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "replaced@example.com"})
		second, err := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "replaced@example.com"})
		if err != nil || first.Code == "" {
			t.Fatal("replacement invitations failed")
		}
		status, hdr, data = joinStatus(t, h, owner.auth.Tenant.Slug, first.Code, "QA Replaced")
		errorBody(t, status, hdr, data, 401, "INVALID_INVITATION")
		status, _, _ = joinStatus(t, h, owner.auth.Tenant.Slug, second.Code, "QA Replaced")
		check(t, status == 201, "replacement invitation unusable")

		// Revocation, then double revocation and foreign revocation are 404.
		revoked, _ := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "revoked@example.com"})
		check(t, h.api.RevokeInvitation(background, owner.token, revoked.Invitation.ID) == nil, "revocation failed")
		status, hdr, data = joinStatus(t, h, owner.auth.Tenant.Slug, revoked.Code, "QA Revoked")
		errorBody(t, status, hdr, data, 401, "INVALID_INVITATION")
		status, hdr, data = h.request(t, "DELETE", "/v1/invitations/"+revoked.Invitation.ID, "", owner.token, nil)
		errorBody(t, status, hdr, data, 404, api.CodeNotFound)
		foreignInvite, _ := h.api.CreateInvitation(background, foreign.token, api.CreateInvitationRequest{Email: "foreign@example.com"})
		status, hdr, data = h.request(t, "DELETE", "/v1/invitations/"+foreignInvite.Invitation.ID, "", owner.token, nil)
		errorBody(t, status, hdr, data, 404, api.CodeNotFound)
		list, _ = h.api.Invitations(background, foreign.token)
		check(t, len(list.Items) == 1, "foreign revocation affected the other tenant")

		// Expiry is enforced by the database function, not only by the listing.
		expiring, _ := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "expired@example.com"})
		tag, err := admin.Exec(ctx, `UPDATE app.invitations SET created_at=now()-interval '8 days', expires_at=now()-interval '1 second'
			WHERE id=$1 AND tenant_id=$2`, expiring.Invitation.ID, owner.auth.Tenant.ID)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatal("cannot expire exactly one invitation fixture")
		}
		status, hdr, data = joinStatus(t, h, owner.auth.Tenant.Slug, expiring.Code, "QA Expired")
		errorBody(t, status, hdr, data, 401, "INVALID_INVITATION")
		list, _ = h.api.Invitations(background, owner.token)
		for _, item := range list.Items {
			check(t, item.ID != expiring.Invitation.ID, "expired invitation still listed")
		}

		// Concurrent joins with one code: exactly one account.
		racing, _ := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "race@example.com"})
		var calls []func() (*http.Request, error)
		for i := range 6 {
			calls = append(calls, postJSON(h, "/v1/auth/join", encode(api.JoinRequest{
				TenantSlug: owner.auth.Tenant.Slug, Code: racing.Code, Name: "QA Racer " + string(rune('A'+i)), Password: memberPassword,
			}), ""))
		}
		c := counts(concurrently(h, calls))
		check(t, c[201] == 1 && c[401] == 5, "concurrent joins did not yield exactly one account")
		var accounts int
		if admin.QueryRow(ctx, "SELECT count(*) FROM app.users WHERE tenant_id=$1 AND email='race@example.com'", owner.auth.Tenant.ID).Scan(&accounts) != nil {
			t.Fatal("cannot inspect race fixture")
		}
		check(t, accounts == 1, "concurrent joins created more than one account")
	})

	t.Run("admin-only-routes", func(t *testing.T) {
		member := inviteAndJoin(t, h, owner, "plain.member@example.com", "QA Plain Member")
		pending, _ := h.api.CreateInvitation(background, owner.token, api.CreateInvitationRequest{Email: "pending@example.com"})
		for _, route := range []struct{ method, path, body string }{
			{"POST", "/v1/members", encode(api.CreateMemberRequest{Name: "X", Email: "x@example.com", TemporaryPassword: tempPassword})},
			{"GET", "/v1/invitations", ""},
			{"POST", "/v1/invitations", `{"email":"y@example.com"}`},
			{"DELETE", "/v1/invitations/" + pending.Invitation.ID, ""},
		} {
			status, hdr, data := h.request(t, route.method, route.path, route.body, member.token, nil)
			errorBody(t, status, hdr, data, 403, "FORBIDDEN")
		}
		list, err := h.api.Invitations(background, owner.token)
		check(t, err == nil && len(list.Items) >= 1, "member action changed invitations")
		members, err := h.api.Members(background, member.token)
		check(t, err == nil && len(members.Items) >= 2, "members cannot list the workspace")
		for _, m := range members.Items {
			check(t, m.ID != foreign.id(), "member list crossed tenants")
		}
		// No privilege escalation through the body, and no duplicate emails.
		status, hdr, data := h.request(t, "POST", "/v1/members",
			`{"name":"X","email":"z@example.com","temporaryPassword":"`+tempPassword+`","role":"admin"}`, owner.token, nil)
		errorBody(t, status, hdr, data, 400, api.CodeValidationError)
		_, err = h.api.CreateMember(background, owner.token, api.CreateMemberRequest{Name: "Dup", Email: "plain.member@example.com", TemporaryPassword: tempPassword})
		expectAPIError(t, err, 409, "EMAIL_TAKEN")
		agent := scopedAgent(t, h, owner, "QA members agent", "requests:read")
		for _, path := range []string{"/v1/members", "/v1/invitations"} {
			status, hdr, data = h.request(t, "GET", path, "", agent.Token, nil)
			errorBody(t, status, hdr, data, 401, api.CodeUnauthenticated)
		}
	})

	t.Run("forced-password-change", func(t *testing.T) {
		created, err := h.api.CreateMember(background, owner.token, api.CreateMemberRequest{
			Name: "QA Temporary", Email: "temporary@example.com", TemporaryPassword: tempPassword,
		})
		check(t, err == nil && created.Role == api.RoleMember, "admin could not create a member")
		login := func(password string) (api.AuthResponse, error) {
			return h.api.Login(background, api.LoginRequest{TenantSlug: owner.auth.Tenant.Slug, Email: "temporary@example.com", Password: password})
		}
		first, err := login(tempPassword)
		if err != nil || !first.MustChangePassword {
			t.Fatal("admin-created account did not start with a forced password change")
		}
		second, _ := login(tempPassword)
		third, _ := login(tempPassword)
		session, err := h.api.Session(background, first.Token)
		check(t, err == nil && session.MustChangePassword, "session endpoint unavailable or flag missing while gated")
		var request, agentID, invitationID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"
		for _, route := range []struct{ method, path, body string }{
			{"GET", "/v1/fast-track/requests", ""},
			{"GET", requestPath(request, ""), ""},
			{"POST", requestPath(request, "answer"), `{"body":"x"}`},
			{"POST", requestPath(request, "decline"), `{"reason":"x"}`},
			{"POST", requestPath(request, "defer"), `{"until":null}`},
			{"GET", "/v1/members", ""},
			{"POST", "/v1/members", encode(api.CreateMemberRequest{Name: "X", Email: "x2@example.com", TemporaryPassword: tempPassword})},
			{"GET", "/v1/invitations", ""},
			{"POST", "/v1/invitations", `{"email":"y2@example.com"}`},
			{"DELETE", "/v1/invitations/" + invitationID, ""},
			{"GET", "/v1/agents", ""},
			{"POST", "/v1/agents", `{"name":"x","scopes":["requests:read"]}`},
			{"POST", "/v1/agents/" + agentID + "/credential", ""},
			{"DELETE", "/v1/agents/" + agentID, ""},
		} {
			status, hdr, data := h.request(t, route.method, route.path, route.body, first.Token, nil)
			if status != 403 {
				t.Errorf("%s %s while gated: status %d, want 403", route.method, route.path, status)
				continue
			}
			errorBody(t, status, hdr, data, 403, "PASSWORD_CHANGE_REQUIRED")
		}
		check(t, h.api.Logout(background, third.Token) == nil, "logout unavailable while gated")

		wrong := api.ChangePasswordRequest{CurrentPassword: "qa-not-the-password-1", NewPassword: memberPassword2}
		status, hdr, data := h.request(t, "POST", "/v1/auth/password", encode(wrong), first.Token, nil)
		errorBody(t, status, hdr, data, 401, api.CodeInvalidCredentials)
		same := api.ChangePasswordRequest{CurrentPassword: tempPassword, NewPassword: tempPassword}
		status, hdr, data = h.request(t, "POST", "/v1/auth/password", encode(same), first.Token, nil)
		detail := errorBody(t, status, hdr, data, 400, api.CodeValidationError)
		check(t, detail.Fields["newPassword"] != "", "password reuse not attributed to newPassword")
		_, err = h.api.Session(background, first.Token)
		check(t, err == nil, "failed attempts invalidated the changing session")

		err = h.api.ChangePassword(background, first.Token, api.ChangePasswordRequest{CurrentPassword: tempPassword, NewPassword: memberPassword2})
		check(t, err == nil, "password change failed")
		session, err = h.api.Session(background, first.Token)
		check(t, err == nil && !session.MustChangePassword, "changing session lost or still gated")
		_, err = h.api.Session(background, second.Token)
		expectAPIError(t, err, 401, api.CodeUnauthenticated)
		_, err = h.api.Inbox(background, first.Token)
		check(t, err == nil, "inbox still gated after the change")
		_, err = login(tempPassword)
		expectAPIError(t, err, 401, api.CodeInvalidCredentials)
		again, err := login(memberPassword2)
		check(t, err == nil && !again.MustChangePassword, "new password does not sign in")
		// Confirm the stored flag, not only the response field.
		var flagged bool
		if admin.QueryRow(ctx, "SELECT must_change_password FROM app.users WHERE id=$1", created.ID).Scan(&flagged) != nil {
			t.Fatal("cannot inspect flag")
		}
		check(t, !flagged, "flag not cleared in the database")
	})
}
