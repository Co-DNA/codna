package teams

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// sharing is a service that shares what it files with the people invited
// when invited is true, and otherwise only what management asks for.
func (h *harness) sharing(invited bool, organisers ...string) *Service {
	return New(st, h.graph.graph(), h.recs, organisers, WithSharing(sharing.New(st), invited))
}

// grants is who holds a grant on a page, by email, with why: "lasha@bank.test read meeting_invite".
func (h *harness) grants(doc uuid.UUID) []string {
	h.t.Helper()
	rows, err := st.Pool().Query(h.ctx, `SELECT u.email || ' ' || a.permission::text || ' ' || a.grant_reason
		FROM document_access a JOIN users u ON u.id = a.principal_id WHERE a.document_id = $1 ORDER BY 1`, doc)
	if err != nil {
		h.t.Fatalf("grants: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, g)
	}
	return out
}

// told is the payloads of one kind of notice someone was sent.
func (h *harness) told(who domain.Actor, kind string) []map[string]any {
	h.t.Helper()
	rows, err := st.Pool().Query(h.ctx, `SELECT payload FROM notifications WHERE recipient_id = $1 AND type = $2 ORDER BY created_at`, who.ID, kind)
	if err != nil {
		h.t.Fatalf("notices: %v", err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			h.t.Fatal(err)
		}
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		out = append(out, p)
	}
	return out
}

// page is the one page a person's recordings became.
func (h *harness) page(who domain.Actor) uuid.UUID {
	h.t.Helper()
	mine, err := h.recs.List(h.ctx, who, false, 10)
	if err != nil || len(mine) != 1 || mine[0].Document == nil {
		h.t.Fatalf("%s's recordings: %v, %v; want one with a page", who.Email, mine, err)
	}
	return *mine[0].Document
}

func TestARecordingIsSharedWithThePeopleInvitedWhoHaveAnAccount(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	lasha := h.person("lasha@bank.test")
	nino := h.person("nino@bank.test")
	h.person("bystander@bank.test") // has an account, was not invited
	for _, e := range []string{"dana", "lasha", "nino", "bystander"} {
		h.graph.users[e+"@bank.test"] = "ms-" + e
	}
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1", CreatedDateTime: at("2026-11-30T12:05:00Z")}, media(4000, 1))
	h.graph.subjects["mtg-1"] = "Loyalty tasks"
	h.graph.invited["mtg-1"] = []Invited{
		{Address: "Lasha@Bank.test", MsUserID: "ms-lasha"},
		// Invited under a sign-in name that is not her address here: known by
		// her Microsoft ID, since the domain is listed.
		{Address: "n.k@corp.test", MsUserID: "ms-nino"},
		// Invited, with no account here.
		{Address: "guest@elsewhere.test", MsUserID: "ms-guest"},
	}
	s := h.sharing(true, "@bank.test")

	rep := h.run(s)
	if rep.Filed != 1 || rep.Shared != 1 {
		t.Fatalf("run: %+v, want 1 filed and 1 shared", rep)
	}
	doc := h.page(dana)
	got := strings.Join(h.grants(doc), "; ")
	if want := "lasha@bank.test read meeting_invite; nino@bank.test read meeting_invite"; got != want {
		t.Errorf("grants: %s\nwant:   %s", got, want)
	}
	// Each of them is told the page was shared with them, by its organiser.
	for _, who := range []domain.Actor{lasha, nino} {
		told := h.told(who, sharing.NotifyAccessGranted)
		if len(told) != 1 || told[0]["shared_by"] != "dana@bank.test" {
			t.Errorf("%s was told %v, want one share by dana", who.Email, told)
		}
	}
	// And the organiser is told with whom, once.
	told := h.told(dana, NotifyShared)
	if len(told) != 1 || told[0]["count"] != float64(2) {
		t.Fatalf("dana was told %v, want one notice naming 2 people", told)
	}
	names, _ := json.Marshal(told[0]["people"])
	if !strings.Contains(string(names), "lasha@bank.test") || !strings.Contains(string(names), "nino@bank.test") {
		t.Errorf("the notice names %s", names)
	}
	if d, _ := told[0]["document"].(map[string]any); d["title"] != "Loyalty tasks (2026-11-30 12:05 UTC)" {
		t.Errorf("the notice is about %v", told[0]["document"])
	}

	// A later run shares nothing again and tells nobody twice.
	if rep := h.run(s); rep.Shared != 0 {
		t.Errorf("second run: %+v, want nothing shared", rep)
	}
	if n := len(h.told(dana, NotifyShared)); n != 1 {
		t.Errorf("dana was told %d times", n)
	}
	all, _ := List(h.ctx, st, true, 10)
	if len(all) != 1 || all[0].Share != "shared" || all[0].SharedWith != 2 {
		t.Errorf("the list says %+v, want shared with 2", all)
	}
}

func TestNothingIsSharedUntilItIsSwitchedOnOrManagementAsks(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.person("lasha@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-early-1", MeetingID: "mtg-1"}, media(3000, 1))
	h.graph.add("ms-dana", Recording{ID: "rec-waits-2", MeetingID: "mtg-2"}, media(3000, 2))
	h.graph.users["nobody@bank.test"] = "ms-nobody" // listed, with no account: their recording waits
	h.graph.add("ms-nobody", Recording{ID: "rec-unfiled-3", MeetingID: "mtg-3"}, media(3000, 3))
	for _, m := range []string{"mtg-1", "mtg-2"} {
		h.graph.invited[m] = []Invited{{Address: "lasha@bank.test"}}
	}
	s := h.sharing(false, "dana@bank.test", "nobody@bank.test")

	if rep := h.run(s); rep.Filed != 2 || rep.Shared != 0 {
		t.Fatalf("run: %+v, want 2 filed and none shared", rep)
	}
	mine, _ := h.recs.List(h.ctx, dana, false, 10)
	for _, r := range mine {
		if g := h.grants(*r.Document); len(g) != 0 {
			t.Errorf("%s was shared with %v though sharing is off", r.Title, g)
		}
	}

	// Management shares one of them; only a filed recording can be.
	mgmt := domain.Actor{ID: domain.ManagementID, Kind: domain.KindManagement}
	if _, err := Share(h.ctx, st, mgmt, "rec-unfiled"); err == nil {
		t.Error("a recording not yet filed was shared")
	}
	f, err := Share(h.ctx, st, mgmt, "rec-early")
	if err != nil || f.Share != "due" {
		t.Fatalf("share: %+v, %v", f, err)
	}
	if rep := h.run(s); rep.Shared != 1 {
		t.Fatalf("run after asking: %+v, want 1 shared", rep)
	}
	shared := 0
	for _, r := range mine {
		shared += len(h.grants(*r.Document))
	}
	if shared != 1 {
		t.Errorf("%d grants across dana's two recordings, want the one asked for", shared)
	}
	if n := len(h.told(dana, NotifyShared)); n != 1 {
		t.Errorf("dana was told %d times, want once", n)
	}
}

