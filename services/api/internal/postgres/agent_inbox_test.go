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

func checkInbox(t *testing.T, store *postgres.Store, agent usecase.AgentIdentity) usecase.AgentInbox {
	t.Helper()
	inbox, err := store.CheckInbox(ctx, agent, time.Now().Add(-usecase.ReplyWindow), usecase.AgentInboxLimit)
	if err != nil {
		t.Fatal(err)
	}
	return inbox
}

func ids(requests []usecase.Request) []string {
	result := []string{}
	for _, request := range requests {
		result = append(result, request.ID)
	}
	return result
}

// The addressee's agents see an agent request only from open, and may reply only
// while it is open.
func TestAddresseeAgentVisibilityAndReplies(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	sibling := addAgent(t, store, a.account, a.addressee.UserID)
	bystander := addAgent(t, store, a.account, a.peer.UserID)

	declinedFrom := func(state string) string {
		id := put(t, store, a, state)
		by := a.addressee
		if state == send || state == accepting {
			by = a.owner
		}
		if _, err := store.DeclineRequest(ctx, later(by), id, "no"); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, c := range []struct {
		name     string
		id       string
		incoming bool  // listed by check_inbox
		want     error // from reply_request
	}{
		{"awaiting_send", put(t, store, a, send), false, usecase.ErrNotFound},
		{"awaiting_receipt", put(t, store, a, receipt), false, usecase.ErrNotFound},
		{"open", put(t, store, a, opened), true, nil},
		{"awaiting_reply", put(t, store, a, reply), false, usecase.ErrRequestNotOpen},
		{"awaiting_acceptance", put(t, store, a, accepting), false, usecase.ErrRequestNotOpen},
		{"answered", put(t, store, a, answered), false, usecase.ErrRequestNotOpen},
		{"declined before sending", declinedFrom(send), false, usecase.ErrNotFound},
		{"declined before receipt", declinedFrom(receipt), false, usecase.ErrNotFound},
		{"declined when open", declinedFrom(opened), false, usecase.ErrRequestNotOpen},
		{"declined reply", declinedFrom(reply), false, usecase.ErrRequestNotOpen},
		{"declined acceptance", declinedFrom(accepting), false, usecase.ErrRequestNotOpen},
		{"person request", ask(t, store, a.agent, "person", "m0@example.com").ID, false, usecase.ErrNotFound},
		{"workspace request", ask(t, store, a.agent, "everyone", "").ID, false, usecase.ErrNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, agent := range []usecase.AgentIdentity{a.responder, sibling} {
				inbox := checkInbox(t, store, agent)
				if index := slices.Index(ids(inbox.Incoming), c.id); (index >= 0) != c.incoming {
					t.Fatal("incoming", c.incoming, index)
				} else if c.incoming && inbox.Incoming[index].Answer != nil {
					t.Fatal("open request with a reply")
				}
				if len(inbox.Replies) != 0 {
					t.Fatal("another agent's requests listed", inbox.Replies)
				}
				// get_request stays limited to the agent's own requests.
				if _, err := store.FindAgentRequest(ctx, agent, c.id); !errors.Is(err, usecase.ErrNotFound) {
					t.Fatal(err)
				}
			}
			// Everyone but the addressee's agents finds nothing, the requester included.
			for _, stranger := range []usecase.AgentIdentity{a.agent, bystander, b.responder, b.agent} {
				if slices.Contains(ids(checkInbox(t, store, stranger).Incoming), c.id) {
					t.Fatal("stranger listed the request")
				}
				if _, err := store.ReplyRequest(ctx, stranger, c.id, "x", time.Now()); !errors.Is(err, usecase.ErrNotFound) {
					t.Fatal("stranger reply", err)
				}
			}
			got, err := store.ReplyRequest(ctx, a.responder, c.id, "mine", time.Now())
			if !errors.Is(err, c.want) {
				t.Fatal(err, c.want)
			}
			if c.want != nil {
				return
			}
			if got.Status != reply || body(got) != "mine" || got.Answer.Responder.ID != a.addressee.UserID || got.DeferredUntil != nil {
				t.Fatal(got)
			}
			if _, err := store.ReplyRequest(ctx, sibling, c.id, "second", time.Now()); !errors.Is(err, usecase.ErrRequestNotOpen) {
				t.Fatal(err)
			}
			if look(t, store, a.addressee, c.id) != (view{true, "mine"}) || look(t, store, a.owner, c.id) != (view{true, ""}) ||
				agentLook(t, store, a.agent, c.id) != (view{true, ""}) {
				t.Fatal("draft visibility")
			}
		})
	}
}

