package suggest_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/suggest"
)

// Suggested changes (docs/adr/0024): anyone who can read a page suggests,
// anyone who can edit it decides, and accepting is one ordinary revision.

func shareWith(t *testing.T, owner domain.Actor, d document.Document, who string, perm domain.Permission) {
	t.Helper()
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{d.ID.String()}, Recipient: who, Permission: perm,
	}); err != nil {
		t.Fatalf("share %s with %s: %v", d.Title, who, err)
	}
}

func replace(old, new string) []markdown.Edit {
	return []markdown.Edit{{Op: markdown.OpReplace, Old: old, New: new}}
}

func suggestEdit(t *testing.T, a domain.Actor, d document.Document, edits []markdown.Edit, reason string) suggest.EditSuggestion {
	t.Helper()
	sg, err := svc.SuggestEdit(ctx(), a, d.ID.String(), suggest.SuggestEditInput{Edits: edits, Reason: reason})
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	return sg
}

// notificationsOf is what someone was told about suggestions: sharing a page
// with them tells them too, which is not what these tests are about.
func notificationsOf(t *testing.T, a domain.Actor) []notify.Notification {
	t.Helper()
	list, err := notify.NewService(st, docs).Notifications(ctx(), a, 20)
	if err != nil {
		t.Fatalf("notifications: %v", err)
	}
	var out []notify.Notification
	for _, n := range list {
		if n.Type == suggest.NotifyEditDecided {
			out = append(out, n)
		}
	}
	return out
}

func TestAReaderSuggestsAndAnEditorAcceptsInOneStep(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nRun make deploy.\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)

	sg := suggestEdit(t, sam, page, replace("Run make deploy.", "Run make deploy, then check /readyz."), "The readiness check was missing.")
	if sg.Status != suggest.EditPending || sg.BaseVersion != page.Version || !strings.Contains(sg.Diff, "+Run make deploy, then check /readyz.") {
		t.Fatalf("suggested = %+v", sg)
	}
	// Nothing changed yet, and it waits on dana, not on sam.
	if now, _ := docs.Get(ctx(), dana, page.ID.String()); now.Version != page.Version {
		t.Fatalf("suggesting changed the page: v%d", now.Version)
	}
	if waiting, _ := svc.PendingEdits(ctx(), sam, 50); len(waiting) != 0 {
		t.Errorf("a reader was asked to decide: %+v", waiting)
	}
	waiting, err := svc.PendingEdits(ctx(), dana, 50)
	if err != nil || len(waiting) != 1 || waiting[0].SuggestedBy.String() != "sam" || waiting[0].Problem != "" {
		t.Fatalf("waiting on dana: %+v, %v", waiting, err)
	}

	if _, _, err := svc.AcceptEdit(ctx(), sam, sg.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a reader accepted a change to someone else's page: %v", err)
	}
	accepted, after, err := svc.AcceptEdit(ctx(), dana, sg.ID)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if after.Version != page.Version+1 || !strings.Contains(after.Content, "then check /readyz") {
		t.Errorf("after accepting: v%d\n%s", after.Version, after.Content)
	}
	if accepted.Status != suggest.EditAccepted || accepted.AcceptedVersion == nil || *accepted.AcceptedVersion != after.Version {
		t.Errorf("accepted = %+v", accepted)
	}

	// The history says who accepted it, and who suggested it and why.
	history, err := docs.History(ctx(), dana, page.ID.String(), 1, 0)
	if err != nil || len(history) != 1 {
		t.Fatalf("history: %+v, %v", history, err)
	}
	if h := history[0]; h.AuthorID == nil || *h.AuthorID != dana.ID ||
		h.ChangeSummary != "Suggested by sam: The readiness check was missing." {
		t.Errorf("the revision says %q by %v", h.ChangeSummary, h.AuthorID)
	}

	// Sam is told; dana is not told of her own decision.
	told := notificationsOf(t, sam)
	if len(told) != 1 || told[0].Type != suggest.NotifyEditDecided || told[0].Payload["status"] != suggest.EditAccepted {
		t.Errorf("sam was told %+v", told)
	}
	if len(notificationsOf(t, dana)) != 0 {
		t.Error("dana was told of her own decision")
	}
	if waiting, _ := svc.PendingEdits(ctx(), dana, 50); len(waiting) != 0 {
		t.Errorf("an accepted suggestion still waits: %+v", waiting)
	}
	if _, _, err := svc.AcceptEdit(ctx(), dana, sg.ID); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("accepting twice: %v", err)
	}
}

