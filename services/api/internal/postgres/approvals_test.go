package postgres_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"mindmesh.local/api/internal/pgtest"
	"mindmesh.local/api/internal/postgres"
	"mindmesh.local/api/internal/usecase"
)

const (
	send      = usecase.RequestAwaitingSend
	receipt   = usecase.RequestAwaitingReceipt
	opened    = usecase.RequestOpen
	reply     = usecase.RequestAwaitingReply
	accepting = usecase.RequestAwaitingAcceptance
	answered  = usecase.RequestAnswered
	declined  = usecase.RequestDeclined
)

var next = map[string]string{send: receipt, receipt: opened, reply: accepting, accepting: answered}

func agentQuestion(title string) usecase.NewRequest {
	in := question(title, "m0@example.com")
	in.Kind = usecase.KindAgent
	return in
}

// later returns the viewer at a fresh instant, so approvals have distinct times.
func later(v usecase.Viewer) usecase.Viewer {
	v.Now = time.Now().UTC().Truncate(time.Microsecond)
	return v
}

func approve(store *postgres.Store, v usecase.Viewer, id, from string) (usecase.Request, error) {
	return store.ApproveRequest(ctx, later(v), id, usecase.ApprovalStep{From: from, To: next[from]})
}

// put creates a fresh agent request from the owner to m0 and walks it to state;
// the addressee's agent drafts "draft".
func put(t *testing.T, store *postgres.Store, a team, state string) string {
	t.Helper()
	request, err := store.CreateRequest(ctx, a.agent, agentQuestion("q"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	path := []string{send, receipt, opened, reply, accepting, answered}
	for _, current := range path[:slices.Index(path, state)] {
		switch current {
		case opened:
			_, err = store.ReplyRequest(ctx, a.responder, request.ID, "draft", time.Now())
		case send, accepting:
			_, err = approve(store, a.owner, request.ID, current)
		default:
			_, err = approve(store, a.addressee, request.ID, current)
		}
		if err != nil {
			t.Fatal(current, err)
		}
	}
	return request.ID
}

type view struct {
	visible bool
	reply   string // empty when hidden
}

func body(r usecase.Request) string {
	if r.Answer == nil {
		return ""
	}
	return r.Answer.Body
}

func look(t *testing.T, store *postgres.Store, v usecase.Viewer, id string) view {
	t.Helper()
	list, err := store.ListRequests(ctx, v, 1000)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(list, func(r usecase.Request) bool { return r.ID == id })
	found, err := store.FindRequest(ctx, v, id)
	if errors.Is(err, usecase.ErrNotFound) {
		if index >= 0 {
			t.Fatal("listed but not found", id)
		}
		return view{}
	}
	if err != nil || index < 0 || body(list[index]) != body(found) {
		t.Fatal("list and get disagree", index, found, err)
	}
	return view{true, body(found)}
}

func agentLook(t *testing.T, store *postgres.Store, agent usecase.AgentIdentity, id string) view {
	t.Helper()
	found, err := store.FindAgentRequest(ctx, agent, id)
	if errors.Is(err, usecase.ErrNotFound) {
		return view{}
	}
	if err != nil || found.DeferredUntil != nil {
		t.Fatal(found, err)
	}
	return view{true, body(found)}
}

func TestAgentRequestFlowRecordsApprovals(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	created, err := store.CreateRequest(ctx, a.agent, agentQuestion("q"), 20)
	if err != nil || created.Kind != "agent" || created.Status != send || created.Answer != nil ||
		created.Approvals == nil || len(created.Approvals) != 0 || created.Addressee.ID != a.addressee.UserID {
		t.Fatalf("%+v %v", created, err)
	}
	if _, err := approve(store, a.owner, created.ID, send); err != nil {
		t.Fatal(err)
	}
	if got, err := approve(store, a.addressee, created.ID, receipt); err != nil || got.Status != opened {
		t.Fatal(got, err)
	}
	// A person answering by hand skips the draft and awaits accepting.
	got, err := store.AnswerRequest(ctx, later(a.addressee), created.ID, "by hand")
	if err != nil || got.Status != accepting || body(got) != "by hand" || got.Answer.Responder.ID != a.addressee.UserID {
		t.Fatal(got, err)
	}
	got, err = approve(store, a.owner, created.ID, accepting)
	if err != nil || got.Status != answered || body(got) != "by hand" {
		t.Fatal(got, err)
	}
	want := []struct{ step, user string }{{send, a.owner.UserID}, {receipt, a.addressee.UserID}, {accepting, a.owner.UserID}}
	if len(got.Approvals) != len(want) {
		t.Fatal(got.Approvals)
	}
	for i, approval := range got.Approvals {
		if approval.Step != want[i].step || approval.UserID != want[i].user || approval.CreatedAt.IsZero() ||
			(i > 0 && approval.CreatedAt.Before(got.Approvals[i-1].CreatedAt)) {
			t.Fatal("approvals must be recorded oldest first", got.Approvals)
		}
	}
	// An edit replaces the draft with the approved text.
	id := put(t, store, a, reply)
	edit := "edited"
	got, err = store.ApproveRequest(ctx, later(a.addressee), id, usecase.ApprovalStep{From: reply, To: accepting, Body: &edit})
	if err != nil || got.Status != accepting || body(got) != "edited" || got.Answer.Responder.ID != a.addressee.UserID ||
		len(got.Approvals) != 3 || got.Approvals[2].Step != reply {
		t.Fatal(got, err)
	}
	if look(t, store, a.owner, id) != (view{true, "edited"}) {
		t.Fatal("requester must see the approved version")
	}
}

func TestAgentRequestVisibility(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	for _, c := range []struct {
		state                  string
		owner, addressee, mine view
	}{
		{send, view{true, ""}, view{}, view{true, ""}},
		{receipt, view{true, ""}, view{true, ""}, view{true, ""}},
		{opened, view{true, ""}, view{true, ""}, view{true, ""}},
		{reply, view{true, ""}, view{true, "draft"}, view{true, ""}},
		{accepting, view{true, "draft"}, view{true, "draft"}, view{true, ""}},
		{answered, view{true, "draft"}, view{true, "draft"}, view{true, "draft"}},
	} {
		t.Run(c.state, func(t *testing.T) {
			id := put(t, store, a, c.state)
			if got := look(t, store, a.owner, id); got != c.owner {
				t.Error("requester's owner", got)
			}
			if got := look(t, store, a.addressee, id); got != c.addressee {
				t.Error("addressee", got)
			}
			if got := agentLook(t, store, a.agent, id); got != c.mine {
				t.Error("requesting agent", got)
			}
			for _, stranger := range []usecase.Viewer{a.peer, b.owner, b.addressee} {
				if got := look(t, store, stranger, id); got != (view{}) {
					t.Error("stranger", got)
				}
			}
			if got := agentLook(t, store, b.agent, id); got != (view{}) {
				t.Error("foreign agent", got)
			}
		})
	}
}

func TestDeclineVisibility(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	for _, c := range []struct {
		state        string
		by           usecase.Viewer
		addresseeSee bool
	}{
		{send, a.owner, false},
		{receipt, a.addressee, true},
		{opened, a.addressee, true},
		{reply, a.addressee, true},
		{accepting, a.owner, true},
	} {
		t.Run(c.state, func(t *testing.T) {
			id := put(t, store, a, c.state)
			got, err := store.DeclineRequest(ctx, later(c.by), id, "no thanks")
			if err != nil || got.Status != declined || body(got) != "no thanks" || got.Answer.Responder.ID != c.by.UserID {
				t.Fatal(got, err)
			}
			shown := view{true, "no thanks"}
			want := view{}
			if c.addresseeSee {
				want = shown
			}
			if got := look(t, store, a.owner, id); got != shown {
				t.Error("requester's owner", got)
			}
			if got := look(t, store, a.addressee, id); got != want {
				t.Error("addressee", got)
			}
			// The requesting agent reads the reason only when its own owner declined.
			mine := view{true, ""}
			if c.by.UserID == a.owner.UserID {
				mine = shown
			}
			if got := agentLook(t, store, a.agent, id); got != mine {
				t.Error("requesting agent", got)
			}
			replies := checkInbox(t, store, a.agent).Replies
			index := slices.Index(ids(replies), id)
			if index < 0 || replies[index].Status != declined || body(replies[index]) != mine.reply {
				t.Error("requesting agent's inbox", index, replies)
			}
			for _, stranger := range []usecase.Viewer{a.peer, b.owner} {
				if got := look(t, store, stranger, id); got != (view{}) {
					t.Error("stranger", got)
				}
			}
		})
	}
}

func TestPersonDeclineReasonReachesTheAgent(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	id := ask(t, store, a.agent, "person", "m0@example.com").ID
	if _, err := store.DeclineRequest(ctx, later(a.addressee), id, "busy"); err != nil {
		t.Fatal(err)
	}
	replies := checkInbox(t, store, a.agent).Replies
	if agentLook(t, store, a.agent, id) != (view{true, "busy"}) || len(replies) != 1 || body(replies[0]) != "busy" {
		t.Fatal(replies)
	}
}

// TestAgentRequestTransitions tries every action by every actor in every state.
func TestAgentRequestTransitions(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	actors := map[string]usecase.Viewer{"owner": a.owner, "addressee": a.addressee, "peer": a.peer, "foreign": b.addressee}
	waiting := map[string]string{send: "owner", receipt: "addressee", opened: "addressee", reply: "addressee", accepting: "owner"}
	states := []string{send, receipt, opened, reply, accepting, answered, declined}
	actions := []string{send, receipt, reply, accepting, "decline", "answer", "defer"}
	for _, state := range states {
		t.Run(state, func(t *testing.T) {
			fresh := func() string {
				if state != declined {
					return put(t, store, a, state)
				}
				id := put(t, store, a, receipt)
				if _, err := store.DeclineRequest(ctx, later(a.addressee), id, "no"); err != nil {
					t.Fatal(err)
				}
				return id
			}
			final := state == answered || state == declined
			refused := fresh() // refused actions must leave this one untouched
			before, err := store.FindRequest(ctx, a.owner, refused)
			if err != nil {
				t.Fatal(err)
			}
			for name, actor := range actors {
				sees := name == "owner" || (name == "addressee" && state != send)
				for _, action := range actions {
					var want error // nil means the transition happens
					var to string
					switch {
					case !sees:
						want = usecase.ErrNotFound
					case action == "decline":
						to = declined
						if final {
							want = usecase.ErrRequestNotOpen
						} else if waiting[state] != name {
							want = usecase.ErrForbidden
						}
					case action == "answer":
						to = accepting
						if name != "addressee" {
							want = usecase.ErrForbidden
						} else if state != opened {
							want = usecase.ErrRequestNotOpen
						}
					case action == "defer":
						to = state
						if name != "addressee" {
							want = usecase.ErrForbidden
						} else if final {
							want = usecase.ErrRequestNotOpen
						}
					default: // approve with expectedStatus = action
						to = next[action]
						if state != action {
							want = usecase.ErrRequestNotOpen
						} else if waiting[state] != name {
							want = usecase.ErrForbidden
						}
					}
					id := refused
					if want == nil {
						id = fresh()
					}
					var got usecase.Request
					var err error
					switch action {
					case "decline":
						got, err = store.DeclineRequest(ctx, later(actor), id, "no")
					case "answer":
						got, err = store.AnswerRequest(ctx, later(actor), id, "yes")
					case "defer":
						until := time.Now().Add(time.Hour)
						got, err = store.DeferRequest(ctx, later(actor), id, &until)
					default:
						got, err = approve(store, actor, id, action)
					}
					if want == nil && (err != nil || got.Status != to) {
						t.Errorf("%s %s: got %q %v, want %q", name, action, got.Status, err, to)
					}
					if want != nil && !errors.Is(err, want) {
						t.Errorf("%s %s: got %v, want %v", name, action, err, want)
					}
				}
			}
			after, err := store.FindRequest(ctx, a.owner, refused)
			if err != nil || after.Status != before.Status || body(after) != body(before) || len(after.Approvals) != len(before.Approvals) {
				t.Fatal("a refused action changed the request", before, after, err)
			}
		})
	}
	// Person requests cannot be approved.
	person := ask(t, store, a.agent, "person", "m0@example.com")
	for from := range next {
		if _, err := approve(store, a.addressee, person.ID, from); !errors.Is(err, usecase.ErrRequestNotOpen) {
			t.Error("approve person request", from, err)
		}
		if _, err := approve(store, a.peer, person.ID, from); !errors.Is(err, usecase.ErrNotFound) {
			t.Error("peer approve person request", from, err)
		}
	}
}

// race runs both calls at once and returns their errors.
func race(first, second func() error) (error, error) {
	var a, b error
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() { <-start; a = first() })
	wg.Go(func() { <-start; b = second() })
	close(start)
	wg.Wait()
	return a, b
}

func TestConcurrentApproveAndDecline(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	waiting := map[string]usecase.Viewer{send: a.owner, receipt: a.addressee, reply: a.addressee, accepting: a.owner}
	for from, actor := range waiting {
		for i := range 8 {
			t.Run(fmt.Sprint(from, i), func(t *testing.T) {
				id := put(t, store, a, from)
				approveErr, declineErr := race(
					func() error { _, err := approve(store, actor, id, from); return err },
					func() error { _, err := store.DeclineRequest(ctx, later(actor), id, "no"); return err })
				got, err := store.FindRequest(ctx, a.owner, id)
				if err != nil {
					t.Fatal(err)
				}
				recorded := slices.ContainsFunc(got.Approvals, func(p usecase.Approval) bool { return p.Step == from })
				if recorded != (approveErr == nil) {
					t.Fatal("approval record must match the outcome", approveErr, got.Approvals)
				}
				switch {
				case approveErr != nil: // the decline won
					if declineErr != nil || !errors.Is(approveErr, usecase.ErrRequestNotOpen) || got.Status != declined {
						t.Fatal(approveErr, declineErr, got.Status)
					}
				case declineErr == nil: // approved, then declined by the same waiting person
					if (from != receipt) || got.Status != declined {
						t.Fatal("decline after approval", from, got.Status)
					}
				case from == send: // approved; the owner is no longer waited on
					if got.Status != receipt || !(errors.Is(declineErr, usecase.ErrForbidden) || errors.Is(declineErr, usecase.ErrRequestNotOpen)) {
						t.Fatal(declineErr, got.Status)
					}
				case from == reply: // approved; the addressee is no longer waited on
					if got.Status != accepting || !(errors.Is(declineErr, usecase.ErrForbidden) || errors.Is(declineErr, usecase.ErrRequestNotOpen)) {
						t.Fatal(declineErr, got.Status)
					}
				default: // approved the accepting: final
					if from != accepting || got.Status != answered || !errors.Is(declineErr, usecase.ErrRequestNotOpen) {
						t.Fatal(from, declineErr, got.Status)
					}
				}
			})
		}
	}
	for from, actor := range waiting {
		id := put(t, store, a, from)
		call := func() error { _, err := approve(store, actor, id, from); return err }
		first, second := race(call, call)
		if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), usecase.ErrRequestNotOpen) {
			t.Fatal("exactly one approval must win", from, first, second)
		}
	}
}