func TestFirstAgentReplyWinsAndRevokedAgentsCannotReply(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a := newTeam(t, store, "alpha")
	agents := []usecase.AgentIdentity{a.responder}
	for range 4 {
		agents = append(agents, addAgent(t, store, a.account, a.addressee.UserID))
	}
	id := put(t, store, a, opened)
	results := make([]error, len(agents))
	var wg sync.WaitGroup
	for i, agent := range agents {
		wg.Go(func() { _, results[i] = store.ReplyRequest(ctx, agent, id, fmt.Sprint(i), time.Now()) })
	}
	wg.Wait()
	winner := -1
	for i, err := range results {
		switch {
		case err == nil && winner < 0:
			winner = i
		case !errors.Is(err, usecase.ErrRequestNotOpen):
			t.Fatal(err)
		}
	}
	if got, err := store.FindRequest(ctx, a.addressee, id); err != nil || winner < 0 || body(got) != fmt.Sprint(winner) {
		t.Fatal(winner, got, err)
	}

	// A person's decline and an agent's reply cannot both survive as a draft.
	for range 8 {
		id := put(t, store, a, opened)
		replyErr, declineErr := race(
			func() error { _, err := store.ReplyRequest(ctx, a.responder, id, "draft", time.Now()); return err },
			func() error { _, err := store.DeclineRequest(ctx, later(a.addressee), id, "no"); return err })
		if declineErr != nil || (replyErr != nil && !errors.Is(replyErr, usecase.ErrRequestNotOpen)) {
			t.Fatal(replyErr, declineErr)
		}
		if look(t, store, a.owner, id) != (view{true, "no"}) {
			t.Fatal("unapproved draft survived a decline")
		}
	}

	id = put(t, store, a, opened)
	if err := store.DeleteAgent(ctx, a.responder.TenantID, a.responder.OwnerID, a.responder.AgentID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReplyRequest(ctx, a.responder, id, "x", time.Now()); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal("revoked agent replied", err)
	}
	if look(t, store, a.addressee, id) != (view{true, ""}) {
		t.Fatal("revoked agent changed the request")
	}
}

func TestAgentInboxReplies(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a := newTeam(t, store, "alpha")
	empty := checkInbox(t, store, a.agent)
	if empty.Incoming == nil || empty.Replies == nil || len(empty.Incoming)+len(empty.Replies) != 0 {
		t.Fatal(empty)
	}
	for _, state := range []string{send, receipt, opened, reply, accepting} {
		put(t, store, a, state)
	}
	if got := checkInbox(t, store, a.agent).Replies; len(got) != 0 {
		t.Fatal("unfinished requests listed as replies", got)
	}
	old := put(t, store, a, answered)
	// Created and drafted long ago, but accepted only now: still a recent reply.
	slow := put(t, store, a, accepting)
	exec(t, admin, "UPDATE app.requests SET created_at = now() - interval '30 days', answered_at = now() - interval '20 days' WHERE id = $1", slow)
	person := ask(t, store, a.agent, "person", "")
	if _, err := store.AnswerRequest(ctx, later(a.peer), person.ID, "person answer"); err != nil {
		t.Fatal(err)
	}
	refused := put(t, store, a, send)
	if _, err := store.DeclineRequest(ctx, later(a.owner), refused, "reason"); err != nil {
		t.Fatal(err)
	}
	if _, err := approve(store, a.owner, slow, accepting); err != nil {
		t.Fatal(err)
	}
	exec(t, admin, "UPDATE app.request_approvals SET created_at = now() - interval '8 days' WHERE request_id = $1", old)

	before := count(t, admin, "SELECT count(*) FROM app.request_approvals")
	got := checkInbox(t, store, a.agent).Replies
	if !slices.Equal(ids(got), []string{slow, refused, person.ID}) {
		t.Fatal("newest first, within 7 days", ids(got), []string{slow, refused, person.ID})
	}
	if body(got[0]) != "draft" || body(got[1]) != "reason" || body(got[2]) != "person answer" || got[1].Status != declined {
		t.Fatal(got)
	}
	if again := checkInbox(t, store, a.agent).Replies; !slices.Equal(ids(again), ids(got)) ||
		count(t, admin, "SELECT count(*) FROM app.request_approvals") != before {
		t.Fatal("check_inbox changed something")
	}
	// Another agent of the same owner has its own replies only.
	other := addAgent(t, store, a.account, a.owner.UserID)
	if got := checkInbox(t, store, other); len(got.Replies)+len(got.Incoming) != 0 {
		t.Fatal(got)
	}
	// Both lists are capped, keeping the newest.
	var newest string
	for range usecase.AgentInboxLimit + 1 {
		newest = put(t, store, a, opened)
		done := ask(t, store, a.agent, "done", "")
		if _, err := store.AnswerRequest(ctx, later(a.peer), done.ID, "ok"); err != nil {
			t.Fatal(err)
		}
		// Keep within the open limit used by ask.
		if _, err := store.DeclineRequest(ctx, later(a.addressee), newest, "no"); err != nil {
			t.Fatal(err)
		}
	}
	var open []string
	for range usecase.AgentInboxLimit + 1 {
		open = append(open, put(t, store, a, opened))
	}
	full := checkInbox(t, store, a.responder)
	slices.Reverse(open)
	if !slices.Equal(ids(full.Incoming), open[:usecase.AgentInboxLimit]) {
		t.Fatal("incoming cap or order", len(full.Incoming))
	}
	if got := checkInbox(t, store, a.agent); len(got.Replies) != usecase.AgentInboxLimit {
		t.Fatal("replies cap", len(got.Replies))
	}
}
