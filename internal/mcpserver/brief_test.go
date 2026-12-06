package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

type briefAnswer struct {
	For   string `json:"for"`
	About string `json:"about"`
	Holds *struct {
		Wiki    int64 `json:"wiki"`
		Raw     int64 `json:"raw"`
		Output  int64 `json:"output"`
		Folders []struct {
			Folder string `json:"folder"`
			Pages  int64  `json:"pages"`
		} `json:"folders"`
	} `json:"holds"`
	Waiting *struct {
		Questions int `json:"questions"`
		Comments  int `json:"comments"`
	} `json:"waiting"`
	Changed    []briefPage `json:"changed"`
	Pages      []briefPage `json:"pages"`
	Sources    []briefPage `json:"sources"`
	Reports    []briefPage `json:"reports"`
	LinkedFrom []briefPage `json:"linked_from"`
}

type briefPage struct {
	Address string `json:"address"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// With no subject, a brief says what the caller can read, folder by folder,
// what waits on them, and what changed lately: of their own and what was
// shared with them, and nothing of anyone else's.
func TestABriefSaysWhereThingsStand(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	nino := h.connect(t, "sub-nino", "nino@acme.test")
	danaActor := actorFor(t, h, "dana@acme.test")
	ninoActor := actorFor(t, h, "nino@acme.test")

	create(t, h, danaActor, "sales", "Pricing")
	create(t, h, danaActor, "sales", "Discounts")
	create(t, h, danaActor, "ops", "Deploy runbook")
	create(t, h, danaActor, "", "Start here")
	create(t, h, ninoActor, "hr", "Salaries")

	structured(t, nino, "put_question", map[string]any{
		"to": []string{"dana@acme.test"}, "text": "Ship on Friday?",
		"answers": []map[string]any{{"label": "Yes"}, {"label": "No"}},
	}, &struct{}{})

	var got briefAnswer
	structured(t, dana, "brief", nil, &got)
	if !strings.Contains(got.For, "dana@acme.test") || got.About != "" {
		t.Errorf("for %q, about %q", got.For, got.About)
	}
	if got.Holds == nil || got.Holds.Wiki != 4 {
		t.Fatalf("holds = %+v, want 4 wiki pages: dana's own and none of nino's", got.Holds)
	}
	if len(got.Holds.Folders) != 2 || got.Holds.Folders[0].Folder != "wiki:sales" || got.Holds.Folders[0].Pages != 2 ||
		got.Holds.Folders[1].Folder != "wiki:ops" {
		t.Errorf("folders = %+v, want sales (2) then ops (1)", got.Holds.Folders)
	}
	if got.Waiting == nil || got.Waiting.Questions != 1 {
		t.Errorf("waiting = %+v, want the one question put to dana", got.Waiting)
	}
	if len(got.Changed) != 4 || got.Changed[0].Title != "Start here" {
		t.Errorf("changed = %+v, want dana's four pages, the newest first", got.Changed)
	}
	for _, p := range got.Changed {
		if p.Title == "Salaries" {
			t.Errorf("a brief listed a page private to someone else: %+v", p)
		}
	}

	said, isErr := call(t, dana, "brief", nil)
	if isErr || !strings.Contains(said, "sales (2)") || !strings.Contains(said, "1 question") {
		t.Errorf("brief said %q", said)
	}
}

// On a subject, a brief lists the wiki's pages on it first, then raw and
// output, and what links to the best page -- of what the caller can read.
func TestABriefOnASubject(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	nino := h.connect(t, "sub-nino", "nino@acme.test")
	danaActor := actorFor(t, h, "dana@acme.test")
	ninoActor := actorFor(t, h, "nino@acme.test")

	refunds := createWith(t, h, danaActor, "billing", "Refunds", "How refunds for annual plans are handled.")
	createWith(t, h, danaActor, "support", "Support handbook",
		"See [Refunds](../billing/refunds.md) for what to tell a customer.")
	createWith(t, h, ninoActor, "finance", "Refunds ledger", "Refunds paid this year, private to nino.")
	if _, isErr := call(t, dana, "ingest_text", map[string]any{
		"title": "Email about refunds", "content": "A customer asked about refunds on an annual plan.",
	}); isErr {
		t.Fatal("ingest_text failed")
	}
	h.drain(t)

	var got briefAnswer
	structured(t, dana, "brief", map[string]any{"about": "refunds"}, &got)
	if len(got.Pages) == 0 || got.Pages[0].Address != refunds.Address.String() {
		t.Fatalf("pages = %+v, want %s first", got.Pages, refunds.Address)
	}
	for _, p := range got.Pages {
		if p.Title == "Refunds ledger" {
			t.Errorf("a brief found a page private to someone else: %+v", p)
		}
	}
	if len(got.Sources) != 1 || got.Sources[0].Title != "Email about refunds" {
		t.Errorf("sources = %+v, want the email in raw", got.Sources)
	}
	if len(got.LinkedFrom) != 1 || got.LinkedFrom[0].Title != "Support handbook" {
		t.Errorf("linked_from = %+v, want the handbook that links to Refunds", got.LinkedFrom)
	}
	if got.Holds != nil || got.Waiting != nil {
		t.Errorf("a brief on a subject also said where things stand: %+v %+v", got.Holds, got.Waiting)
	}

	// Nothing on a subject is said plainly, with every list empty and not null.
	said, isErr := call(t, nino, "brief", map[string]any{"about": "zeppelins"})
	if isErr || !strings.Contains(said, "Nothing here is about") || !strings.Contains(said, "rather than guess") {
		t.Errorf("a brief on nothing said %q", said)
	}
}

// What a caller is told on connect ends with what is particular to it: who
// it acts for, what it can read, what waits. An agent is told what was shared
// with it, and of no inbox.
func TestTheInstructionsEndWithTheConnection(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	h.connect(t, "sub-nino", "nino@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	nino := actorFor(t, h, "nino@acme.test")
	pricing := create(t, h, dana, "sales", "Pricing")
	create(t, h, dana, "sales", "Discounts")
	create(t, h, nino, "hr", "Salaries")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	share(t, h, dana, pricing.ID.String(), "agent:bot", domain.PermissionRead)

	told := h.connect(t, "sub-dana", "dana@acme.test").InitializeResult().Instructions
	_, about, found := strings.Cut(told, "This connection, as of when you connected: ")
	if !found {
		t.Fatalf("the instructions say nothing of the connection:\n%s", told)
	}
	for _, want := range []string{"you act for dana@acme.test", "2 pages in the wiki", "sales (2)", "brief"} {
		if !strings.Contains(about, want) {
			t.Errorf("the connection part lacks %q:\n%s", want, about)
		}
	}
	if strings.Contains(about, "hr") || strings.Contains(about, "Waiting on them") {
		t.Errorf("the connection part names what is not dana's, or something waiting when nothing is:\n%s", about)
	}

	_, agent, found := strings.Cut(h.connectAgent(t, "svc-bot").InitializeResult().Instructions, "This connection, as of when you connected: ")
	if !found || !strings.Contains(agent, "an agent") || !strings.Contains(agent, "1 page in the wiki") {
		t.Errorf("an agent's connection part:\n%s", agent)
	}

	_, unattended, found := strings.Cut(h.connectUnattended(t, "sub-dana", "dana@acme.test").InitializeResult().Instructions, "This connection, as of when you connected: ")
	if !found || !strings.Contains(unattended, "you act for dana@acme.test") {
		t.Errorf("an unattended run's connection part:\n%s", unattended)
	}
}

// An agent may ask for a brief, of what was shared with it.
func TestAnAgentIsBriefedOnWhatWasSharedWithIt(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	pricing := create(t, h, dana, "sales", "Pricing")
	create(t, h, dana, "sales", "Discounts")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	share(t, h, dana, pricing.ID.String(), "agent:bot", domain.PermissionRead)

	var got briefAnswer
	structured(t, h.connectAgent(t, "svc-bot"), "brief", nil, &got)
	if got.Holds == nil || got.Holds.Wiki != 1 || !strings.Contains(got.For, "an agent") {
		t.Errorf("an agent's brief: for %q, holds %+v", got.For, got.Holds)
	}
}
