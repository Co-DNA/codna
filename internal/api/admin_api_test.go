package api_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// fetch performs a request and returns the raw response, for endpoints that
// do not speak JSON -- the export archive.
func (c *client) fetch(path string) *http.Response {
	c.t.Helper()
	req, err := http.NewRequest("GET", srv.URL+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp
}

func TestStatusCountsWhatTheInstanceHolds(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	makeUser(t, "dana@codna.test", "Dana", testPassword)

	writeDoc(t, owner, "Keep")
	owner.do("DELETE", "/api/documents/"+writeDoc(t, owner, "Gone"), nil)
	createGroup(t, m, "Ops")

	status, out := m.do("GET", "/api/admin/status", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, out)
	}

	docs, _ := out["documents"].(map[string]any)
	wiki, _ := docs["wiki"].(map[string]any)
	if wiki["live"] != 1.0 || wiki["tombstoned"] != 1.0 {
		t.Errorf("documents.wiki = %v, want 1 live and 1 tombstoned", wiki)
	}
	// Every space is present even when empty, so a console does not have to
	// treat an absent key as zero.
	if _, ok := docs["raw"]; !ok {
		t.Error("documents.raw missing")
	}
	// People, not management; groups someone made, not Everyone.
	users, _ := out["users"].(map[string]any)
	if users["active"] != 2.0 {
		t.Errorf("users.active = %v, want 2", users["active"])
	}
	if out["groups"] != 1.0 {
		t.Errorf("groups = %v, want 1", out["groups"])
	}
	if out["instance_id"] != "test-instance-id" || out["org_name"] != "Acme" {
		t.Errorf("identity = %v / %v", out["instance_id"], out["org_name"])
	}
	outbox, _ := out["outbox"].(map[string]any)
	if _, ok := outbox["backlog"]; !ok {
		t.Error("outbox.backlog missing")
	}
	settings, _ := out["settings"].(map[string]any)
	if settings["storage_driver"] != "local" {
		t.Errorf("settings = %v", settings)
	}
	// Nothing in the status is worth stealing, but a secret would be.
	for _, key := range []string{"session_secret", "database_url", "typesense_api_key"} {
		if _, present := settings[key]; present {
			t.Errorf("settings leaks %q", key)
		}
	}
}

func TestStatusIsManagements(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@codna.test", "Dana")
	if status, _ := dana.do("GET", "/api/admin/status", nil); status != http.StatusForbidden {
		t.Errorf("a person read the status: %d", status)
	}
	if status, _ := managementClient(t).do("GET", "/api/admin/status", nil); status != http.StatusOK {
		t.Errorf("management could not read the status: %d", status)
	}
}

func TestDeadLettersAreListedAndRetried(t *testing.T) {
	setup(t)
	admin := managementClient(t)
	id := writeDoc(t, personClient(t, "owner@codna.test", "Owner"), "Doc")

	// An event the worker gave up on.
	ev, err := st.AppendEvent(context.Background(), sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: "document.updated", SubjectType: "document",
		Payload: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = id
	// Recorded the way the worker used to: each consumer's error text, which
	// can carry addresses. The list says which consumer failed, and no more.
	if _, err := st.Pool().Exec(context.Background(), "UPDATE events SET attempts = $2, last_error = E'indexer: index wiki:legal/acquisition-2027: typesense down\nlinkgraph: resolve ../hr/salaries: gone' WHERE id = $1", ev.ID, outbox.MaxAttempts); err != nil {
		t.Fatal(err)
	}

	status, out := admin.do("GET", "/api/admin/events/dead", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, out)
	}
	events, _ := out["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("dead events = %v, want 1", events)
	}
	first, _ := events[0].(map[string]any)
	if first["last_error"] != "indexer, linkgraph" {
		t.Errorf("last_error = %q, want only the consumers that failed", first["last_error"])
	}

	if status, _ := admin.do("POST", "/api/admin/events/"+ev.ID.String()+"/retry", nil); status != http.StatusNoContent {
		t.Fatalf("retry: status %d", status)
	}
	if _, out := admin.do("GET", "/api/admin/events/dead", nil); len(out["events"].([]any)) != 0 {
		t.Error("the event is still dead-lettered after a retry")
	}
	// Retrying an event that is still pending is a harmless reset; retrying
	// one that does not exist, or was processed, is not-found.
	if status, _ := admin.do("POST", "/api/admin/events/"+domain.NewID().String()+"/retry", nil); status != http.StatusNotFound {
		t.Errorf("retry of an unknown event: status %d, want 404", status)
	}
}

