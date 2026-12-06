// Package ratelimit caps how often one caller may come through a door: a
// caller's address at the doors that need no sign-in, a person at the ones
// that cost something (uploads, calls to a model).
//
// A limit is so many a minute, counted a minute at a time, and held in the
// process: one instance is one process, and a limit that resets when it
// restarts is still a limit. It is a brake on a loop or a guesser, not an
// account of use; what a model costs is budgeted elsewhere.
package ratelimit

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Limiter allows each key so many events a minute. A nil Limiter allows
// everything, which is how a limit of zero is switched off.
type Limiter struct {
	perMinute int
	now       func() time.Time

	mu      sync.Mutex
	windows map[string]*window
}

type window struct {
	start time.Time
	count int
}

// New is a limiter of perMinute events a minute for each key, or nil, which
// limits nothing, when perMinute is zero or less.
func New(perMinute int) *Limiter {
	if perMinute <= 0 {
		return nil
	}
	return &Limiter{perMinute: perMinute, now: time.Now, windows: map[string]*window{}}
}

// WithClock makes the limiter tell the time by now, for tests.
func (l *Limiter) WithClock(now func() time.Time) *Limiter {
	if l != nil {
		l.now = now
	}
	return l
}

// PerMinute is the limit, or 0 for none.
func (l *Limiter) PerMinute() int {
	if l == nil {
		return 0
	}
	return l.perMinute
}

// Take counts one event for key, or answers how long until the next may
// come: zero means it was counted and may go ahead.
func (l *Limiter) Take(key string) time.Duration {
	if l == nil {
		return 0
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.windows[key]
	if w == nil || now.Sub(w.start) >= time.Minute {
		// Old windows are swept when there are many, so a flood of keys
		// (addresses, mostly) cannot grow the map without end.
		if len(l.windows) > 20000 {
			for k, old := range l.windows {
				if now.Sub(old.start) >= time.Minute {
					delete(l.windows, k)
				}
			}
		}
		l.windows[key] = &window{start: now, count: 1}
		return 0
	}
	if w.count >= l.perMinute {
		return w.start.Add(time.Minute).Sub(now)
	}
	w.count++
	return 0
}

// Seconds is wait as a Retry-After header says it: whole seconds, at least
// one.
func Seconds(wait time.Duration) int {
	s := int((wait + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

// Address is where a request came from, for limiting by it, with no proxies
// named: Proxies{}.Address.
func Address(r *http.Request) string { return Proxies{}.Address(r) }

// Proxies are the proxies in front of CoDNA, as the operator names them
// (CODNA_TRUSTED_PROXIES). The zero value names none, and then every address
// on this machine or a private network is taken for a proxy.
type Proxies struct {
	named []netip.Prefix
}

// NewProxies names the proxies in front of CoDNA: their addresses or ranges.
func NewProxies(named []netip.Prefix) Proxies { return Proxies{named: named} }

// proxy reports an address one of these proxies sends from.
func (p Proxies) proxy(addr string) bool {
	if len(p.named) == 0 {
		return private(addr)
	}
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, n := range p.named {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// Address is where a request came from, for limiting by it.
//
// The peer's own address is the only one that cannot be made up, so it is
// used as it is unless the peer is a proxy. Then the proxy's X-Forwarded-For
// is read from the right, the end proxies write, and the first address that
// is not itself a proxy's is the caller's: whatever a caller put in the
// header themselves sits to the left of it.
//
// With no proxies named, a proxy is any address on this machine or a private
// network, which is how CoDNA is served; the first address from the right
// that is not a private one is the caller's, and if every address is
// private, the caller is on the private network too and the leftmost is the
// best there is. A caller on the private network behind a proxy that adds to
// the header rather than replacing it can then choose the address it is
// counted under; naming the proxies closes that, since only their addresses
// are passed over.
//
// It is "" when the peer is a proxy and no header speaks for anyone else: the
// operator's own script or test, or a proxy that reports nothing. Limiting by
// the peer's address then would count every caller behind that proxy as one
// and hold them all back together, so such a request is not limited by
// address at all.
func (p Proxies) Address(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	if !p.proxy(peer) {
		return peer
	}
	fwd := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(fwd) - 1; i >= 0; i-- {
		a := strings.TrimSpace(fwd[i])
		if a != "" && net.ParseIP(a) != nil && !p.proxy(a) {
			return a
		}
	}
	if len(p.named) == 0 {
		for _, a := range fwd {
			if a = strings.TrimSpace(a); net.ParseIP(a) != nil {
				return a
			}
		}
	}
	if a := strings.TrimSpace(r.Header.Get("X-Real-Ip")); net.ParseIP(a) != nil {
		return a
	}
	return ""
}

// private reports an address on this machine or a private network: where a
// proxy in front of CoDNA is.
func private(addr string) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}