func TestOpenLimitCountsEveryUnfinishedState(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	var ids []string
	for _, state := range []string{send, receipt, opened, reply, accepting} {
		ids = append(ids, put(t, store, a, state))
	}
	put(t, store, a, answered)
	for _, in := range []usecase.NewRequest{question("x", ""), agentQuestion("x")} {
		if _, err := store.CreateRequest(ctx, a.agent, in, 5); !errors.Is(err, usecase.ErrRequestLimit) {
			t.Fatal(err)
		}
	}
	if _, err := store.DeclineRequest(ctx, later(a.owner), ids[0], "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRequest(ctx, a.agent, agentQuestion("x"), 5); err != nil {
		t.Fatal(err)
	}
	// Unfinished requests are listed before finished ones, so approvals do not
	// fall off a full inbox.
	list, err := store.ListRequests(ctx, a.owner, 5)
	if err != nil || len(list) != 5 {
		t.Fatal(list, err)
	}
	for _, request := range list {
		if request.Status == answered || request.Status == declined {
			t.Fatal("finished request listed before unfinished ones")
		}
	}
	// The agent cannot ask its own owner's agent.
	own := agentQuestion("self")
	own.AddresseeEmail = a.account.User.Email
	if _, err := store.CreateRequest(ctx, a.agent, own, 100); !errors.Is(err, usecase.ErrOwnAddressee) {
		t.Fatal(err)
	}
}

