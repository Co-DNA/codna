package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/version"
)

// A model connected to two CoDNA instances -- one per employer, say -- sees two servers
// named "codna". The title and the instructions are what tell it whose
// documents it is reading.
func TestTheServerSaysWhoseKnowledgeBaseItIs(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	init := session.InitializeResult()
	if init == nil {
		t.Fatal("no initialize result on the session")
	}
	if !strings.Contains(init.ServerInfo.Title, "Acme") {
		t.Errorf("title = %q, want the organisation's name in it", init.ServerInfo.Title)
	}
	if !strings.HasPrefix(init.Instructions, "This is Acme's knowledge base") {
		t.Errorf("instructions do not open with whose knowledge base this is: %q",
			firstLine(init.Instructions))
	}
	// The version was hard-coded "0.1.0" for a while, which would have had
	// every release introduce itself as the first one.
	if init.ServerInfo.Version != version.Version {
		t.Errorf("version = %q, want the build's %q", init.ServerInfo.Version, version.Version)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
