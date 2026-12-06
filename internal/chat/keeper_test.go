package chat_test

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/testdb"
)

type keeperHarness struct {
	chat     *chat.Service
	docs     *document.Service
	sugg     *suggest.Service
	prov     *provider
	ana, ben domain.Actor
	// refunds is Ana's wiki page; handbook is Ben's, which Ana can read.
	refunds, handbook document.Document
	// meeting is Ana's raw page.
	meeting sqlcgen.Document
}

const meetingText = `# Billing sync, 12 November

Present: Ana, Giorgi, Nino.

We went through the complaints about annual plans cancelled mid-year. After some back and forth we
decided that an annual plan cancelled after the first 30 days is refunded pro rata, for the unused
months, and that support may approve it without asking finance when it is under 500 lari.

Giorgi will write the formula down. Nino asked about monthly plans; nothing changes for them.
`

// keeperSetup is an instance with a chat model and budget, Ana with a wiki
// page and a raw page of her own, and Ben with a wiki page Ana can only read.
func keeperSetup(t *testing.T) *keeperHarness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	box, err := secrets.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{}
	srv := p.serve(t)
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Anthropic: srv.URL}))
	if err := models.SetKey(ctx(), mgmt, model.Anthropic, "sk-ant-test"); err != nil {
		t.Fatal(err)
	}
	allowed, def, budget := []string{sonnet}, sonnet, int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{Allowed: &allowed, Default: &def, BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	sugg := suggest.New(st, docs)
	h := &keeperHarness{
		chat: chat.New(st, models, newTools(), chat.WithOrgName("Acme"), chat.WithDocuments(docs), chat.WithSuggestions(sugg)),
		docs: docs, sugg: sugg, prov: p, ana: person(t, "ana"), ben: person(t, "ben"),
	}
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	if h.refunds, err = docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "billing", Title: "Refunds",
		Content: "How refunds work.\n\n## Policy\n\nA plan cancelled in its first 30 days is refunded in full.\n\n## Who to ask\n\nFinance.\n"}); err != nil {
		t.Fatal(err)
	}
	if h.handbook, err = docs.Create(ctx(), h.ben, document.CreateInput{Space: domain.SpaceWiki, Path: "support", Title: "Support handbook",
		Content: "What support tells customers.\n\n## Billing\n\nSee the refunds page.\n"}); err != nil {
		t.Fatal(err)
	}
	if res, err := sharing.New(st).Share(ctx(), h.ben, sharing.ShareRequest{
		DocumentRefs: []string{h.handbook.ID.String()}, Recipient: "ana@codna.test", Permission: domain.PermissionRead,
	}); err != nil || len(res.Granted) != 1 {
		t.Fatalf("share the handbook: %+v, %v", res, err)
	}
	h.meeting = h.raw(t, h.ana, "billing-sync-12-november", "Billing sync, 12 November", meetingText)
	return h
}

// raw writes a raw page directly, as ingestion does: document.Service
// refuses to create in raw.
func (h *keeperHarness) raw(t *testing.T, owner domain.Actor, slug, title, content string) sqlcgen.Document {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	d, err := st.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
		ID: domain.NewID(), Space: sqlcgen.SpaceRaw, Path: "2026/11", Slug: slug,
		Title: title, Content: content, FrontmatterExtra: json.RawMessage(`{}`),
		Tags: []string{}, Status: sqlcgen.DocumentStatusActive, ContentHash: sum[:], CreatedBy: owner.ID,
	})
	if err != nil {
		t.Fatalf("raw page %s: %v", slug, err)
	}
	return d
}

// The model's answers to a night that finds two pages to change.
const (
	choseTwo      = `{"pages": [{"page": "wiki:billing/refunds", "why": "pro rata refunds"}, {"page": "wiki:support/support-handbook", "why": "what support may approve"}, {"page": "wiki:finance/secret-plans", "why": "not in the list"}], "uncovered": ["The pro rata formula"]}`
	wroteRefunds  = `Here: {"edits": [{"op": "append", "section": "Policy", "text": "An annual plan cancelled after the first 30 days is refunded pro rata, for the unused months."}], "reason": "The billing sync decided pro rata refunds for annual plans."}`
	wroteHandbook = `{"edits": [{"op": "append", "text": "## Refunds support may approve\n\nSupport may approve a pro rata refund under 500 lari without asking finance."}], "reason": "The billing sync let support approve small refunds."}`
)

func nightAfter() time.Time { return time.Now().UTC().Add(time.Second) }

