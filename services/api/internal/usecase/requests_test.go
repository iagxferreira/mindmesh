package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeRequests struct {
	calls     int
	created   NewRequest
	closed    [2]string
	approved  ApprovalStep
	createErr error
	replied   string
}

func (f *fakeRequests) ListRequests(_ context.Context, _ Viewer, limit int) ([]Request, error) {
	f.calls++
	if limit != 100 {
		return nil, errors.New("limit")
	}
	return []Request{}, nil
}
func (f *fakeRequests) FindRequest(context.Context, Viewer, string) (Request, error) {
	f.calls++
	return Request{}, nil
}
func (f *fakeRequests) AnswerRequest(_ context.Context, _ Viewer, _, body string) (Request, error) {
	f.calls++
	f.closed = [2]string{"answered", body}
	return Request{}, nil
}
func (f *fakeRequests) DeclineRequest(_ context.Context, _ Viewer, _, reason string) (Request, error) {
	f.calls++
	f.closed = [2]string{"declined", reason}
	return Request{}, nil
}
func (f *fakeRequests) ApproveRequest(_ context.Context, _ Viewer, _ string, step ApprovalStep) (Request, error) {
	f.calls++
	f.approved = step
	return Request{}, nil
}
func (f *fakeRequests) DeferRequest(context.Context, Viewer, string, *time.Time) (Request, error) {
	f.calls++
	return Request{}, nil
}
func (f *fakeRequests) ListTeammates(context.Context, AgentIdentity) ([]Teammate, error) {
	f.calls++
	return nil, nil
}
func (f *fakeRequests) CreateRequest(_ context.Context, _ AgentIdentity, n NewRequest, limit int) (Request, error) {
	f.calls++
	f.created = n
	if limit != 20 {
		return Request{}, errors.New("limit")
	}
	return Request{}, f.createErr
}
func (f *fakeRequests) FindAgentRequest(context.Context, AgentIdentity, string) (Request, error) {
	f.calls++
	return Request{}, nil
}
func (f *fakeRequests) CheckInbox(_ context.Context, _ AgentIdentity, since time.Time, limit int) (AgentInbox, error) {
	f.calls++
	if !since.Equal(fixed.Add(-7*24*time.Hour)) || limit != 20 {
		return AgentInbox{}, errors.New("window")
	}
	return AgentInbox{}, nil
}
func (f *fakeRequests) ReplyRequest(_ context.Context, _ AgentIdentity, _, body string, _ time.Time) (Request, error) {
	f.calls++
	f.replied = body
	return Request{}, nil
}

