package mcpserver_test

import (
	"strings"
	"testing"
)

// An agent handed source material has one job: file it as it is. Everything
// downstream -- citing it from wiki, searching it, sharing it -- depends on
// that landing in raw rather than living in a conversation that ends.
func TestIngestTextFilesIntoRaw(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	var out struct {
		Address string `json:"address"`
		Title   string `json:"title"`
		Warning string `json:"warning"`
	}
	structured(t, session, "ingest_text", map[string]any{
		"title":   "Acme Renewal Email",
		"content": "Acme confirmed the renewal on 1 March at the current rate.\n",
		"source":  "https://mail.example.com/thread/77",
	}, &out)

	if !strings.HasPrefix(out.Address, "raw:") {
		t.Errorf("address = %q, want it in raw", out.Address)
	}
	if out.Title != "Acme Renewal Email" {
		t.Errorf("title = %q, want the one given", out.Title)
	}

	// It must be readable back at the address it reports, or the model's next
	// step -- linking to it from wiki -- silently dangles.
	doc, isErr := call(t, session, "get_document", map[string]any{"document": out.Address})
	if isErr || !strings.Contains(doc, "address: raw:") {
		t.Errorf("read back:\n%s", doc)
	}
	if !strings.Contains(doc, "1 March") {
		t.Errorf("content = %q", doc)
	}
}

// Raw is immutable. An agent that files evidence and then tries to tidy it
// must be refused, not quietly allowed to rewrite the record.
func TestIngestedDocumentsCannotBeEdited(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	var out struct {
		Address string `json:"address"`
	}
	structured(t, session, "ingest_text", map[string]any{
		"title":   "Board Minutes",
		"content": "Approved the budget.\n",
	}, &out)

	text, isErr := call(t, session, "update_document", map[string]any{
		"document": out.Address, "content": "Approved the budget (summarised).\n",
	})
	if !strings.Contains(strings.ToLower(text), "raw") {
		t.Errorf("the refusal does not explain that raw is immutable: %q", text)
	}
	if !isErr {
		t.Fatalf("raw was edited: %s", text)
	}
}

func TestIngestTextRequiresATitle(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	text, isErr := call(t, session, "ingest_text", map[string]any{
		"content": "Something without a name.\n",
	})
	if !isErr {
		t.Fatal("untitled material was accepted, so it would be filed under a guessed address")
	}
	if !strings.Contains(strings.ToLower(text), "title") {
		t.Errorf("the refusal does not say what is missing: %q", text)
	}
}

// One person's uploads are their own. The raw document is private by default
// like any other, and the ingestion history is not shared at all.
func TestIngestionsArePrivateToTheUploader(t *testing.T) {
	h := setup(t)

	dana := h.connect(t, "dana", "dana@codna.test")
	var filed struct {
		Address string `json:"address"`
	}
	structured(t, dana, "ingest_text", map[string]any{
		"title": "Salary Bands", "content": "Confidential.\n",
	}, &filed)

	sam := h.connect(t, "sam", "sam@codna.test")

	if _, isErr := call(t, sam, "get_document", map[string]any{"document": filed.Address}); !isErr {
		t.Error("another member read a raw document that was never shared")
	}

	var list struct {
		Ingestions []struct {
			Filename string `json:"filename"`
		} `json:"ingestions"`
	}
	structured(t, sam, "list_ingestions", map[string]any{}, &list)
	if len(list.Ingestions) != 0 {
		t.Errorf("sam sees dana's upload history: %+v", list.Ingestions)
	}

	structured(t, dana, "list_ingestions", map[string]any{}, &list)
	if len(list.Ingestions) != 1 {
		t.Fatalf("dana sees %d of her own ingestions, want 1", len(list.Ingestions))
	}
}