func TestAKeeperProposesFromNewRawAndThePersonSeesEachFirst(t *testing.T) {
	h := keeperSetup(t)

	// Off until the person switches it on: nothing is due and no model is asked.
	if k, err := h.chat.KeeperOf(ctx(), h.ana); err != nil || k.On || !k.Allowed {
		t.Fatalf("a new person's keeper = %+v, %v", k, err)
	}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter()); err != nil || ran || h.prov.calls() != 0 {
		t.Fatalf("a keeper that is off ran: %v, %v, %d calls", ran, err, h.prov.calls())
	}
	if k, err := h.chat.SetKeeperOn(ctx(), h.ana, true); err != nil || !k.On {
		t.Fatalf("switch it on: %+v, %v", k, err)
	}

	h.prov.scripts = [][]string{says(choseTwo), says(wroteRefunds), says(wroteHandbook)}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter()); err != nil || !ran {
		t.Fatalf("the night ran %v, %v", ran, err)
	}
	if h.prov.calls() != 3 {
		t.Errorf("%d model calls, want 3: one to choose, one for each page in the list", h.prov.calls())
	}
	asked, _ := json.Marshal(h.prov.sent[0]["messages"])
	for _, want := range []string{"refunded pro rata", "wiki:billing/refunds | Refunds", "wiki:support/support-handbook | Support handbook"} {
		if !strings.Contains(string(asked), want) {
			t.Errorf("choosing was not given %q", want)
		}
	}

	held, err := h.chat.Proposals(ctx(), h.ana, 0)
	if err != nil || len(held) != 2 {
		t.Fatalf("held for ana: %+v, %v", held, err)
	}
	byPage := map[string]chat.Proposal{}
	for _, p := range held {
		byPage[p.Document.Address] = p
	}
	refunds, handbook := byPage["wiki:billing/refunds"], byPage["wiki:support/support-handbook"]
	if !refunds.CanApply || handbook.CanApply || refunds.Problem != "" {
		t.Errorf("ana can edit her page (%v) and not ben's (%v); problem %q", refunds.CanApply, handbook.CanApply, refunds.Problem)
	}
	// Every proposal says where it came from: in its reason, and by a link
	// in the text it adds.
	link := "[Billing sync, 12 November](" + domain.RelativeHref(h.refunds.Address, domain.Address{Space: domain.SpaceRaw, Path: "2026/11", Slug: "billing-sync-12-november"}) + ")"
	if !strings.HasPrefix(refunds.Reason, "From Billing sync, 12 November (raw:2026/11/billing-sync-12-november): ") ||
		!strings.Contains(refunds.Diff, "+An annual plan cancelled after the first 30 days is refunded pro rata") ||
		!strings.Contains(refunds.Diff, "+Source: "+link) || refunds.Source.Address != "raw:2026/11/billing-sync-12-november" {
		t.Errorf("the refunds proposal: reason %q, source %+v, diff:\n%s", refunds.Reason, refunds.Source, refunds.Diff)
	}

	// Nobody else sees a held proposal: not Ben, whose page one is on.
	if waiting, err := h.sugg.PendingEdits(ctx(), h.ben, 50); err != nil || len(waiting) != 0 {
		t.Errorf("ben was shown %d suggestions before ana sent any: %v", len(waiting), err)
	}
	if on, err := h.sugg.EditsFor(ctx(), h.ben, h.handbook.ID.String(), 50); err != nil || len(on) != 0 {
		t.Errorf("ben's page lists %d suggestions: %v", len(on), err)
	}
	if theirs, err := h.chat.Proposals(ctx(), h.ben, 0); err != nil || len(theirs) != 0 {
		t.Errorf("ben holds %d proposals: %v", len(theirs), err)
	}
	if _, err := h.chat.DecideProposal(ctx(), h.ben, handbook.ID, chat.ProposalSend); err == nil {
		t.Error("ben settled ana's proposal")
	}

	// The morning's note: what was proposed, and what no page covers.
	k, err := h.chat.KeeperOf(ctx(), h.ana)
	if err != nil || k.Held != 2 || k.Note == nil || k.Note.Proposed != 2 || len(k.Note.Pages) != 2 ||
		len(k.Note.Uncovered) != 1 || k.Note.Uncovered[0].Topic != "The pro rata formula" ||
		k.Note.Uncovered[0].Source.Address != "raw:2026/11/billing-sync-12-november" {
		t.Errorf("ana's keeper = %+v, note %+v, %v", k, k.Note, err)
	}

	// Ana cannot edit Ben's page, so she sends that one on: now Ben sees an
	// ordinary suggestion, in her name.
	if _, err := h.chat.DecideProposal(ctx(), h.ana, handbook.ID, chat.ProposalApply); err == nil {
		t.Error("ana applied a proposal to a page she cannot edit")
	}
	sent, err := h.chat.DecideProposal(ctx(), h.ana, handbook.ID, chat.ProposalSend)
	if err != nil || sent.Suggestion == nil {
		t.Fatalf("send it on: %+v, %v", sent, err)
	}
	waiting, err := h.sugg.PendingEdits(ctx(), h.ben, 50)
	if err != nil || len(waiting) != 1 || waiting[0].ID != *sent.Suggestion || waiting[0].SuggestedBy.Email != "ana@codna.test" ||
		!strings.HasPrefix(waiting[0].Reason, "From Billing sync, 12 November") {
		t.Fatalf("ben's inbox after ana sent it: %+v, %v", waiting, err)
	}

	// Her own page she applies at once: an ordinary edit of hers.
	applied, err := h.chat.DecideProposal(ctx(), h.ana, refunds.ID, chat.ProposalApply)
	if err != nil || applied.Version != h.refunds.Version+1 {
		t.Fatalf("apply it: %+v, %v", applied, err)
	}
	page, err := h.docs.Get(ctx(), h.ana, h.refunds.ID.String())
	if err != nil || !strings.Contains(page.Content, "refunded in full.\n\nAn annual plan cancelled after the first 30 days is refunded pro rata") ||
		!strings.Contains(page.Content, "Source: "+link) {
		t.Errorf("the refunds page after applying:\n%s\n%v", page.Content, err)
	}
	if left, _ := h.chat.Proposals(ctx(), h.ana, 0); len(left) != 0 {
		t.Errorf("%d proposals still held after both were settled", len(left))
	}
	if _, err := h.chat.DecideProposal(ctx(), h.ana, refunds.ID, chat.ProposalDrop); err == nil {
		t.Error("a settled proposal was settled again")
	}

	// A raw page is read once: the next night has nothing new, and asks nothing.
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter().Add(24*time.Hour)); err != nil || ran || h.prov.calls() != 3 {
		t.Errorf("a night with no new raw page ran: %v, %v, %d calls", ran, err, h.prov.calls())
	}
}

