package main

import (
	"context"
	"testing"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/shared/api"
)

func TestMembersOverRealHTTPAndPostgres(t *testing.T) {
	db := pgtest.New(t)
	c, _, stop := startServer(t, map[string]string{
		"DATABASE_URL": db.RuntimeURL, "MINDMESH_REGISTRATION_ENABLED": "true", "MINDMESH_LOGIN_RATE_PER_MINUTE": "100",
	})
	defer stop()
	ctx := context.Background()
	owner, err := c.Register(ctx, api.RegisterRequest{TenantName: "Acme", TenantSlug: "acme", Name: "Alex", Email: "alex@example.com", Password: "owner-only-password"})
	if err != nil || owner.MustChangePassword {
		t.Fatal(err)
	}
	created, err := c.CreateMember(ctx, owner.Token, api.CreateMemberRequest{Name: "Kim", Email: "Kim@Example.com", TemporaryPassword: "temporary-password"})
	if err != nil || created.Role != "member" || created.Email != "kim@example.com" {
		t.Fatal(created, err)
	}
	login := api.LoginRequest{TenantSlug: "acme", Email: "kim@example.com", Password: "temporary-password"}
	kim, err := c.Login(ctx, login)
	if err != nil || !kim.MustChangePassword {
		t.Fatal(err)
	}
	other, err := c.Login(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Members(ctx, kim.Token); code(err) != api.CodePasswordChange {
		t.Fatal(err)
	}
	wrong := api.ChangePasswordRequest{CurrentPassword: "not-the-password", NewPassword: "kims-own-password"}
	if err := c.ChangePassword(ctx, kim.Token, wrong); code(err) != api.CodeInvalidCredentials {
		t.Fatal(err)
	}
	if err := c.ChangePassword(ctx, kim.Token, api.ChangePasswordRequest{CurrentPassword: "temporary-password", NewPassword: "kims-own-password"}); err != nil {
		t.Fatal(err)
	}
	if session, err := c.Session(ctx, kim.Token); err != nil || session.MustChangePassword {
		t.Fatal(session, err)
	}
	if _, err := c.Session(ctx, other.Token); code(err) != api.CodeUnauthenticated {
		t.Fatal("other session survived", err)
	}
	if _, err := c.Login(ctx, login); code(err) != api.CodeInvalidCredentials {
		t.Fatal("temporary password still works", err)
	}
	if members, err := c.Members(ctx, kim.Token); err != nil || len(members.Items) != 2 {
		t.Fatal(members, err)
	}
	if _, err := c.Invitations(ctx, kim.Token); code(err) != api.CodeForbidden {
		t.Fatal(err)
	}
	invite, err := c.CreateInvitation(ctx, owner.Token, api.CreateInvitationRequest{Email: "sam@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	join := api.JoinRequest{TenantSlug: "acme", Code: invite.Code, Name: "Sam", Password: "sams-own-password"}
	sam, err := c.Join(ctx, join)
	if err != nil || sam.User.Email != "sam@example.com" || sam.User.Role != "member" || sam.MustChangePassword {
		t.Fatal(err)
	}
	if _, err := c.Join(ctx, join); code(err) != api.CodeInvalidInvitation {
		t.Fatal(err)
	}
	if pending, err := c.Invitations(ctx, owner.Token); err != nil || len(pending.Items) != 0 {
		t.Fatal(pending, err)
	}
	if _, err := c.CreateInvitation(ctx, owner.Token, api.CreateInvitationRequest{Email: "sam@example.com"}); code(err) != api.CodeEmailTaken {
		t.Fatal(err)
	}
	revoked, err := c.CreateInvitation(ctx, owner.Token, api.CreateInvitationRequest{Email: "lee@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeInvitation(ctx, owner.Token, revoked.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	join.Code = revoked.Code
	if _, err := c.Join(ctx, join); code(err) != api.CodeInvalidInvitation {
		t.Fatal(err)
	}
}
