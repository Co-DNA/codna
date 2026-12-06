package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An instance that moved keeps answering agents at the address they were set
// up with: each address is told it is the resource, and nothing else is.
func TestAnAliasIsAnnouncedAsItself(t *testing.T) {
	s := &Server{cfg: Config{PublicURL: "https://codna.new.test/", OIDCIssuer: "https://id.test/realms/x",
		PublicURLAliases: []string{"https://old.example.test"}}}
	meta, guard := s.MetadataHandler(), s.Handler()

	for host, want := range map[string]string{
		"codna.new.test":    "https://codna.new.test",
		"OLD.example.test":  "https://old.example.test",
		"someone.else.test": "https://codna.new.test",
	} {
		r := httptest.NewRequest(http.MethodGet, ResourceMetadataForMCP, nil)
		r.Host = host
		w := httptest.NewRecorder()
		meta.ServeHTTP(w, r)
		var got struct {
			Resource string `json:"resource"`
		}
		if err := json.NewDecoder(w.Body).Decode(&got); err != nil || got.Resource != want+"/mcp" {
			t.Errorf("metadata at %s: resource %q (%v), want %s/mcp", host, got.Resource, err, want)
		}

		r = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		r.Host = host
		w = httptest.NewRecorder()
		guard.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), want+ResourceMetadataForMCP) {
			t.Errorf("no token at %s: %d %q, want 401 pointing at %s", host, w.Code, w.Header().Get("WWW-Authenticate"), want)
		}
	}
}

// A request that arrives on the machine's own loopback address is taken under
// a loopback name or the instance's own, and under no other. A proxy on the
// same machine arrives so, named for the instance; so does a web page's
// attack on a server on someone's own machine, named for the attacker.
func TestARequestOnLoopbackIsTakenOnlyUnderTheInstancesOwnName(t *testing.T) {
	s := &Server{cfg: Config{PublicURL: "https://kb.example.test/",
		PublicURLAliases: []string{"https://old.example.test:8443"}}}
	reached := 0
	guard := s.ownHost(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached++ }))

	loop := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 18080}
	loop6 := &net.TCPAddr{IP: net.ParseIP("::1"), Port: 18080}
	outside := &net.TCPAddr{IP: net.ParseIP("10.0.0.7"), Port: 8080}
	for _, tc := range []struct {
		name  string
		local net.Addr
		host  string
		taken bool
	}{
		{"its public name, from a proxy on the same machine", loop, "kb.example.test", true},
		{"its public name with a port", loop, "kb.example.test:443", true},
		{"its public name in another case", loop6, "KB.Example.Test", true},
		{"an alias", loop, "old.example.test", true},
		{"localhost", loop, "localhost:8080", true},
		{"a loopback address", loop, "127.0.0.1:18080", true},
		{"the IPv6 loopback address", loop6, "[::1]:18080", true},
		{"a name pointed at this machine by someone else", loop, "attacker.example", false},
		{"the same over IPv6", loop6, "attacker.example:8080", false},
		{"a name that only starts like its own", loop, "kb.example.test.attacker.example", false},
		{"any name, on an address that is not loopback", outside, "attacker.example", true},
		{"any name, where the address is not known", nil, "attacker.example", true},
	} {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		r.Host = tc.host
		if tc.local != nil {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, tc.local))
		}
		before := reached
		w := httptest.NewRecorder()
		guard.ServeHTTP(w, r)
		if taken := reached > before; taken != tc.taken || (!tc.taken && w.Code != http.StatusForbidden) {
			t.Errorf("%s (%s): taken %v with %d, want taken %v", tc.name, tc.host, taken, w.Code, tc.taken)
		}
	}
}