// A proposal the person dropped is not made again, and what the model may
// not write is not kept.
func TestADroppedProposalIsNotMadeAgainAndBadEditsAreNotKept(t *testing.T) {
	h := keeperSetup(t)
	if _, err := h.chat.SetKeeperOn(ctx(), h.ana, true); err != nil {
		t.Fatal(err)
	}
	choseOne := `{"pages": [{"page": "wiki:billing/refunds", "why": "pro rata refunds"}], "uncovered": []}`
	h.prov.scripts = [][]string{says(choseOne), says(wroteRefunds)}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter()); err != nil || !ran {
		t.Fatalf("the night ran %v, %v", ran, err)
	}
	held, _ := h.chat.Proposals(ctx(), h.ana, 0)
	if len(held) != 1 {
		t.Fatalf("held = %+v", held)
	}
	if _, err := h.chat.DecideProposal(ctx(), h.ana, held[0].ID, chat.ProposalDrop); err != nil {
		t.Fatal(err)
	}

	// The same raw page read again, as if it had changed: the same change is
	// not proposed a second time.
	back := time.Now().UTC().Add(-time.Hour)
	if err := st.SetKeeperUntil(ctx(), sqlcgen.SetKeeperUntilParams{PersonID: h.ana.ID, KeptUntil: &back}); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says(choseOne), says(wroteRefunds)}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter().Add(time.Minute)); err != nil || !ran {
		t.Fatalf("the second night ran %v, %v", ran, err)
	}
	if again, _ := h.chat.Proposals(ctx(), h.ana, 0); len(again) != 0 {
		t.Errorf("a dropped proposal was made again: %+v", again)
	}

	// Edits the keeper may not make, or that do not apply, are not kept: an
	// exact-text replace, a section the page does not have, text of nothing.
	for name, wrote := range map[string]string{
		"an exact-text replace": `{"edits": [{"op": "replace", "old": "Finance.", "new": "Nobody."}], "reason": "x"}`,
		"a missing section":     `{"edits": [{"op": "replace_section", "section": "Exceptions", "text": "None."}], "reason": "x"}`,
		"no reason":             `{"edits": [{"op": "append", "section": "Policy", "text": "Something new."}]}`,
		"not JSON":              `I would add a line about pro rata refunds.`,
	} {
		if err := st.SetKeeperUntil(ctx(), sqlcgen.SetKeeperUntilParams{PersonID: h.ana.ID, KeptUntil: &back}); err != nil {
			t.Fatal(err)
		}
		h.prov.scripts = [][]string{says(choseOne), says(wrote)}
		if _, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter().Add(2*time.Minute)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if kept, _ := h.chat.Proposals(ctx(), h.ana, 0); len(kept) != 0 {
			t.Errorf("%s was kept as a proposal: %+v", name, kept)
		}
	}
}

