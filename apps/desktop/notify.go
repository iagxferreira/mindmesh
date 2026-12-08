package main

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

const (
	pollInterval = 10 * time.Second
	sendTimeout  = 5 * time.Second
)

// notifier shows one OS notification. main.go supplies the Wails runtime.
type notifier func(id, title, body string) error

// setNotify enables polling for sessions started afterwards.
func (a *App) setNotify(send notifier) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.notify = send
}

// poll lists requests for one session, independently of the webview, so that a
// minimized window still notifies. It ends when the session's lease does.
func (a *App) poll(lease *sessionLease, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-lease.ctx.Done():
			return
		case <-ticker.C:
			a.pollOnce(lease)
		}
	}
}

// pollOnce never holds mu while waiting for the server or the notification
// service, so it cannot stall sign out or any other action.
func (a *App) pollOnce(lease *sessionLease) {
	a.mu.Lock()
	if a.session.Load() != lease || !a.signedIn() || a.notify == nil {
		a.mu.Unlock()
		return
	}
	c, token := a.client, a.token
	a.mu.Unlock()

	inbox, err := c.Inbox(lease.ctx, token)

	a.mu.Lock()
	if a.session.Load() != lease {
		a.mu.Unlock()
		return
	}
	if err != nil {
		var problem *client.APIError
		if errors.As(err, &problem) {
			a.protectedFailure(err) // ends a revoked session
		}
		a.mu.Unlock()
		return
	}
	due := map[string]string{} // key to title
	for _, r := range inbox.Items {
		key := a.userID + "/" + r.ID + "/" + r.Status
		if title := noticeTitle(r, a.userID); title != "" && !a.notified[key] {
			a.notified[key] = true
			due[key] = title
		}
	}
	send := a.notify
	a.mu.Unlock()

	for key, title := range due {
		a.deliver(lease, send, key, title)
	}
}

// deliver waits for one notification only as long as the timeout and the lease
// allow. A send that hangs stays marked, so it is not started again; one that
// fails, however late, is retried.
func (a *App) deliver(lease *sessionLease, send notifier, key, title string) {
	forget := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.notified, key) // not shown, so try again later
	}
	if lease.ctx.Err() != nil {
		forget()
		return
	}
	timeout := time.NewTimer(a.sendTimeout)
	defer timeout.Stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if send(key, title, "Open Mindmesh to review it.") != nil {
			forget()
		}
	}()
	select {
	case <-done:
	case <-timeout.C:
	case <-lease.ctx.Done():
	}
}

// noticeTitle is empty unless the request waits on this person. It names the
// sender and never includes the request's title, body or reply.
func noticeTitle(r api.Request, me string) string {
	owner := r.Requester.OwnerID == me
	addressee := r.Addressee != nil && r.Addressee.ID == me
	switch {
	case r.Status == api.RequestAwaitingSend && owner:
		return "Approve sending: " + plainName(r.Requester.AgentName)
	case r.Status == api.RequestAwaitingReceipt && addressee:
		return "Request from " + plainName(r.Requester.OwnerName)
	case r.Status == api.RequestAwaitingReply && addressee:
		return "Approve your reply to " + plainName(r.Requester.OwnerName)
	case r.Status == api.RequestAwaitingAcceptance && owner && r.Addressee != nil:
		return "Reply from " + plainName(r.Addressee.Name)
	case r.Status == api.RequestOpen && r.Kind == api.RequestKindPerson &&
		(r.Addressee == nil || addressee) &&
		(r.DeferredUntil == nil || !r.DeferredUntil.After(time.Now())):
		return "Question from " + plainName(r.Requester.OwnerName)
	}
	return ""
}

// plainName keeps a user-chosen name to one short line.
func plainName(name string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name))
	if len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return string(runes)
}
