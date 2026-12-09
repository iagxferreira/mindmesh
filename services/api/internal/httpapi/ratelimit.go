package httpapi

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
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

// Admit implements usecase.AgentThrottle.
func (l *limiter) Admit(agentID string) (bool, time.Duration) { return l.allow(agentID) }

// release returns an attempt that turned out not to count.
func (l *limiter) release(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, known := l.clients[client]; !known {
		client = "overflow"
	}
	if l.clients[client] > 0 {
		l.clients[client]--
	}
}

// clientKey keys one address, with or without a port. IPv6 clients are grouped
// by /64.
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

// ParseTrustedProxies reads a comma-separated list of IP addresses and CIDR
// prefixes. An empty list trusts no proxy.
func ParseTrustedProxies(list string) ([]netip.Prefix, error) {
	if strings.TrimSpace(list) == "" {
		return nil, nil
	}
	var proxies []netip.Prefix
	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			address, err := netip.ParseAddr(entry)
			if err != nil || address.Zone() != "" {
				return nil, fmt.Errorf("%q is not an IP address or CIDR", entry)
			}
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
		// Addresses are matched unmapped, so IPv4-mapped prefixes are too.
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		if prefix.Bits() == 0 {
			return nil, fmt.Errorf("%q would trust every address", entry)
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func (s *server) trusted(address netip.Addr) bool {
	address = address.Unmap().WithZone("")
	return slices.ContainsFunc(s.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(address) })
}

// client is the rate limit key for a request. X-Forwarded-For is read only when
// the transport peer is a trusted proxy; anyone else could spoof it.
func (s *server) client(r *http.Request) string {
	peer := clientKey(r.RemoteAddr)
	direct, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !s.trusted(direct.Addr()) {
		return peer
	}
	// Proxies append, so read from the right. Everything left of the first
	// untrusted address is the client's own claim and is ignored.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for _, hop := range slices.Backward(hops) {
		address, err := netip.ParseAddr(strings.TrimSpace(hop))
		if err != nil || address.Zone() != "" {
			return peer
		}
		if !s.trusted(address) {
			return clientKey(address.String())
		}
	}
	return peer
}

func (s *server) limit(l *limiter, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := l.allow(s.client(r)); !ok {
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
