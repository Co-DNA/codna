package ratelimit_test

import (
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/ratelimit"
)

func TestALimitIsSoManyAMinuteForEachKey(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	l := ratelimit.New(3).WithClock(func() time.Time { return now })
	for i := range 3 {
		if wait := l.Take("ana"); wait != 0 {
			t.Fatalf("take %d waited %s", i+1, wait)
		}
	}
	now = now.Add(20 * time.Second)
	wait := l.Take("ana")
	if wait != 40*time.Second || ratelimit.Seconds(wait) != 40 {
		t.Fatalf("the fourth waits %s", wait)
	}
	if l.Take("ben") != 0 {
		t.Fatal("one key's limit held another back")
	}
	now = now.Add(40 * time.Second)
	if l.Take("ana") != 0 {
		t.Fatal("a new minute did not start")
	}
	if ratelimit.Seconds(200*time.Millisecond) != 1 || ratelimit.Seconds(1500*time.Millisecond) != 2 {
		t.Error("Retry-After is whole seconds, rounded up")
	}
}

func TestNoLimitIsANilLimiter(t *testing.T) {
	l := ratelimit.New(0)
	if l != nil || l.PerMinute() != 0 {
		t.Fatal("a limit of zero is a limiter")
	}
	for range 1000 {
		if l.Take("anyone") != 0 {
			t.Fatal("no limit held someone back")
		}
	}
}

func TestTheCallersAddress(t *testing.T) {
	for _, tc := range []struct {
		name, peer, forwarded, real, want string
	}{
		{"a direct caller is its own address, whatever it claims", "203.0.113.9:4411", "198.51.100.1", "198.51.100.1", "203.0.113.9"},
		{"behind one proxy, what the proxy wrote", "127.0.0.1:5000", "203.0.113.9", "", "203.0.113.9"},
		{"what the caller wrote sits to the left of it", "10.0.0.2:5000", "198.51.100.1, 203.0.113.9", "", "203.0.113.9"},
		{"behind two proxies, the first address that is not a proxy's", "127.0.0.1:5000", "198.51.100.1, 203.0.113.9, 10.30.0.5", "", "203.0.113.9"},
		{"a caller on the private network", "127.0.0.1:5000", "10.20.0.7, 10.30.0.5", "", "10.20.0.7"},
		{"a proxy that sets only X-Real-Ip", "127.0.0.1:5000", "", "203.0.113.9", "203.0.113.9"},
		{"a local caller, or a proxy that says nothing, has no address to limit by", "127.0.0.1:5000", "", "", ""},
		{"a header that is not an address", "127.0.0.1:5000", "unknown, 203.0.113.9", "", "203.0.113.9"},
		{"over IPv6", "[::1]:5000", "2001:db8::7", "", "2001:db8::7"},
	} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if tc.real != "" {
			r.Header.Set("X-Real-Ip", tc.real)
		}
		if got := ratelimit.Address(r); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Named, the proxies are the only addresses passed over: a caller on the
// private network behind one is counted under its own address, whatever it
// wrote in the header, and an address that is no proxy's is taken as it is.
func TestTheCallersAddressBehindNamedProxies(t *testing.T) {
	p := ratelimit.NewProxies([]netip.Prefix{netip.MustParsePrefix("10.30.0.5/32"), netip.MustParsePrefix("127.0.0.1/32")})
	for _, tc := range []struct {
		name, peer, forwarded, real, want string
	}{
		{"a caller on the private network, writing an address of its choosing", "10.30.0.5:5000", "198.51.100.1, 10.20.0.7", "", "10.20.0.7"},
		{"and another made up each time", "10.30.0.5:5000", "198.51.100.2, 10.20.0.7", "", "10.20.0.7"},
		{"behind two of them", "127.0.0.1:5000", "198.51.100.1, 203.0.113.9, 10.30.0.5", "", "203.0.113.9"},
		{"a peer on the private network that is no proxy", "10.20.0.7:5000", "198.51.100.1", "", "10.20.0.7"},
		{"a direct caller", "203.0.113.9:4411", "198.51.100.1", "", "203.0.113.9"},
		{"a proxy that sets only X-Real-Ip", "10.30.0.5:5000", "", "203.0.113.9", "203.0.113.9"},
		{"a proxy that says nothing", "10.30.0.5:5000", "", "", ""},
	} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if tc.real != "" {
			r.Header.Set("X-Real-Ip", tc.real)
		}
		if got := p.Address(r); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
