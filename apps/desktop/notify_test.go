package main

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"mindmesh.local/shared/api"
)

// pollServer guards the contract fake: polling runs on its own goroutine.
type pollServer struct {
	mu    sync.Mutex
	fake  *fakeRequests
	lists int
	hold  chan struct{} // when set, request lists block until closed
	held  chan struct{}
}

func (p *pollServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	hold := p.hold
	if r.URL.Path == "/v1/fast-track/requests" {
		p.lists++
	} else {
		hold = nil
	}
	p.mu.Unlock()
	if hold != nil {
		p.held <- struct{}{}
		<-hold
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fake.ServeHTTP(w, r)
}

func (p *pollServer) set(change func()) { p.mu.Lock(); change(); p.mu.Unlock() }
func (p *pollServer) count() int        { p.mu.Lock(); defer p.mu.Unlock(); return p.lists }

type notice struct{ title, body string }

func signedInPoller(t *testing.T, send notifier) (*App, *pollServer) {
	t.Helper()
	p := &pollServer{fake: newFakeRequests(), held: make(chan struct{}, 1)}
	a := connected(t, p)
	a.notify, a.pollEvery = send, 5*time.Millisecond
	t.Cleanup(func() { a.Logout() })
	return a, p
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
	}
}

func TestPollNotifiesOncePerRequestAndStateWithoutContent(t *testing.T) {
	sent := make(chan notice, 20)
	a, p := signedInPoller(t, func(_, title, body string) error { sent <- notice{title, body}; return nil })
	a.Login(api.LoginRequest{})
	next := func() notice {
		select {
		case n := <-sent:
			return n
		case <-time.After(5 * time.Second):
			t.Fatal("no notification")
			return notice{}
		}
	}
	quiet := func() {
		start := p.count()
		waitFor(t, func() bool { return p.count() >= start+3 })
		if len(sent) != 0 {
			t.Fatalf("unexpected notification: %+v", <-sent)
		}
	}
	if n := next(); !strings.HasPrefix(n.title, "Question from ") {
		t.Fatalf("person request: %+v", n)
	}
	quiet()

	me := fixtureSession().User.ID
	p.set(func() {
		p.fake.item.Kind = api.RequestKindAgent
		p.fake.item.Title, p.fake.item.Body = "SECRET-TITLE", "SECRET-BODY"
		p.fake.item.Requester.OwnerID, p.fake.item.Requester.OwnerName = requestID, "Maya"
		p.fake.item.Addressee = &api.Person{ID: me, Name: "Alex"}
		p.fake.item.Status = api.RequestAwaitingReceipt
	})
	if n := next(); n.title != "Request from Maya" || strings.Contains(n.body, "SECRET") {
		t.Fatalf("receipt: %+v", n)
	}
	quiet()
	p.set(func() { p.fake.item.Status = api.RequestOpen }) // the agent's turn
	quiet()
	p.set(func() {
		p.fake.item.Status = api.RequestAwaitingReply
		p.fake.item.Answer = &api.Answer{Body: "SECRET-REPLY", Responder: api.Person{ID: me, Name: "Alex"}, CreatedAt: time.Now()}
	})
	if n := next(); n.title != "Approve your reply to Maya" || strings.Contains(n.body, "SECRET") {
		t.Fatalf("reply: %+v", n)
	}
	quiet()
}

func TestNoticeOnlyForThePersonWaitedOn(t *testing.T) {
	r := api.Request{Kind: api.RequestKindAgent, Requester: api.Requester{OwnerID: "a", AgentName: "Agent"}, Addressee: &api.Person{ID: "b", Name: "Bo\nb"}}
	for status, who := range map[string]string{api.RequestAwaitingSend: "a", api.RequestAwaitingReceipt: "b", api.RequestAwaitingReply: "b", api.RequestAwaitingAcceptance: "a", api.RequestAnswered: "", api.RequestDeclined: ""} {
		r.Status = status
		for _, me := range []string{"a", "b", "c"} {
			if (noticeTitle(r, me) != "") != (me == who) {
				t.Errorf("%s for %s: %q", status, me, noticeTitle(r, me))
			}
		}
	}
	r.Status = api.RequestAwaitingAcceptance
	if got := noticeTitle(r, "a"); got != "Reply from Bob" {
		t.Error(got)
	}
}

func TestPollRetriesAFailedNotification(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	a, _ := signedInPoller(t, func(string, string, string) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return errors.New("no service")
		}
		return nil
	})
	a.Login(api.LoginRequest{})
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 2 })
}

