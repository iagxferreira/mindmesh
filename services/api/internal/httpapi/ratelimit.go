package httpapi

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"mindmesh.local/shared/api"
)

const (
	rateWindow = time.Minute
	maxClients = 10_000
)

// limiter is a process-local fixed window per client with bounded memory.
type limiter struct {
	limit int
	now   func() time.Time

	mu      sync.Mutex
	reset   time.Time
	clients map[string]int
}

func newLimiter(limit int, now func() time.Time) *limiter {
	return &limiter{limit: limit, now: now, clients: map[string]int{}}
}

// allow reports whether the client may proceed, else how long until it may.
func (l *limiter) allow(client string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !now.Before(l.reset) {
		l.reset = now.Add(rateWindow)
		clear(l.clients)
	}
	if _, known := l.clients[client]; !known && len(l.clients) >= maxClients {
		client = "overflow"
	}
	if l.clients[client] >= l.limit {
		return false, l.reset.Sub(now)
	}
	l.clients[client]++
	return true, 0
}

// clientKey uses the transport peer only; forwarding headers are spoofable.
// IPv6 clients are grouped by /64.
func clientKey(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	address = address.Unmap()
	if address.Is6() {
		prefix, _ := address.Prefix(64)
		return prefix.String()
	}
	return address.String()
}

func (s *server) limit(l *limiter, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := l.allow(clientKey(r.RemoteAddr)); !ok {
			writeRateLimited(w, wait)
			return
		}
		next(w, r)
	})
}

func writeRateLimited(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeError(w, http.StatusTooManyRequests, api.CodeRateLimited, "Too many attempts. Try again later.", nil)
}
