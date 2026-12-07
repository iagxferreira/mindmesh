package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeHasher struct{ err error }

func (f fakeHasher) Hash(_ context.Context, p string) (string, error) { return "hashed:" + p, f.err }

type fakeTokens struct{ err error }

func (f fakeTokens) NewToken() (string, []byte, error) { return "token", []byte("digest"), f.err }

type fakeRegistrar struct {
	got []NewTenant
	err error
}

func (f *fakeRegistrar) RegisterTenant(_ context.Context, n NewTenant) (Account, error) {
	f.got = append(f.got, n)
	return Account{User: User{Email: n.Email}}, f.err
}

var fixed = time.Date(2026, 12, 7, 12, 0, 0, 999, time.FixedZone("x", 3600))

func validInput() RegisterInput {
	return RegisterInput{TenantName: " Acme ", TenantSlug: "acme-1", Name: "\tAlex ", Email: " Alex@Example.COM ", Password: "  Secret pass  "}
}

func newRegister(store *fakeRegistrar) *RegisterTenant {
	return &RegisterTenant{Enabled: true, Tenants: store, Passwords: fakeHasher{}, Tokens: fakeTokens{}, Now: func() time.Time { return fixed }}
}

func TestRegisterNormalizesAndExpiresIn24Hours(t *testing.T) {
	store := &fakeRegistrar{}
	got, err := newRegister(store).Execute(context.Background(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	n := store.got[0]
	if n.TenantName != "Acme" || n.UserName != "Alex" || n.Email != "alex@example.com" ||
		n.PasswordHash != "hashed:  Secret pass  " || string(n.TokenDigest) != "digest" ||
		n.ExpiresAt != want || got.ExpiresAt != want || got.Token != "token" {
		t.Fatalf("unexpected: %+v %+v", n, got)
	}
}

func TestRegisterValidation(t *testing.T) {
	cases := []struct {
		field string
		bad   []string
		set   func(*RegisterInput, string)
	}{
		{"tenantName", []string{"", "  ", "a\x00b", "a\nb", strings.Repeat("é", 101)}, func(i *RegisterInput, v string) { i.TenantName = v }},
		{"name", []string{"", " ", strings.Repeat("a", 101)}, func(i *RegisterInput, v string) { i.Name = v }},
		{"tenantSlug", []string{"", "ab", "Acme", " acme", "a--b", "-ab", "ab-", "a_b", "acmé", strings.Repeat("a", 64)}, func(i *RegisterInput, v string) { i.TenantSlug = v }},
		{"email", []string{"", "a", "@b.co", "a@", "a@@b.co", "a b@c.co", "A <a@b.co>", "<a@b.co>", "a@b.co(x)", "é@b.co", "K@b.co", `"a"@b.co`, strings.Repeat("a", 250) + "@b.co"}, func(i *RegisterInput, v string) { i.Email = v }},
		{"password", []string{"", "elevenchars", strings.Repeat("a", 129), strings.Repeat("é", 65), "\xff" + strings.Repeat("a", 12)}, func(i *RegisterInput, v string) { i.Password = v }},
	}
	for _, c := range cases {
		for _, bad := range c.bad {
			store := &fakeRegistrar{}
			in := validInput()
			c.set(&in, bad)
			_, err := newRegister(store).Execute(context.Background(), in)
			var invalid *ValidationError
			if !errors.As(err, &invalid) || invalid.Fields[c.field] == "" || len(invalid.Fields) != 1 || len(store.got) != 0 {
				t.Errorf("%s=%q: %v", c.field, bad, err)
			}
		}
	}
	for _, password := range []string{"twelve chars", strings.Repeat("a", 128), strings.Repeat("é", 6)} {
		in := validInput()
		in.Password = password
		in.Name = strings.Repeat("é", 100)
		if _, err := newRegister(&fakeRegistrar{}).Execute(context.Background(), in); err != nil {
			t.Errorf("boundary %q rejected: %v", password, err)
		}
	}
}

func TestRegisterFailures(t *testing.T) {
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		mutate func(*RegisterTenant)
		want   error
		stored []int
	}{
		"disabled": {func(u *RegisterTenant) { u.Enabled = false }, ErrRegistrationDisabled, []int{0}},
		"hash":     {func(u *RegisterTenant) { u.Passwords = fakeHasher{boom} }, boom, []int{0}},
		"token":    {func(u *RegisterTenant) { u.Tokens = fakeTokens{boom} }, boom, []int{0}},
		"slug":     {func(u *RegisterTenant) { u.Tenants.(*fakeRegistrar).err = ErrSlugTaken }, ErrSlugTaken, []int{1}},
	} {
		store := &fakeRegistrar{}
		u := newRegister(store)
		c.mutate(u)
		got, err := u.Execute(context.Background(), validInput())
		if !errors.Is(err, c.want) || got.Token != "" || !slices.Contains(c.stored, len(store.got)) {
			t.Errorf("%s: %v %+v", name, err, got)
		}
	}
}