// The edits name the text they change, so they apply to the page as it is
// when accepted. When their text has gone, the suggestion says so, and can
// only be rejected.
func TestASuggestionAppliesToThePageAsItIsNow(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nStep one.\n\nStep two.\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)

	keeps := suggestEdit(t, sam, page, replace("Step one.", "Step one, carefully."), "Be careful.")
	loses := suggestEdit(t, sam, page, replace("Step two.", "Step two, twice."), "Twice.")

	// Dana changes the page meanwhile: the second suggestion's text goes.
	body := "# Deploy\n\nStep one.\n\nStep three.\n"
	if _, err := docs.Update(ctx(), dana, page.ID.String(), document.UpdateInput{Content: &body}); err != nil {
		t.Fatal(err)
	}

	waiting, _ := svc.PendingEdits(ctx(), dana, 50)
	problems := map[uuid.UUID]string{}
	for _, w := range waiting {
		problems[w.ID] = w.Problem
	}
	if problems[keeps.ID] != "" || problems[loses.ID] == "" {
		t.Errorf("problems = %v", problems)
	}

	_, after, err := svc.AcceptEdit(ctx(), dana, keeps.ID)
	if err != nil {
		t.Fatalf("accept onto a newer page: %v", err)
	}
	if !strings.Contains(after.Content, "Step one, carefully.") || !strings.Contains(after.Content, "Step three.") {
		t.Errorf("both changes should be there:\n%s", after.Content)
	}
	if _, _, err := svc.AcceptEdit(ctx(), dana, loses.ID); !errors.Is(err, domain.ErrInvalid) ||
		!strings.Contains(err.Error(), "no longer applies") {
		t.Errorf("accepting a change whose text has gone: %v", err)
	}
	if again, _ := svc.EditsFor(ctx(), dana, page.ID.String(), 50); len(again) != 2 || again[0].Status != suggest.EditPending {
		t.Errorf("after a refused accept it should still wait: %+v", again)
	}
	if _, err := svc.RejectEdit(ctx(), dana, loses.ID, "Step two is gone."); err != nil {
		t.Errorf("reject: %v", err)
	}
}

// A rejection stays rejected; withdrawing is not a rejection.
func TestARejectionIsDurableAndWithdrawingIsNot(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	lee := newActor(t, "lee")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nRun it.\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)
	shareWith(t, dana, page, lee.Email, domain.PermissionRead)

	edits := replace("Run it.", "Run it twice.")
	sg := suggestEdit(t, sam, page, edits, "Twice is safer.")
	if _, err := svc.RejectEdit(ctx(), dana, sg.ID, "Once is enough."); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if told := notificationsOf(t, sam); len(told) != 1 || told[0].Payload["decision_reason"] != "Once is enough." {
		t.Errorf("sam was told %+v", told)
	}
	// Anyone suggesting the same change again, in other words, is refused.
	_, err := svc.SuggestEdit(ctx(), lee, page.ID.String(), suggest.SuggestEditInput{Edits: edits, Reason: "Really, twice."})
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "Once is enough.") {
		t.Errorf("the same change again: %v", err)
	}

	other := suggestEdit(t, sam, page, replace("Run it.", "Run it now."), "Sooner.")
	if _, err := svc.WithdrawEdit(ctx(), lee, other.ID); err == nil {
		t.Error("someone else withdrew sam's suggestion")
	}
	if w, err := svc.WithdrawEdit(ctx(), sam, other.ID); err != nil || w.Status != suggest.EditWithdrawn {
		t.Fatalf("withdraw: %+v, %v", w, err)
	}
	if waiting, _ := svc.PendingEdits(ctx(), dana, 50); len(waiting) != 0 {
		t.Errorf("a withdrawn suggestion still waits: %+v", waiting)
	}
	again, err := svc.SuggestEdit(ctx(), lee, page.ID.String(), suggest.SuggestEditInput{
		Edits: replace("Run it.", "Run it now."), Reason: "Sooner, please."})
	if err != nil || again.ID != other.ID || again.Status != suggest.EditPending || again.Reason != "Sooner, please." {
		t.Errorf("suggesting a withdrawn change again: %+v, %v", again, err)
	}
}