func TestARecordingIsFiledWhenTheInvitationCannotBeReadAndSharedLater(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.person("lasha@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))
	h.graph.invited["mtg-1"] = []Invited{{Address: "lasha@bank.test"}}
	h.graph.refuseInvited = true
	s := h.sharing(true, "dana@bank.test")

	if rep := h.run(s); rep.Filed != 1 || rep.Shared != 0 {
		t.Fatalf("run: %+v, want it filed and not shared", rep)
	}
	doc := h.page(dana)
	all, _ := List(h.ctx, st, false, 10)
	if len(all) != 1 || all[0].Share != "due" || !strings.Contains(all[0].ShareError, "504") {
		t.Fatalf("the list says %+v, want it waiting to be shared after a 504", all)
	}
	// Not before its next try is due.
	h.graph.refuseInvited = false
	if rep := h.run(s); rep.Shared != 0 {
		t.Errorf("shared before its next try was due: %+v", rep)
	}
	if _, err := st.Pool().Exec(h.ctx, `UPDATE teams_recordings SET share_next_at = now()`); err != nil {
		t.Fatal(err)
	}
	if rep := h.run(s); rep.Shared != 1 {
		t.Fatalf("run once due: %+v, want 1 shared", rep)
	}
	if g := h.grants(doc); len(g) != 1 {
		t.Errorf("grants %v, want lasha's", g)
	}
}

func TestAMeetingWhoseInvitedHaveNoAccountTellsNobody(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))
	h.graph.invited["mtg-1"] = []Invited{{Address: "guest@elsewhere.test", MsUserID: "ms-guest"}}
	s := h.sharing(true, "dana@bank.test")

	if rep := h.run(s); rep.Filed != 1 || rep.Shared != 1 {
		t.Fatalf("run: %+v", rep)
	}
	if g := h.grants(h.page(dana)); len(g) != 0 {
		t.Errorf("grants %v, want none", g)
	}
	if n := len(h.told(dana, NotifyShared)); n != 0 {
		t.Errorf("dana was told %d times about a share with nobody", n)
	}
}
