package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/testidp"
)

// connectUnattended connects a person's tool at the address for runs nobody
// watches (docs/adr/0060).
func (h *harness) connectUnattended(t *testing.T, subject, email string) *mcp.ClientSession {
	t.Helper()
	token := h.idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Name: email, Audience: "codna-mcp"})
	client := mcp.NewClient(&mcp.Implementation{Name: "routine", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   h.server.URL + mcpserver.UnattendedPath,
		HTTPClient: &http.Client{Transport: &bearerTransport{token: token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect unattended: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// A run nobody watches reads all its person reads, and changes nothing
// anyone wrote: it writes its own pages in output and suggests the rest.
func TestAnUnattendedRunChangesNothingPeopleWrote(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	h.connect(t, "sub-erin", "erin@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	erin := actorFor(t, h, "erin@acme.test")

	ownWiki := createWith(t, h, dana, "ops", "Runbook", "Restart the worker.")
	erinsWiki := createWith(t, h, erin, "ops", "On call", "Erin is on call.")
	share(t, h, erin, erinsWiki.ID.String(), "dana@acme.test", domain.PermissionWrite)
	h.drain(t)

	run := h.connectUnattended(t, "sub-dana", "dana@acme.test")

	t.Run("it is told what it is", func(t *testing.T) {
		got := run.InitializeResult().Instructions
		if !strings.Contains(got, "unattended run") || !strings.Contains(got, "suggest_edit") || !strings.Contains(got, "Acme") {
			t.Errorf("instructions = %q", got)
		}
		var who struct {
			Kind       string `json:"kind"`
			Unattended bool   `json:"unattended"`
		}
		structured(t, run, "whoami", nil, &who)
		if who.Kind != "person" || !who.Unattended {
			t.Errorf("whoami = %+v", who)
		}
	})

	t.Run("its tools are an agent's", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := run.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		for _, want := range []string{"search", "get_document", "create_document", "suggest_edit", "put_question", "comment"} {
			if !slices.Contains(names, want) {
				t.Errorf("tools %v lack %s", names, want)
			}
		}
		for _, not := range []string{"share_document", "delete_document", "ingest_text", "create_automation", "write_sheet", "share_folder"} {
			if slices.Contains(names, not) {
				t.Errorf("tools offer %s", not)
			}
		}
		out, isErr := call(t, run, "delete_document", map[string]any{"document": ownWiki.ID.String()})
		if !isErr || !strings.Contains(out, "not for an unattended run") {
			t.Errorf("delete = %v %q", isErr, out)
		}
	})

	t.Run("it reads what its person reads", func(t *testing.T) {
		out, isErr := call(t, run, "get_document", map[string]any{"document": erinsWiki.ID.String()})
		if isErr || !strings.Contains(out, "Erin is on call") {
			t.Errorf("read = %v %q", isErr, out)
		}
	})

	t.Run("it changes no wiki page, its person's own included", func(t *testing.T) {
		for _, d := range []string{ownWiki.ID.String(), erinsWiki.ID.String()} {
			out, isErr := call(t, run, "update_document", map[string]any{"document": d, "content": "# Replaced\n\nGone."})
			if !isErr || !strings.Contains(out, "unattended run") {
				t.Errorf("update %s = %v %q", d, isErr, out)
			}
		}
		out, isErr := call(t, run, "create_document", map[string]any{"space": "wiki", "path": "ops", "title": "New", "content": "x"})
		if !isErr || !strings.Contains(out, "unattended run") {
			t.Errorf("create in wiki = %v %q", isErr, out)
		}
		out, isErr = call(t, run, "check_document", map[string]any{"document": ownWiki.ID.String(), "state": "checked"})
		if !isErr || !strings.Contains(out, "a check means a person looked") {
			t.Errorf("check = %v %q", isErr, out)
		}
	})

	t.Run("it writes its own pages in output, and suggests the rest", func(t *testing.T) {
		out, isErr := call(t, run, "create_document", map[string]any{"space": "output", "path": "reports", "slug": "monday", "title": "Monday", "content": "All quiet."})
		if isErr {
			t.Fatalf("create in output = %q", out)
		}
		out, isErr = call(t, run, "edit_document", map[string]any{"document": "output:reports/monday",
			"edits": []map[string]any{{"op": "replace", "old": "All quiet.", "new": "All quiet, again."}}})
		if isErr {
			t.Errorf("edit its own output page = %q", out)
		}
		out, isErr = call(t, run, "move_document", map[string]any{"document": "output:reports/monday", "to": "wiki:ops/monday"})
		if !isErr {
			t.Errorf("moved out of output = %q", out)
		}
		out, isErr = call(t, run, "suggest_edit", map[string]any{"document": erinsWiki.ID.String(), "reason": "The rota changed",
			"edits": []map[string]any{{"op": "replace", "old": "Erin is on call.", "new": "Dana is on call."}}})
		if isErr {
			t.Errorf("suggest on a wiki page = %q", out)
		}
	})

	t.Run("at /mcp the same person keeps all their rights", func(t *testing.T) {
		chat := h.connect(t, "sub-dana", "dana@acme.test")
		out, isErr := call(t, chat, "update_document", map[string]any{"document": ownWiki.ID.String(), "content": "# Runbook\n\nRestart the worker twice."})
		if isErr {
			t.Errorf("update at /mcp = %q", out)
		}
	})
}

func TestTheUnattendedAddressHasItsOwnMetadata(t *testing.T) {
	h := setup(t)
	resp, err := http.Get(h.server.URL + mcpserver.ResourceMetadataForUnattended)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var meta struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&meta) != nil ||
		meta.Resource != "http://codna.test/mcp/unattended" || len(meta.AuthorizationServers) != 1 {
		t.Errorf("status %d, metadata %+v", resp.StatusCode, meta)
	}
	// Without a token, it points at its own metadata.
	req, _ := http.NewRequest(http.MethodPost, h.server.URL+mcpserver.UnattendedPath, strings.NewReader("{}"))
	unauth, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized ||
		!strings.Contains(unauth.Header.Get("WWW-Authenticate"), mcpserver.ResourceMetadataForUnattended) {
		t.Errorf("status %d, challenge %q", unauth.StatusCode, unauth.Header.Get("WWW-Authenticate"))
	}
}