func TestSignOutStopsPollingWithoutWaiting(t *testing.T) {
	sent := make(chan struct{}, 20)
	a, p := signedInPoller(t, func(string, string, string) error { sent <- struct{}{}; return nil })
	a.pollEvery = 50 * time.Millisecond
	if problem := a.Login(api.LoginRequest{}).Problem; problem != nil {
		t.Fatal(problem)
	}
	release := make(chan struct{})
	defer close(release)
	p.set(func() { p.hold = release }) // the next background list hangs
	select {
	case <-p.held:
	case <-time.After(5 * time.Second):
		t.Fatal("never polled")
	}
	for len(sent) > 0 {
		<-sent
	}
	done := make(chan Result, 1)
	go func() { done <- a.Logout() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("sign out waited for polling")
	}
	after := p.count()
	time.Sleep(200 * time.Millisecond)
	if p.count() != after || len(sent) != 0 {
		t.Fatal("polling continued after sign out")
	}
}

func TestRevokedSessionEndsPolling(t *testing.T) {
	a, p := signedInPoller(t, func(string, string, string) error { return nil })
	a.Login(api.LoginRequest{})
	p.set(func() { p.fake.fail = map[string]string{"GET /v1/fast-track/requests": api.CodeUnauthenticated} })
	waitFor(t, func() bool { return a.session.Load() == nil })
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" {
		t.Fatal("kept a revoked token")
	}
}

func TestSetNotifyWaitsForTheBridgeLock(t *testing.T) {
	a := NewApp()
	a.mu.Lock()
	done := make(chan struct{})
	go func() { a.setNotify(func(string, string, string) error { return nil }); close(done) }()
	select {
	case <-done:
		t.Fatal("set notify without the lock")
	case <-time.After(50 * time.Millisecond):
	}
	a.mu.Unlock()
	<-done
	if a.notify == nil {
		t.Fatal("not set")
	}
}

func TestHungNotificationKeepsOneSenderAndPolling(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	calls := make(chan struct{}, 20)
	a, p := signedInPoller(t, func(string, string, string) error { calls <- struct{}{}; <-release; return nil })
	a.Login(api.LoginRequest{})
	waitFor(t, func() bool { return len(calls) == 1 })
	for _, id := range []string{"b", "c"} { // more items while the send hangs
		p.set(func() { p.fake.item.ID = id + requestID[1:] })
		start := p.count()
		waitFor(t, func() bool { return p.count() >= start+3 })
	}
	if len(calls) != 1 {
		t.Fatalf("%d sends in flight", len(calls))
	}
}

func TestQueuedNoticeIsDroppedWhenItsSessionEnds(t *testing.T) {
	for name, end := range map[string]func(*App){
		"sign out":      func(a *App) { a.Logout() },
		"server change": func(a *App) { a.SetServer("not a url") },
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			titles := make(chan string, 20)
			a, p := signedInPoller(t, func(id, _, _ string) error { titles <- id; <-release; return nil })
			a.Login(api.LoginRequest{})
			<-titles // the first send hangs
			p.set(func() { p.fake.item.ID = "b" + requestID[1:] })
			waitFor(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.queue) == 1 })
			end(a)
			close(release)
			waitFor(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return !a.sending })
			if len(titles) != 0 {
				t.Fatal("showed a notice after the session ended: ", <-titles)
			}
		})
	}
}

func TestSetNotifyAfterSignInStillNotifies(t *testing.T) {
	a, _ := signedInPoller(t, nil)
	if problem := a.Login(api.LoginRequest{}).Problem; problem != nil {
		t.Fatal(problem)
	}
	sent := make(chan struct{}, 20)
	a.setNotify(func(string, string, string) error { sent <- struct{}{}; return nil })
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("never notified")
	}
}

func TestNoNoticeWhileDeferredInAnyState(t *testing.T) {
	later := time.Now().Add(time.Hour)
	r := api.Request{Kind: api.RequestKindAgent, Requester: api.Requester{OwnerID: "a"}, Addressee: &api.Person{ID: "b"}, DeferredUntil: &later}
	for _, status := range []string{api.RequestAwaitingReceipt, api.RequestOpen, api.RequestAwaitingReply} {
		r.Status = status
		if got := noticeTitle(r, "b"); got != "" {
			t.Errorf("%s: %q", status, got)
		}
	}
}
