package usecase

import (
	"context"
	"fmt"
)

// PasswordStore reads and replaces the verifier of a live session's user.
type PasswordStore interface {
	// SessionPassword returns ErrUnauthenticated without a live session.
	SessionPassword(ctx context.Context, tokenDigest []byte) (string, error)
	// ReplacePassword swaps currentHash for newHash, clears the forced change and
	// revokes the user's other sessions. It reports false if anything changed
	// underneath it.
	ReplacePassword(ctx context.Context, tokenDigest []byte, currentHash, newHash string) (bool, error)
}

// ChangePassword is allowed while a password change is required.
type ChangePassword struct {
	Sessions  *GetSession
	Store     PasswordStore
	Passwords PasswordVerifier
}

// Execute verifies the current password before replacing it.
func (u *ChangePassword) Execute(ctx context.Context, token, current, replacement string) error {
	if _, err := u.Sessions.Execute(ctx, token); err != nil {
		return err
	}
	v := validator{}
	v.password("currentPassword", current)
	v.password("newPassword", replacement)
	if v["newPassword"] == "" && current == replacement {
		v["newPassword"] = "Choose a different password."
	}
	if err := v.err(); err != nil {
		return err
	}
	digest, ok := u.Sessions.Tokens.Digest(token)
	if !ok {
		return ErrUnauthenticated
	}
	currentHash, err := u.Store.SessionPassword(ctx, digest)
	if err != nil {
		return fmt.Errorf("read password: %w", err)
	}
	matches, err := u.Passwords.Verify(ctx, currentHash, current)
	if err != nil {
		return fmt.Errorf("verify password: %w", err)
	}
	if !matches {
		return ErrWrongPassword
	}
	newHash, err := u.Passwords.Hash(ctx, replacement)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	changed, err := u.Store.ReplacePassword(ctx, digest, currentHash, newHash)
	if err != nil {
		return fmt.Errorf("replace password: %w", err)
	}
	if !changed {
		return ErrWrongPassword
	}
	return nil
}