// A keeper waits where there is no budget, and where management switched
// keepers off; and it reads only its person's own raw pages.
func TestAKeeperWaitsWithoutABudgetAndReadsOnlyItsPersonsRaw(t *testing.T) {
	h := keeperSetup(t)
	if _, err := h.chat.SetKeeperOn(ctx(), h.ana, true); err != nil {
		t.Fatal(err)
	}

	// No budget: the night is not claimed, and runs once there is one.
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 0); err != nil {
		t.Fatal(err)
	}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter()); err != nil || ran || h.prov.calls() != 0 {
		t.Fatalf("a keeper with no budget ran: %v, %v", ran, err)
	}
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}

	// Management switches keepers off for everyone: nothing is due.
	if err := h.chat.SetKeeperAllowed(ctx(), h.ana, false); err == nil {
		t.Error("a person switched keepers off for everyone")
	}
	if err := h.chat.SetKeeperAllowed(ctx(), mgmt, false); err != nil {
		t.Fatal(err)
	}
	if n, err := h.chat.KeepDue(ctx()); err != nil || n != 0 || h.prov.calls() != 0 {
		t.Fatalf("keepers ran while switched off: %d, %v", n, err)
	}
	if k, _ := h.chat.KeeperOf(ctx(), h.ana); k.Allowed {
		t.Error("a person's keeper says it is allowed while management has it off")
	}
	if err := h.chat.SetKeeperAllowed(ctx(), mgmt, true); err != nil {
		t.Fatal(err)
	}

	// Ben's keeper is on too, and Ben has no raw page: Ana's is not his to
	// read, though the chosen page is his own.
	if _, err := h.chat.SetKeeperOn(ctx(), h.ben, true); err != nil {
		t.Fatal(err)
	}
	if ran, err := h.chat.Keep(ctx(), h.ben.ID, nightAfter()); err != nil || ran || h.prov.calls() != 0 {
		t.Fatalf("ben's keeper read a raw page that is not his: %v, %v, %d calls", ran, err, h.prov.calls())
	}

	// An agent account has no keeper.
	if _, err := h.chat.SetKeeperOn(ctx(), domain.Actor{ID: h.ana.ID, Kind: domain.KindAgent}, true); err == nil {
		t.Error("an agent account switched a keeper on")
	}
}

// A proposal for a page the person has since lost says nothing of the page
// as it is now: not its new title or address, nor what the change would do
// to it. It can only be dropped.
func TestAProposalForAPageSinceLostNamesNothingOfIt(t *testing.T) {
	h := keeperSetup(t)
	if _, err := h.chat.SetKeeperOn(ctx(), h.ana, true); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says(choseTwo), says(wroteRefunds), says(wroteHandbook)}
	if ran, err := h.chat.Keep(ctx(), h.ana.ID, nightAfter()); err != nil || !ran {
		t.Fatalf("the night ran %v, %v", ran, err)
	}
	if err := sharing.New(st).Revoke(ctx(), h.ben, h.handbook.ID.String(), "ana@codna.test"); err != nil {
		t.Fatal(err)
	}
	title := "Layoffs plan"
	if _, err := h.docs.Update(ctx(), h.ben, h.handbook.ID.String(), document.UpdateInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	held, err := h.chat.Proposals(ctx(), h.ana, 0)
	if err != nil || len(held) != 2 {
		t.Fatalf("held for ana: %+v, %v", held, err)
	}
	for _, p := range held {
		if p.Document.Address == "wiki:billing/refunds" {
			continue
		}
		if p.Problem == "" || p.Document.Address != "" || strings.Contains(p.Document.Title, "Layoffs") ||
			p.Diff != "" || len(p.Edits) != 0 || p.CanApply {
			t.Errorf("a proposal for a page ana lost: %+v", p)
		}
	}
}
