package main

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"mindmesh.local/shared/api"
	"mindmesh.local/shared/client"
)

const pollInterval = 10 * time.Second

// notifier shows one OS notification. main.go supplies the Wails runtime.
type notifier func(id, title, body string) error

// queuedNotice waits for the sender on behalf of one session.
type queuedNotice struct {
	lease      *sessionLease
	key, title string
}

// setNotify enables notifications, including for a session already signed in.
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

// pollOnce never holds mu while waiting for the server and never waits for the
// notification service, so neither can stall sign out or the next poll.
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
	for _, r := range inbox.Items {
		key := a.userID + "/" + r.ID + "/" + r.Status
		if title := noticeTitle(r, a.userID); title != "" && !a.notified[key] {
			a.notified[key] = true
			a.queue = append(a.queue, queuedNotice{lease, key, title})
		}
	}
	if !a.sending && len(a.queue) > 0 {
		a.sending = true
		go a.sendQueued()
	}
	a.mu.Unlock()
}

// sendQueued is the only sender, so a stalled notification service holds one
// goroutine at most. Notices of an ended session are dropped; those and failed
// sends are forgotten, so that a later poll queues them again.
func (a *App) sendQueued() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for len(a.queue) > 0 {
		next, send := a.queue[0], a.notify
		a.queue = a.queue[1:]
		if next.lease.ctx.Err() != nil {
			delete(a.notified, next.key)
			continue
		}
		a.mu.Unlock()
		err := send(next.key, next.title, "Open Mindmesh to review it.")
		a.mu.Lock()
		if err != nil {
			delete(a.notified, next.key)
		}
	}
	a.sending = false
}

// noticeTitle is empty unless the request waits on this person. It names the
// sender and never includes the request's title, body or reply.
func noticeTitle(r api.Request, me string) string {
	if r.DeferredUntil != nil && r.DeferredUntil.After(time.Now()) {
		return ""
	}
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
		(r.Addressee == nil || addressee):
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
