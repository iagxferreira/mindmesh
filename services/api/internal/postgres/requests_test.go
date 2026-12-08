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

type team struct {
	account                usecase.Account
	owner, addressee, peer usecase.Viewer
	agent                  usecase.AgentIdentity
	responder              usecase.AgentIdentity // the addressee's agent
}

// newTeam registers a workspace with an agent owner and two more members.
func newTeam(t *testing.T, store *postgres.Store, slug string) team {
	t.Helper()
	account, err := store.RegisterTenant(ctx, newTenant(slug))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	result := team{account: account, owner: usecase.Viewer{TenantID: account.Tenant.ID, UserID: account.User.ID, Now: now}}
	for i, viewer := range []*usecase.Viewer{&result.addressee, &result.peer} {
		member, err := store.CreateMember(ctx, usecase.NewMember{
			TenantID: account.Tenant.ID, Name: fmt.Sprint("m", i), Email: fmt.Sprintf("m%d@example.com", i), PasswordHash: "h",
		})
		if err != nil {
			t.Fatal(err)
		}
		*viewer = usecase.Viewer{TenantID: account.Tenant.ID, UserID: member.ID, Now: now}
	}
	agent, err := store.CreateAgent(ctx, newAgent(account, "coder", now), 20)
	if err != nil {
		t.Fatal(err)
	}
	result.agent = usecase.AgentIdentity{TenantID: account.Tenant.ID, AgentID: agent.ID, OwnerID: account.User.ID}
	result.responder = addAgent(t, store, account, result.addressee.UserID)
	return result
}

func addAgent(t *testing.T, store *postgres.Store, account usecase.Account, ownerID string) usecase.AgentIdentity {
	t.Helper()
	in := newAgent(account, "responder", time.Now())
	in.OwnerID = ownerID
	agent, err := store.CreateAgent(ctx, in, 20)
	if err != nil {
		t.Fatal(err)
	}
	return usecase.AgentIdentity{TenantID: account.Tenant.ID, AgentID: agent.ID, OwnerID: ownerID}
}