// Onboarding someone on an instance nobody has signed in to yet, and
// recovering a lost password, both need this. It signs the person out
// everywhere, or a reset would not actually lock the old holder out.
func TestManagementSetsAPassword(t *testing.T) {
	setup(t)
	admin := managementClient(t)
	dana := makeUser(t, "dana@codna.test", "Dana", testPassword)
	old := newClient(t)
	old.login("dana@codna.test", testPassword)

	if status, body := admin.do("POST", "/api/users/"+dana.ID.String()+"/password",
		map[string]string{"password": "short"}); status != http.StatusBadRequest {
		t.Errorf("a five-character password was accepted: %d %v", status, body)
	}
	if status, _ := admin.do("POST", "/api/users/"+dana.ID.String()+"/password",
		map[string]string{"password": "a-brand-new-long-password"}); status != http.StatusNoContent {
		t.Fatalf("set password: status %d", status)
	}

	if status, _ := old.do("GET", "/api/auth/me", nil); status != http.StatusUnauthorized {
		t.Errorf("the old session survived a password reset: %d", status)
	}
	fresh := newClient(t)
	fresh.login("dana@codna.test", "a-brand-new-long-password")

	// A person cannot do this to anyone, themselves included by this route.
	if status, _ := fresh.do("POST", "/api/users/"+dana.ID.String()+"/password",
		map[string]string{"password": "another-long-password-here"}); status != http.StatusForbidden {
		t.Errorf("a person reset a password through management's route: %d", status)
	}

	// An account that signs in through the identity provider is never given a
	// password by a token: that would be a way to sign in as its owner.
	sso, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil),
		"sso@codna.test", "SSO", "")
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := admin.do("POST", "/api/users/"+sso.ID.String()+"/password",
		map[string]string{"password": "a-brand-new-long-password"}); status != http.StatusBadRequest {
		t.Errorf("a token gave an SSO-only account a password: %d", status)
	}
}

// A person's export is what they can read, as an archive of markdown. It is
// the only export the API makes.
func TestExportStreamsWhatThePersonCanRead(t *testing.T) {
	setup(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "ops", "title": "Deploy Runbook", "content": "# Deploy Runbook\n\nSteps.\n",
	})
	other := personClient(t, "other@codna.test", "Other")
	writeDoc(t, other, "Not Theirs")

	resp := owner.fetch("/api/me/export?with_history=true")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/gzip" {
		t.Errorf("content-type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "codna-export-") {
		t.Errorf("content-disposition = %q", cd)
	}

	files := map[string]string{}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		data, _ := io.ReadAll(tr)
		files[h.Name] = string(data)
	}

	body, ok := files["wiki/ops/deploy-runbook.md"]
	if !ok {
		t.Fatalf("the document is not in the archive; files: %v", keys(files))
	}
	if !strings.Contains(body, "Steps.") {
		t.Errorf("document body = %q", body)
	}
	if _, ok := files["_codna/history/"]; ok {
		t.Error("a directory was archived as a file")
	}

	var manifest struct {
		ExportedBy string `json:"exported_by"`
		Scope      struct {
			Complete bool `json:"complete"`
		} `json:"scope"`
	}
	if err := json.Unmarshal([]byte(files["codna-manifest.json"]), &manifest); err != nil {
		t.Fatalf("manifest: %v (%q)", err, files["codna-manifest.json"])
	}
	// A person's slice, and it says so.
	if manifest.Scope.Complete || manifest.ExportedBy != "owner@codna.test" {
		t.Errorf("manifest = %+v, want an incomplete export by the owner", manifest)
	}
	if _, ok := files["wiki/not-theirs.md"]; ok {
		t.Error("the export holds another person's document")
	}
}

// Nobody exports everything through the API: management is refused, like
// every content route, and the old admin path is gone.
func TestNoExportOfEverythingOverTheAPI(t *testing.T) {
	setup(t)
	m := managementClient(t)
	for _, path := range []string{"/api/me/export", "/api/admin/export"} {
		resp := m.fetch(path)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("management exported through %s", path)
		}
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
