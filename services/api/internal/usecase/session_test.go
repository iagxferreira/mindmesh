package usecase

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeVerifier struct {
	fakeHasher
	verified *[]string
	err      error
}

func (f fakeVerifier) Verify(_ context.Context, hash, password string) (bool, error) {
	*f.verified = append(*f.verified, hash)
	return hash == "hashed:"+password, f.err
}

type fakeAccounts struct {
	credentials       Credentials
	findErr, issueErr error
	issued            int
	expiresAt         time.Time
	session           Session
	sessionErr        error
	revoked           bool
	revokeErr         error
}

func (f *fakeAccounts) FindCredentials(context.Context, string, string) (Credentials, error) {
	return f.credentials, f.findErr
}
func (f *fakeAccounts) IssueSession(_ context.Context, _ Credentials, _ []byte, expires time.Time) (Account, error) {
	f.issued++
	f.expiresAt = expires
	return Account{}, f.issueErr
}
func (f *fakeAccounts) FindSession(context.Context, []byte) (Session, error) {
	return f.session, f.sessionErr
}
func (f *fakeAccounts) RevokeSession(context.Context, []byte) (bool, error) {
	return f.revoked, f.revokeErr
}

type fakeDigester struct{}

func (fakeDigester) Digest(token string) ([]byte, bool) { return []byte(token), token != "malformed" }

func TestLogin(t *testing.T) {
	boom := errors.New("boom")
	good := Credentials{TenantID: "t", UserID: "u", PasswordHash: "hashed:correct password"}
	for name, c := range map[string]struct {
		accounts  fakeAccounts
		password  string
		verifyErr error
		want      error
		hash      string
	}{
		"success":        {fakeAccounts{credentials: good}, "correct password", nil, nil, good.PasswordHash},
		"wrong password": {fakeAccounts{credentials: good}, "incorrect password", nil, ErrInvalidCredentials, good.PasswordHash},
		"unknown":        {fakeAccounts{findErr: ErrInvalidCredentials}, "correct password", nil, ErrInvalidCredentials, "hashed:token"},
		"lookup outage":  {fakeAccounts{findErr: boom}, "correct password", nil, boom, ""},
		"verify failure": {fakeAccounts{credentials: good}, "correct password", boom, boom, good.PasswordHash},
		"issue outage":   {fakeAccounts{credentials: good, issueErr: boom}, "correct password", nil, boom, good.PasswordHash},
		"replaced since": {fakeAccounts{credentials: good, issueErr: ErrInvalidCredentials}, "correct password", nil, ErrInvalidCredentials, good.PasswordHash},
	} {
		var verified []string
		login, err := NewLogin(context.Background(), &c.accounts, fakeVerifier{verified: &verified, err: c.verifyErr}, fakeTokens{}, func() time.Time { return fixed })
		if err != nil {
			t.Fatal(err)
		}
		got, err := login.Execute(context.Background(), LoginInput{"acme", "A@B.co", c.password})
		if !errors.Is(err, c.want) || (c.want != nil && got.Token != "") {
			t.Errorf("%s: %v", name, err)
		}
		// Unknown accounts still cost one verification, against the dummy.
		if (c.hash == "" && len(verified) != 0) || (c.hash != "" && (len(verified) != 1 || verified[0] != c.hash)) {
			t.Errorf("%s: verified %v", name, verified)
		}
		if name == "success" && (got.Token != "token" || c.accounts.expiresAt != got.ExpiresAt || got.ExpiresAt.Sub(fixed.Truncate(time.Second)) != SessionTTL) {
			t.Errorf("%s: %+v", name, got)
		}
		if c.want == ErrInvalidCredentials && c.accounts.issueErr == nil && c.accounts.issued != 0 {
			t.Errorf("%s: issued a session", name)
		}
		var invalid *ValidationError
		if _, err := login.Execute(context.Background(), LoginInput{"A", "x", "short"}); !errors.As(err, &invalid) || len(invalid.Fields) != 3 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSessionUseCases(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	now := fixed
	accounts := &fakeAccounts{session: Session{ExpiresAt: fixed.Add(time.Second)}}
	get := &GetSession{Sessions: accounts, Tokens: fakeDigester{}, Now: func() time.Time { return now }}
	list := &ListFastTrackRequests{Sessions: get, Requests: &fakeRequests{}, Now: get.Now}

	if _, err := get.Execute(ctx, "ok"); err != nil {
		t.Fatal(err)
	}
	if items, err := list.Execute(ctx, "ok"); err != nil || items == nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if _, err := get.Execute(ctx, "malformed"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	now = fixed.Add(time.Second) // exactly at expiry is invalid
	if _, err := list.Execute(ctx, "ok"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	accounts.sessionErr = boom
	if _, err := list.Execute(ctx, "ok"); !errors.Is(err, boom) {
		t.Fatal("outage must not look like an auth result", err)
	}

	logout := &Logout{Sessions: accounts, Tokens: fakeDigester{}}
	for _, c := range []struct {
		revoked bool
		err     error
		token   string
		want    error
	}{
		{true, nil, "ok", nil},
		{false, nil, "ok", ErrUnauthenticated},
		{true, nil, "malformed", ErrUnauthenticated},
		{false, boom, "ok", boom},
	} {
		accounts.revoked, accounts.revokeErr = c.revoked, c.err
		if err := logout.Execute(ctx, c.token); !errors.Is(err, c.want) {
			t.Error(c, err)
		}
	}
}
