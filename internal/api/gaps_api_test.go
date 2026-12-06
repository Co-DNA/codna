package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
)

// The folder page's gaps (docs/adr/0058): a reader of the folder lists them
// and says which page answers one; someone who reads nothing there sees
// none and can close none.
func TestGapsOverTheAPI(t *testing.T) {
	setup(t)
	makeUser(t, "owner@acme.test", "Owner", testPassword)
	makeUser(t, "stranger@acme.test", "Stranger", testPassword)
	owner := newClient(t)
	owner.login("owner@acme.test", testPassword)
	_, created := owner.do("POST", "/api/documents", map[string]any{"space": "wiki", "path": "billing", "title": "Plans", "content": "Plans."})
	_ = docID(created)
	_, refunds := owner.do("POST", "/api/documents", map[string]any{"space": "wiki", "path": "billing", "title": "Refunds", "content": "Pro rata."})
	refundsAddr := refunds["document"].(map[string]any)["address"].(string)

	u, err := auth.New(st).ActorByEmail(context.Background(), "owner@acme.test", domain.AuthOIDC)
	if err != nil {
		t.Fatal(err)
	}
	r, err := gap.New(st, document.New(st)).Report(domain.WithVia(context.Background(), domain.ViaTool("Claude")), u,
		gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans"})
	if err != nil {
		t.Fatal(err)
	}

	_, list := owner.do("GET", "/api/gaps?folder=wiki:billing", nil)
	if gaps := list["gaps"].([]any); len(gaps) != 1 || gaps[0].(map[string]any)["topic"] != "Refunds for annual plans" {
		t.Fatalf("gaps = %v", list)
	}

	stranger := newClient(t)
	stranger.login("stranger@acme.test", testPassword)
	if _, list := stranger.do("GET", "/api/gaps", nil); len(list["gaps"].([]any)) != 0 {
		t.Fatalf("a stranger sees gaps: %v", list)
	}
	if status, _ := stranger.do("POST", "/api/gaps/"+r.ID.String()+"/close", map[string]any{"dismiss": "no"}); status != http.StatusNotFound {
		t.Fatalf("a stranger closed a gap: %d", status)
	}

	status, body := owner.do("POST", "/api/gaps/"+r.ID.String()+"/close", map[string]any{"answer": refundsAddr})
	g := body["gap"].(map[string]any)
	if status != http.StatusOK || g["status"] != "answered" || g["answer"].(map[string]any)["address"] != refundsAddr || g["closed_by"] != "Owner" {
		t.Fatalf("close = %d %v", status, body)
	}
}