func TestWhatCannotBeSuggested(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nRun it.\n")
	private := doc(t, dana, "ops", "Private", "# Private\n\nSecret.\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)
	raw, err := st.CreateDocument(ctx(), rawParams(dana))
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		as  domain.Actor
		ref string
		in  suggest.SuggestEditInput
	}{
		"no reason":         {sam, page.ID.String(), suggest.SuggestEditInput{Edits: replace("Run it.", "Run.")}},
		"edits that miss":   {sam, page.ID.String(), suggest.SuggestEditInput{Edits: replace("Walk it.", "Run."), Reason: "x"}},
		"no change at all":  {sam, page.ID.String(), suggest.SuggestEditInput{Edits: replace("Run it.", "Run it."), Reason: "x"}},
		"nothing to change": {sam, page.ID.String(), suggest.SuggestEditInput{Reason: "x"}},
		"raw":               {dana, raw.ID.String(), suggest.SuggestEditInput{Edits: replace("Vendor", "Supplier"), Reason: "x"}},
	} {
		if _, err := svc.SuggestEdit(ctx(), c.as, c.ref, c.in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want it refused", name, err)
		}
	}
	if _, err := svc.SuggestEdit(ctx(), sam, private.ID.String(), suggest.SuggestEditInput{
		Edits: replace("Secret.", "Public."), Reason: "x"}); err == nil {
		t.Error("sam suggested a change to a page he cannot read")
	}
}

// One suggester's waiting suggestions on a page are capped: an inbox that
// fills faster than anyone reads it gets ignored.
func TestWaitingSuggestionsAreCapped(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)

	for i := range suggest.MaxWaitingOnPage {
		suggestEdit(t, sam, page, []markdown.Edit{{Op: markdown.OpAppend, Text: fmt.Sprintf("Note %d.\n", i)}}, "A note.")
	}
	_, err := svc.SuggestEdit(ctx(), sam, page.ID.String(), suggest.SuggestEditInput{
		Edits: []markdown.Edit{{Op: markdown.OpAppend, Text: "One too many.\n"}}, Reason: "A note."})
	if !errors.Is(err, domain.ErrConflict) {
		t.Errorf("the suggestion past the cap: %v", err)
	}
	// Someone else still may.
	suggestEdit(t, dana, page, []markdown.Edit{{Op: markdown.OpAppend, Text: "Dana's note.\n"}}, "Mine.")
}

// An editor sees every suggestion on a page; anyone else only their own,
// since a suggestion is not part of the page until it is accepted.
func TestOnlyEditorsSeeEverySuggestion(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	lee := newActor(t, "lee")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nOne.\n\nTwo.\n")
	shareWith(t, dana, page, sam.Email, domain.PermissionRead)
	shareWith(t, dana, page, lee.Email, domain.PermissionRead)

	suggestEdit(t, sam, page, replace("One.", "1."), "Digits.")
	suggestEdit(t, lee, page, replace("Two.", "2."), "Digits too.")

	if all, _ := svc.EditsFor(ctx(), dana, page.ID.String(), 50); len(all) != 2 {
		t.Errorf("the editor sees %d, want 2", len(all))
	}
	own, _ := svc.EditsFor(ctx(), sam, page.ID.String(), 50)
	if len(own) != 1 || own[0].SuggestedBy.String() != "sam" {
		t.Errorf("sam sees %+v, want only his own", own)
	}
	mine, _ := svc.MyEdits(ctx(), lee, 50)
	if len(mine) != 1 || mine[0].Reason != "Digits too." {
		t.Errorf("lee's own: %+v", mine)
	}
}