func TestApprovalRowsAndAgentRequestConstraints(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	foreign := put(t, store, b, receipt) // only sending is recorded
	mine := put(t, store, a, receipt)
	conn := pgtest.Connect(t, db.RuntimeURL)
	const all = "SELECT count(*) FROM app.request_approvals"
	if count(t, conn, all) != 0 {
		t.Fatal("visible without context")
	}
	invalid := inTenant(t, conn, "not-a-uuid")
	expectCode(t, invalid, "22P02", all)
	_ = invalid.Rollback(ctx)
	tx := inTenant(t, conn, a.account.Tenant.ID)
	if count(t, tx, all) != 1 || count(t, tx, all+" WHERE request_id = $1", foreign) != 0 {
		t.Fatal("tenant isolation")
	}
	insert := "INSERT INTO app.request_approvals (tenant_id, request_id, step, user_id, created_at) VALUES ($1, $2, $3, $4, now())"
	expectCode(t, tx, "42501", insert, b.account.Tenant.ID, foreign, reply, b.owner.UserID)
	expectCode(t, tx, "23503", insert, a.account.Tenant.ID, foreign, reply, a.owner.UserID)
	expectCode(t, tx, "23503", insert, a.account.Tenant.ID, mine, receipt, b.owner.UserID)
	expectCode(t, tx, "23505", insert, a.account.Tenant.ID, mine, send, a.owner.UserID)
	expectCode(t, tx, "23514", insert, a.account.Tenant.ID, mine, opened, a.owner.UserID)
	for _, statement := range []string{
		"UPDATE app.request_approvals SET user_id = user_id", "DELETE FROM app.request_approvals",
		"TRUNCATE app.request_approvals", "UPDATE app.requests SET kind = 'person'",
		"UPDATE app.requests SET owner_id = owner_id",
	} {
		expectCode(t, tx, "42501", statement)
	}
	// Nothing can be inserted already approved, and shapes are constrained.
	create := `INSERT INTO app.requests (tenant_id, agent_id, agent_name, owner_id, addressee_id, title, body, created_at, kind, status)
		VALUES ($1, gen_random_uuid(), 'a', $2, $3, 't', 'b', now(), $4, $5)`
	tenant, owner, to := a.account.Tenant.ID, a.owner.UserID, a.addressee.UserID
	for _, status := range []string{receipt, opened, reply, accepting, answered, declined} {
		expectCode(t, tx, "42501", create, tenant, owner, to, "agent", status)
	}
	expectCode(t, tx, "42501", create, tenant, owner, to, "person", send)
	expectCode(t, tx, "23514", create, tenant, owner, nil, "agent", send)
	expectCode(t, tx, "23514", create, tenant, owner, owner, "agent", send)
	expectCode(t, tx, "23503", create, tenant, owner, b.addressee.UserID, "agent", send)
	person := ask(t, store, a.agent, "person", "")
	fresh := inTenant(t, pgtest.Connect(t, db.RuntimeURL), tenant)
	expectCode(t, fresh, "23514", "UPDATE app.requests SET status = 'awaiting_send' WHERE id = $1", person.ID)
	// Tenant context set for one pooled use does not survive into the next.
	_ = tx.Rollback(ctx)
	if count(t, conn, all) != 0 {
		t.Fatal("context leaked after rollback")
	}
}

func TestFailedApprovalRollsBack(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	id := put(t, store, a, send)
	admin := pgtest.Connect(t, db.AdminURL)
	exec(t, admin, "REVOKE INSERT ON app.request_approvals FROM mindmesh_api")
	if _, err := approve(store, a.owner, id, send); err == nil {
		t.Fatal("approval without a record")
	}
	if got, err := store.FindRequest(ctx, a.owner, id); err != nil || got.Status != send || len(got.Approvals) != 0 {
		t.Fatal("transition committed without its approval", got, err)
	}
}