func ask(t *testing.T, store *postgres.Store, agent usecase.AgentIdentity, title, to string) usecase.Request {
	t.Helper()
	request, err := store.CreateRequest(ctx, agent, question(title, to), 20)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func question(title, to string) usecase.NewRequest {
	return usecase.NewRequest{Kind: usecase.KindPerson, Title: title, Body: "b", AddresseeEmail: to, CreatedAt: time.Now()}
}

func titles(t *testing.T, store *postgres.Store, viewer usecase.Viewer) []string {
	t.Helper()
	list, err := store.ListRequests(ctx, viewer, 100)
	if err != nil {
		t.Fatal(err)
	}
	result := []string{}
	for _, request := range list {
		result = append(result, request.Title)
	}
	return result
}

func TestRequestVisibilityAndActions(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	everyone := ask(t, store, a.agent, "everyone", "")
	direct := ask(t, store, a.agent, "direct", "m0@example.com")
	if direct.Addressee == nil || direct.Addressee.ID != a.addressee.UserID || direct.AgentName != "coder" ||
		direct.Owner.ID != a.owner.UserID || direct.Status != "open" || direct.Answer != nil {
		t.Fatalf("%+v", direct)
	}
	if _, err := store.CreateRequest(ctx, a.agent, question("x", "nobody@example.com"), 20); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	for viewer, want := range map[usecase.Viewer][]string{
		a.owner: {"direct", "everyone"}, a.addressee: {"direct", "everyone"}, a.peer: {"everyone"}, b.owner: {},
	} {
		if got := titles(t, store, viewer); !slices.Equal(got, want) {
			t.Fatal(got, want)
		}
	}
	later := a.peer.Now.Add(time.Hour)
	// Non-addressee: invisible to peers, view-only for the agent's owner.
	for viewer, c := range map[usecase.Viewer]struct {
		id   string
		want error
	}{
		a.peer:  {direct.ID, usecase.ErrNotFound},
		a.owner: {direct.ID, usecase.ErrForbidden},
		b.owner: {everyone.ID, usecase.ErrNotFound},
	} {
		_, answerErr := store.AnswerRequest(ctx, viewer, c.id, "no")
		_, declineErr := store.DeclineRequest(ctx, viewer, c.id, "no")
		_, deferErr := store.DeferRequest(ctx, viewer, c.id, &later)
		_, clearErr := store.DeferRequest(ctx, viewer, c.id, nil)
		for _, err := range []error{answerErr, declineErr, deferErr, clearErr} {
			if !errors.Is(err, c.want) {
				t.Fatal(c.want, err)
			}
		}
	}
	if _, err := store.FindRequest(ctx, a.peer, direct.ID); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := store.FindRequest(ctx, b.owner, everyone.ID); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	// Deferral is private to the viewer and disappears once past.
	deferred, err := store.DeferRequest(ctx, a.peer, everyone.ID, &later)
	if err != nil || deferred.DeferredUntil == nil || !deferred.DeferredUntil.Equal(later) {
		t.Fatal(deferred, err)
	}
	if other, _ := store.FindRequest(ctx, a.addressee, everyone.ID); other.DeferredUntil != nil {
		t.Fatal("deferral leaked to another viewer")
	}
	if own, _ := store.FindAgentRequest(ctx, a.agent, everyone.ID); own.DeferredUntil != nil {
		t.Fatal("deferral shown to agent")
	}
	past := a.peer
	past.Now = later
	if got, _ := store.FindRequest(ctx, past, everyone.ID); got.DeferredUntil != nil {
		t.Fatal("past deferral shown")
	}
	if cleared, err := store.DeferRequest(ctx, a.peer, everyone.ID, nil); err != nil || cleared.DeferredUntil != nil {
		t.Fatal(cleared, err)
	}
	answered, err := store.DeclineRequest(ctx, a.addressee, direct.ID, "not now")
	if err != nil || answered.Status != "declined" || answered.Answer.Body != "not now" || answered.Answer.Responder.ID != a.addressee.UserID {
		t.Fatal(answered, err)
	}
	if _, err := store.AnswerRequest(ctx, a.addressee, direct.ID, "again"); !errors.Is(err, usecase.ErrRequestNotOpen) {
		t.Fatal(err)
	}
	if _, err := store.DeferRequest(ctx, a.addressee, direct.ID, &later); !errors.Is(err, usecase.ErrRequestNotOpen) {
		t.Fatal(err)
	}
	if got := titles(t, store, a.owner); !slices.Equal(got, []string{"everyone", "direct"}) {
		t.Fatal("open must come first", got)
	}
	// Agents see only what they created, and revocation keeps history.
	second, err := store.CreateAgent(ctx, newAgent(a.account, "other", time.Now()), 20)
	if err != nil {
		t.Fatal(err)
	}
	otherAgent := a.agent
	otherAgent.AgentID = second.ID
	for _, stranger := range []usecase.AgentIdentity{otherAgent, b.agent} {
		if _, err := store.FindAgentRequest(ctx, stranger, direct.ID); !errors.Is(err, usecase.ErrNotFound) {
			t.Fatal(err)
		}
	}
	if err := store.DeleteAgent(ctx, a.agent.TenantID, a.agent.OwnerID, a.agent.AgentID); err != nil {
		t.Fatal(err)
	}
	if got, err := store.FindRequest(ctx, a.addressee, direct.ID); err != nil || got.AgentName != "coder" {
		t.Fatal(got, err)
	}
	if _, err := store.CreateRequest(ctx, a.agent, question("x", ""), 20); !errors.Is(err, usecase.ErrUnauthenticated) {
		t.Fatal("revoked agent asked", err)
	}
	if teammates, err := store.ListTeammates(ctx, a.agent); err != nil || len(teammates) != 3 {
		t.Fatal(teammates, err)
	}
}

func TestFirstAnswerWinsAndOpenLimit(t *testing.T) {
	db := pgtest.New(t)
	store, admin := openStore(t, db.RuntimeURL), pgtest.Connect(t, db.AdminURL)
	a := newTeam(t, store, "alpha")
	request := ask(t, store, a.agent, "race", "")
	viewers := []usecase.Viewer{a.owner, a.addressee, a.peer}
	results := make(chan error, 9)
	var wg sync.WaitGroup
	for i := range cap(results) {
		wg.Go(func() {
			_, err := store.AnswerRequest(ctx, viewers[i%3], request.ID, fmt.Sprint(i))
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else if !errors.Is(err, usecase.ErrRequestNotOpen) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatal("winners", winners)
	}
	limited := make(chan error, 8)
	for range cap(limited) {
		wg.Go(func() {
			_, err := store.CreateRequest(ctx, a.agent, question("t", ""), 3)
			limited <- err
		})
	}
	wg.Wait()
	close(limited)
	for err := range limited {
		if err != nil && !errors.Is(err, usecase.ErrRequestLimit) {
			t.Fatal(err)
		}
	}
	// The answered request does not count toward the open limit.
	if count(t, admin, "SELECT count(*) FROM app.requests WHERE status = 'open'") != 3 {
		t.Fatal("limit exceeded")
	}
}

func TestRequestRowsAreTenantIsolated(t *testing.T) {
	db := pgtest.New(t)
	store := openStore(t, db.RuntimeURL)
	a, b := newTeam(t, store, "alpha"), newTeam(t, store, "bravo")
	foreign := ask(t, store, b.agent, "bravo", "")
	later := time.Now().Add(time.Hour)
	if _, err := store.DeferRequest(ctx, b.peer, foreign.ID, &later); err != nil {
		t.Fatal(err)
	}
	conn := pgtest.Connect(t, db.RuntimeURL)
	if count(t, conn, "SELECT count(*) FROM app.requests") != 0 || count(t, conn, "SELECT count(*) FROM app.request_deferrals") != 0 {
		t.Fatal("visible without context")
	}
	tx := inTenant(t, conn, a.account.Tenant.ID)
	if count(t, tx, "SELECT count(*) FROM app.requests") != 0 || count(t, tx, "SELECT count(*) FROM app.request_deferrals") != 0 {
		t.Fatal("foreign rows visible")
	}
	for _, statement := range []string{
		"UPDATE app.requests SET status = 'declined', answer_body = 'x', responder_id = owner_id, answered_at = now()",
		"UPDATE app.request_deferrals SET until = now()",
		"DELETE FROM app.request_deferrals",
	} {
		if tag := exec(t, tx, statement); tag.RowsAffected() != 0 {
			t.Fatal("affected foreign rows:", statement)
		}
	}
	insert := `INSERT INTO app.requests (tenant_id, agent_id, agent_name, owner_id, addressee_id, title, body, created_at)
		VALUES ($1, gen_random_uuid(), 'a', $2, $3, 't', 'b', now())`
	expectCode(t, tx, "42501", insert, b.account.Tenant.ID, b.owner.UserID, nil)
	expectCode(t, tx, "23503", insert, a.account.Tenant.ID, b.owner.UserID, nil)
	expectCode(t, tx, "23503", insert, a.account.Tenant.ID, a.owner.UserID, b.peer.UserID)
	deferral := "INSERT INTO app.request_deferrals (tenant_id, request_id, user_id, until) VALUES ($1, $2, $3, now())"
	expectCode(t, tx, "42501", deferral, b.account.Tenant.ID, foreign.ID, b.owner.UserID)
	expectCode(t, tx, "23503", deferral, a.account.Tenant.ID, foreign.ID, a.owner.UserID)
	for _, statement := range []string{
		"DELETE FROM app.requests", "UPDATE app.requests SET body = 'x'", "UPDATE app.requests SET addressee_id = NULL",
		"UPDATE app.requests SET tenant_id = tenant_id", "TRUNCATE app.requests",
	} {
		expectCode(t, tx, "42501", statement)
	}
}