func TestRespondToRequest(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	now := func() time.Time { return fixed }
	respond := &RespondToRequest{Sessions: sessionAs(RoleMember, false), Requests: store, Now: now}
	if _, err := respond.Answer(ctx, "ok", agentID, "  line one\n\tline two  "); err != nil || store.closed != [2]string{"answered", "line one\n\tline two"} {
		t.Fatal(err, store.closed)
	}
	if _, err := respond.Decline(ctx, "ok", agentID, strings.Repeat("é", 8000)); err != nil || store.closed[0] != "declined" {
		t.Fatal(err)
	}
	var invalid *ValidationError
	for _, text := range []string{"", " \n ", "a\x00b", "a\r\nb", "a\x1bb", strings.Repeat("a", 8001)} {
		if _, err := respond.Answer(ctx, "ok", agentID, text); !errors.As(err, &invalid) {
			t.Fatalf("%q: %v", text, err)
		}
	}
	soon, far, past := fixed.Add(30*24*time.Hour), fixed.Add(30*24*time.Hour+time.Second), fixed
	for _, c := range []struct {
		until *time.Time
		ok    bool
	}{{nil, true}, {&soon, true}, {&far, false}, {&past, false}} {
		if _, err := respond.Defer(ctx, "ok", agentID, c.until); (err == nil) != c.ok {
			t.Fatal(c.until, err)
		}
	}
	if _, err := respond.Get(ctx, "ok", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	respond.Sessions = sessionAs(RoleMember, true)
	if _, err := respond.Get(ctx, "ok", agentID); !errors.Is(err, ErrPasswordChangeRequired) {
		t.Fatal(err)
	}
}

func TestApprove(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	respond := &RespondToRequest{Sessions: sessionAs(RoleMember, false), Requests: store, Now: func() time.Time { return fixed }}
	for from, to := range map[string]string{
		"awaiting_send": "awaiting_receipt", "awaiting_receipt": "open",
		"awaiting_reply": "awaiting_acceptance", "awaiting_acceptance": "answered",
	} {
		if _, err := respond.Approve(ctx, "ok", agentID, from, nil); err != nil || store.approved != (ApprovalStep{From: from, To: to}) {
			t.Fatal(from, err, store.approved)
		}
	}
	edited := "  better\n"
	if _, err := respond.Approve(ctx, "ok", agentID, RequestAwaitingReply, &edited); err != nil ||
		store.approved.Body == nil || *store.approved.Body != "better" {
		t.Fatal(err, store.approved)
	}
	calls := store.calls
	var invalid *ValidationError
	empty, blank, long := "", " \n ", strings.Repeat("a", 8001)
	for _, c := range []struct {
		from  string
		body  *string
		field string
	}{
		{"", nil, "expectedStatus"}, {"open", nil, "expectedStatus"}, {"answered", nil, "expectedStatus"},
		{"declined", nil, "expectedStatus"},
		{RequestAwaitingReply, &empty, "body"}, {RequestAwaitingReply, &blank, "body"}, {RequestAwaitingReply, &long, "body"},
		{RequestAwaitingSend, &edited, "body"}, {RequestAwaitingReceipt, &edited, "body"},
		{RequestAwaitingAcceptance, &edited, "body"}, {RequestAwaitingAcceptance, &empty, "body"},
	} {
		if _, err := respond.Approve(ctx, "ok", agentID, c.from, c.body); !errors.As(err, &invalid) || invalid.Fields[c.field] == "" {
			t.Fatal(c, err)
		}
	}
	if _, err := respond.Approve(ctx, "ok", "nope", RequestAwaitingSend, nil); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	respond.Sessions = sessionAs(RoleMember, true)
	if _, err := respond.Approve(ctx, "ok", agentID, RequestAwaitingSend, nil); !errors.Is(err, ErrPasswordChangeRequired) {
		t.Fatal(err)
	}
	if store.calls != calls {
		t.Fatal("rejected approval reached storage")
	}
}

func TestInvisibleTextIsRejectedOnEveryInput(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	now := func() time.Time { return fixed }
	respond := &RespondToRequest{Sessions: sessionAs(RoleMember, false), Requests: store, Now: now}
	requests := &AgentRequests{Requests: store, Now: now}
	agent := AgentIdentity{Scopes: []string{scopeAsk, scopeRead, scopeRespond}}
	inputs := map[string]func(string) (string, error){
		"answer":  func(s string) (string, error) { _, err := respond.Answer(ctx, "ok", agentID, s); return "body", err },
		"decline": func(s string) (string, error) { _, err := respond.Decline(ctx, "ok", agentID, s); return "reason", err },
		"approve": func(s string) (string, error) {
			_, err := respond.Approve(ctx, "ok", agentID, RequestAwaitingReply, &s)
			return "body", err
		},
		"reply": func(s string) (string, error) { _, err := requests.Reply(ctx, agent, agentID, s); return "body", err },
	}
	for _, kind := range []string{KindPerson, KindAgent} {
		inputs[kind+" title"] = func(s string) (string, error) {
			_, err := requests.Ask(ctx, agent, Question{Title: s, Body: "b", To: "m@example.com", Kind: kind})
			return "title", err
		}
		inputs[kind+" body"] = func(s string) (string, error) {
			_, err := requests.Ask(ctx, agent, Question{Title: "t", Body: s, To: "m@example.com", Kind: kind})
			return "body", err
		}
	}
	for name, input := range inputs {
		for _, r := range []rune{0xE0000, 0xE0041, 0xE007F, 0x202A, 0x202E, 0x2066, 0x2069, 0x200B} {
			// Inside the text and at its edge, where trimming must not hide it.
			for _, text := range []string{"a" + string(r) + "b", string(r) + "a"} {
				var invalid *ValidationError
				if field, err := input(text); !errors.As(err, &invalid) || invalid.Fields[field] == "" {
					t.Fatalf("%s accepted %U: %v", name, r, err)
				}
			}
		}
	}
	if store.calls != 0 || store.closed != [2]string{} || store.replied != "" {
		t.Fatal("rejected text reached storage")
	}
	// Neighbouring code points and joiners used by emoji and scripts stay allowed.
	allowed := "a\u200c\u200d\u200e\u200f\u2029\u202f\u2065\u206a\U000E0080👩\u200d💻"
	for name, input := range inputs {
		if _, err := input(allowed); err != nil {
			t.Fatal(name, err)
		}
	}
}

func TestAgentRequests(t *testing.T) {
	ctx := context.Background()
	store := &fakeRequests{}
	requests := &AgentRequests{Requests: store, Now: func() time.Time { return fixed }}
	none := AgentIdentity{Scopes: []string{"knowledge:read"}}
	var scope *MissingScopeError
	_, teammatesErr := requests.Teammates(ctx, none)
	_, askErr := requests.Ask(ctx, none, Question{Title: "t", Body: "b"})
	_, getErr := requests.Get(ctx, none, agentID)
	_, inboxErr := requests.CheckInbox(ctx, none)
	// Reading and creating do not allow replying.
	_, replyErr := requests.Reply(ctx, AgentIdentity{Scopes: []string{scopeAsk, scopeRead}}, agentID, "b")
	// Replying returns the request, so responding alone is not enough.
	_, blindErr := requests.Reply(ctx, AgentIdentity{Scopes: []string{scopeRespond}}, agentID, "b")
	for err, want := range map[error]string{
		blindErr: "requests:read", teammatesErr: "requests:create", askErr: "requests:create", getErr: "requests:read",
		inboxErr: "requests:read", replyErr: "requests:respond",
	} {
		if !errors.As(err, &scope) || scope.Scope != want {
			t.Fatal(err)
		}
	}
	if store.calls != 0 {
		t.Fatal("unscoped call reached storage")
	}
	agent := AgentIdentity{Scopes: []string{scopeAsk, scopeRead}}
	if _, err := requests.Ask(ctx, agent, Question{Title: " Title ", Body: " Body ", To: " Kim@Example.com "}); err != nil ||
		store.created.Kind != KindPerson || store.created.Title != "Title" || store.created.Body != "Body" || store.created.AddresseeEmail != "kim@example.com" {
		t.Fatal(err, store.created)
	}
	var invalid *ValidationError
	if _, err := requests.Ask(ctx, agent, Question{Title: strings.Repeat("a", 201), To: "nobody"}); !errors.As(err, &invalid) || len(invalid.Fields) != 3 {
		t.Fatal(err)
	}
	calls := store.calls
	for field, question := range map[string]Question{
		"kind": {Title: "t", Body: "b", Kind: "robot"},
		"to":   {Title: "t", Body: "b", Kind: KindAgent},
	} {
		if _, err := requests.Ask(ctx, agent, question); !errors.As(err, &invalid) || len(invalid.Fields) != 1 || invalid.Fields[field] == "" {
			t.Fatal(field, err)
		}
	}
	if store.calls != calls {
		t.Fatal("invalid question reached storage")
	}
	if _, err := requests.Ask(ctx, agent, Question{Title: "t", Body: "b", To: "kim@example.com", Kind: KindAgent}); err != nil || store.created.Kind != KindAgent {
		t.Fatal(err, store.created)
	}
	store.createErr = ErrOwnAddressee
	if _, err := requests.Ask(ctx, agent, Question{Title: "t", Body: "b", To: "me@example.com", Kind: KindAgent}); !errors.As(err, &invalid) || invalid.Fields["to"] == "" {
		t.Fatal(err)
	}
	store.createErr = ErrNotFound
	if _, err := requests.Ask(ctx, agent, Question{Title: "t", Body: "b", To: "gone@example.com"}); !errors.As(err, &invalid) || invalid.Fields["to"] == "" {
		t.Fatal(err)
	}
	if _, err := requests.Get(ctx, agent, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := requests.CheckInbox(ctx, agent); err != nil {
		t.Fatal(err)
	}
	responder := AgentIdentity{Scopes: []string{scopeRead, scopeRespond}}
	if _, err := requests.Reply(ctx, responder, agentID, "  yes\n"); err != nil || store.replied != "yes" {
		t.Fatal(err, store.replied)
	}
	calls = store.calls
	for _, body := range []string{"", " ", "a\x00", strings.Repeat("a", 8001)} {
		if _, err := requests.Reply(ctx, responder, agentID, body); !errors.As(err, &invalid) || invalid.Fields["body"] == "" {
			t.Fatal(err)
		}
	}
	if _, err := requests.Reply(ctx, responder, "nope", "b"); !errors.Is(err, ErrNotFound) || store.calls != calls {
		t.Fatal(err)
	}
}
