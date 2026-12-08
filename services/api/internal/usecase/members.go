package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
	// InvitationTTL is how long an invite code can be used.
	InvitationTTL = 7 * 24 * time.Hour
)

var (
	ErrForbidden              = errors.New("forbidden")
	ErrEmailTaken             = errors.New("email is already a member")
	ErrInvalidInvitation      = errors.New("invalid invitation")
	ErrPasswordChangeRequired = errors.New("password change required")
	ErrWrongPassword          = errors.New("current password is incorrect")
)

// Member is a workspace account as shown to other members.
type Member struct {
	ID, Name, Email, Role string
	CreatedAt             time.Time
}

// Invitation is a pending invitation. It never carries the code.
type Invitation struct {
	ID, Email            string
	CreatedAt, ExpiresAt time.Time
}

// NewMember is an account an admin creates with a temporary password.
type NewMember struct{ TenantID, Name, Email, PasswordHash string }

// NewInvitation replaces any pending invitation for the same email.
type NewInvitation struct {
	TenantID, Email      string
	CodeDigest           []byte
	CreatedAt, ExpiresAt time.Time
}

// MemberStore persists members and invitations within one tenant. Creation
// returns ErrEmailTaken for an existing member.
type MemberStore interface {
	ListMembers(ctx context.Context, tenantID string) ([]Member, error)
	CreateMember(ctx context.Context, member NewMember) (Member, error)
	ListInvitations(ctx context.Context, tenantID string, now time.Time) ([]Invitation, error)
	CreateInvitation(ctx context.Context, invitation NewInvitation) (Invitation, error)
	// DeleteInvitation returns ErrNotFound for unknown or foreign IDs.
	DeleteInvitation(ctx context.Context, tenantID, id string) error
}

// Members manages the workspace's people on behalf of a session.
type Members struct {
	Sessions  *GetSession
	Store     MemberStore
	Passwords PasswordHasher
	Codes     TokenGenerator
	Now       func() time.Time
}

func (u *Members) admin(ctx context.Context, token string) (Session, error) {
	session, err := u.Sessions.Active(ctx, token)
	if err == nil && session.User.Role != RoleAdmin {
		return Session{}, ErrForbidden
	}
	return session, err
}

// List is available to every member.
func (u *Members) List(ctx context.Context, token string) ([]Member, error) {
	session, err := u.Sessions.Active(ctx, token)
	if err != nil {
		return nil, err
	}
	members, err := u.Store.ListMembers(ctx, session.Tenant.ID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	return members, nil
}

// CreateMemberInput is the unvalidated admin request.
type CreateMemberInput struct{ Name, Email, TemporaryPassword string }

// Create adds an account that must change its password.
func (u *Members) Create(ctx context.Context, token string, in CreateMemberInput) (Member, error) {
	session, err := u.admin(ctx, token)
	if err != nil {
		return Member{}, err
	}
	v := validator{}
	name := v.name("name", in.Name)
	email := v.email("email", in.Email)
	v.password("temporaryPassword", in.TemporaryPassword)
	if err := v.err(); err != nil {
		return Member{}, err
	}
	hash, err := u.Passwords.Hash(ctx, in.TemporaryPassword)
	if err != nil {
		return Member{}, fmt.Errorf("hash password: %w", err)
	}
	member, err := u.Store.CreateMember(ctx, NewMember{TenantID: session.Tenant.ID, Name: name, Email: email, PasswordHash: hash})
	if err != nil {
		return Member{}, fmt.Errorf("create member: %w", err)
	}
	return member, nil
}

// Invitations lists pending, unexpired invitations.
func (u *Members) Invitations(ctx context.Context, token string) ([]Invitation, error) {
	session, err := u.admin(ctx, token)
	if err != nil {
		return nil, err
	}
	invitations, err := u.Store.ListInvitations(ctx, session.Tenant.ID, u.Now())
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	return invitations, nil
}

// Invite issues a single-use code. The returned code is secret.
func (u *Members) Invite(ctx context.Context, token, email string) (Invitation, string, error) {
	session, err := u.admin(ctx, token)
	if err != nil {
		return Invitation{}, "", err
	}
	v := validator{}
	email = v.email("email", email)
	if err := v.err(); err != nil {
		return Invitation{}, "", err
	}
	code, digest, err := u.Codes.NewToken()
	if err != nil {
		return Invitation{}, "", fmt.Errorf("generate code: %w", err)
	}
	now := u.Now().UTC().Truncate(time.Microsecond)
	invitation, err := u.Store.CreateInvitation(ctx, NewInvitation{
		TenantID: session.Tenant.ID, Email: email, CodeDigest: digest, CreatedAt: now, ExpiresAt: now.Add(InvitationTTL),
	})
	if err != nil {
		return Invitation{}, "", fmt.Errorf("create invitation: %w", err)
	}
	return invitation, code, nil
}

// Revoke withdraws a pending invitation.
func (u *Members) Revoke(ctx context.Context, token, id string) error {
	session, err := u.admin(ctx, token)
	if err != nil {
		return err
	}
	if !idPattern.MatchString(id) {
		return ErrNotFound
	}
	if err := u.Store.DeleteInvitation(ctx, session.Tenant.ID, id); err != nil {
		return fmt.Errorf("revoke invitation: %w", err)
	}
	return nil
}