// Once someone can no longer read a page, their own suggestions on it leave
// their list: it would name the page as it is now.
func TestASuggestionOnAPageSinceLostLeavesTheList(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	lee := newActor(t, "lee")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nOne.\n")
	shareWith(t, dana, page, lee.Email, domain.PermissionRead)
	suggestEdit(t, lee, page, replace("One.", "1."), "Digits.")
	if mine, _ := svc.MyEdits(ctx(), lee, 50); len(mine) != 1 {
		t.Fatalf("lee's own before: %+v", mine)
	}
	if err := shares.Revoke(ctx(), dana, page.ID.String(), lee.Email); err != nil {
		t.Fatal(err)
	}
	title := "Layoffs plan"
	if _, err := docs.Update(ctx(), dana, page.ID.String(), document.UpdateInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	mine, err := svc.MyEdits(ctx(), lee, 50)
	if err != nil || len(mine) != 0 {
		t.Errorf("lee's own after losing the page: %+v, %v", mine, err)
	}
}

// An editor may suggest instead of editing: a routine runs as the person who
// made it, and suggesting leaves the decision to a person.
func TestAnEditorMaySuggestInsteadOfEditing(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nRun it.\n")

	sg := suggestEdit(t, dana, page, replace("Run it.", "Run it carefully."), "Found by decision-check.")
	if waiting, _ := svc.PendingEdits(ctx(), dana, 50); len(waiting) != 1 || waiting[0].ID != sg.ID {
		t.Fatalf("her own suggestion should wait on her: %+v", waiting)
	}
	if _, _, err := svc.AcceptEdit(ctx(), dana, sg.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if len(notificationsOf(t, dana)) != 0 {
		t.Error("dana was told about her own suggestion")
	}
}

// An agent edits nothing it was given, but may suggest a change to it
// (amending adr/0021). Its suggestion goes to the page's editors, and the
// history names it.
func TestAnAgentSuggestsOnWhatItWasGiven(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	page := doc(t, dana, "ops", "Deploy", "# Deploy\n\nRun it.\n")
	agent, err := people.New(st, people.WithAgentIssuer("https://idp.test")).CreateAgent(ctx(),
		domain.Management(domain.AuthCLI, uuid.Nil), people.AgentInput{
			Slug: "support-bot", Name: "Support Bot", Subject: "svc-support", Responsible: []string{dana.Email},
		})
	if err != nil {
		t.Fatalf("make agent: %v", err)
	}
	// As its token makes it (auth.ResolveBearer): itself, in no group.
	bot := domain.Actor{ID: agent.ID, Name: agent.Name, Kind: domain.KindAgent, Via: domain.AuthOIDC}
	shareWith(t, dana, page, "agent:support-bot", domain.PermissionRead)

	edits := replace("Run it.", "Run it, then check /readyz.")
	if _, err := docs.Edit(ctx(), bot, page.ID.String(), document.EditInput{Edits: edits}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the agent edited a page it was given: %v", err)
	}
	sg := suggestEdit(t, bot, page, edits, "Customers asked how to check it worked.")
	waiting, _ := svc.PendingEdits(ctx(), dana, 50)
	if len(waiting) != 1 || waiting[0].SuggestedBy.String() != "agent:support-bot" {
		t.Fatalf("waiting on dana: %+v", waiting)
	}
	if _, _, err := svc.AcceptEdit(ctx(), dana, sg.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	history, _ := docs.History(ctx(), dana, page.ID.String(), 1, 0)
	if len(history) != 1 || !strings.HasPrefix(history[0].ChangeSummary, "Suggested by agent:support-bot: ") {
		t.Errorf("history: %+v", history)
	}
	mine, _ := svc.MyEdits(ctx(), bot, 50)
	if len(mine) != 1 || mine[0].Status != suggest.EditAccepted {
		t.Errorf("the agent reads how it went: %+v", mine)
	}
}
