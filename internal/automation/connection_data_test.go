package automation_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
)

// A page an automation wrote a connection's data into is read only by those
// who may see that data (docs/adr/0038): whoever owns the connection decides
// who sees what comes through it, whoever the page is shared with.
func TestAPageHoldingAConnectionsDataIsReadOnlyByThoseWhoMaySeeIt(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")
	conns, r := shopSource(t, dana)

	a := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export function inputs({ event }) {
  return event.type === 'schedule.tick' ? { shop: source('shop', { path: '/sales' }) } : {}
}
export default function ({ event, inputs, state, actions }) {
  if (inputs.shop) {
    actions.write({ into: 'output:sales/dashboard', title: 'Sales', content: 'Orders: ' + inputs.shop.data.orders })
    actions.remember('orders', inputs.shop.data.orders)
    return
  }
  actions.write({ into: 'output:sales/from-state', title: 'From state', content: 'Orders kept: ' + state.orders })
}`,
	})
	at := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil || run.Status != automation.StatusOK {
		t.Fatalf("run = %+v (%v)", run, err)
	}
	page, err := docs.Get(ctx(), dana, "output:sales/dashboard")
	if err != nil {
		t.Fatalf("its owner reads the page it wrote: %v", err)
	}
	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{page.ID.String()}, Recipient: "everyone", Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}

	// Shared with everyone, it is still hidden from Erin: everywhere a page
	// is read, and as if it did not exist.
	hidden := func(why string) {
		t.Helper()
		if _, err := docs.Get(ctx(), erin, page.ID.String()); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: Erin reads it (%v)", why, err)
		}
		if listed(t, erin, page.ID) {
			t.Errorf("%s: Erin's list has it", why)
		}
		if ok, err := docs.Readable(ctx(), erin, []uuid.UUID{page.ID}); err != nil || ok[page.ID] {
			t.Errorf("%s: search would show it to Erin (%v)", why, err)
		}
	}
	seen := func(why string) {
		t.Helper()
		if _, err := docs.Get(ctx(), erin, page.ID.String()); err != nil {
			t.Errorf("%s: Erin cannot read it: %v", why, err)
		}
		if !listed(t, erin, page.ID) {
			t.Errorf("%s: Erin's list does not have it", why)
		}
	}
	hidden("before the connection is shared with her")

	// The share preview says so, and who would have to share what.
	preview, err := shares.Preview(ctx(), dana, page.ID.String(), erin.Email, domain.PermissionRead)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Unseen) != 1 || preview.Unseen[0].Ref != "dana@codna.test/shop" || preview.AlreadyHasAccess {
		t.Errorf("preview = %+v, want it saying Erin may not see shop's data", preview)
	}
	if from, err := shares.DataSources(ctx(), dana, page.ID.String()); err != nil || len(from) != 1 || from[0].Owner != dana.Email {
		t.Errorf("who can see it says it holds data from %+v (%v)", from, err)
	}

	// Shared to see its data, she reads the page, and her scripts still
	// cannot name the connection.
	if _, err := conns.Share(ctx(), dana, "shop", erin.Email, connection.ShareSee); err != nil {
		t.Fatal(err)
	}
	seen("the connection shared with her to see")
	if _, reason := conns.Usable(ctx(), erin, "shop"); reason == "" {
		t.Error("a share to see its data let Erin's scripts use the connection")
	}
	if preview, err := shares.Preview(ctx(), dana, page.ID.String(), erin.Email, domain.PermissionRead); err != nil || len(preview.Unseen) != 0 {
		t.Errorf("preview once shared = %+v (%v)", preview, err)
	}

	// What the automation keeps carries the data on: a later run that read
	// nothing writes a page marked all the same.
	run, err = r.Run(ctx(), a, automation.Trigger{Type: "later", At: at.Add(time.Hour)})
	if err != nil || run.Status != automation.StatusOK {
		t.Fatalf("later run = %+v (%v)", run, err)
	}
	kept, err := docs.Get(ctx(), dana, "output:sales/from-state")
	if err != nil {
		t.Fatal(err)
	}
	if from := marks(t, kept.ID); len(from) != 1 || from[0].Name != "shop" {
		t.Errorf("the page written from state is marked %+v, want shop", from)
	}

	// Its state cleared, it carries nothing.
	if _, err := svc.ClearState(ctx(), dana, a.ID, ""); err != nil {
		t.Fatal(err)
	}
	a.State = nil
	if err := docs.Delete(ctx(), dana, kept.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(ctx(), a, automation.Trigger{Type: "later", At: at.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	fresh, err := docs.Get(ctx(), dana, "output:sales/from-state")
	if err != nil {
		t.Fatal(err)
	}
	if from := marks(t, fresh.ID); len(from) != 0 {
		t.Errorf("after its state was cleared, the page is marked %+v", from)
	}

	// Taken back, the page is hidden from her again.
	if err := conns.Unshare(ctx(), dana, "shop", erin.Email); err != nil {
		t.Fatal(err)
	}
	hidden("the connection unshared")

	// Removed, the connection's data is its owner's alone.
	if _, err := conns.Share(ctx(), dana, "shop", erin.Email, connection.ShareUse); err != nil {
		t.Fatal(err)
	}
	seen("the connection shared with her to use")
	if err := conns.Delete(ctx(), dana, "shop"); err != nil {
		t.Fatal(err)
	}
	hidden("the connection removed")
	if _, err := docs.Get(ctx(), dana, page.ID.String()); err != nil {
		t.Errorf("its owner lost the page with the connection: %v", err)
	}
}

// What an app sends in counts too: a page written from it is read only by
// those the incoming connection is shared with.
func TestAPageWrittenFromWhatAnAppSentIsMarkedWithItsConnection(t *testing.T) {
	reset(t)
	s := incoming(t)
	dana := newActor(t, "dana")
	form := s.connection(t, dana, "form", "")
	if _, err := s.svc.Create(ctx(), dana, automation.Input{
		Name: "signups", Kind: automation.KindIncoming, From: "form", Script: fileSignups, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	s.send(t, form, `{"company":"Acme","plan":"team"}`)
	s.drain(t)
	page, err := docs.Get(ctx(), dana, "output:signups/acme")
	if err != nil {
		t.Fatal(err)
	}
	if from := marks(t, page.ID); len(from) != 1 || from[0].Name != "form" {
		t.Errorf("the page is marked %+v, want form", from)
	}
}

// The rule's two halves agree: the policy's Sees and the queries' gate.
func TestSourceSees(t *testing.T) {
	owner, other, group := uuid.New(), uuid.New(), uuid.New()
	person := domain.Actor{ID: other, GroupIDs: []uuid.UUID{domain.EveryoneGroupID}}
	inGroup := domain.Actor{ID: other, GroupIDs: []uuid.UUID{group, domain.EveryoneGroupID}}
	agent := domain.Actor{ID: other, Kind: domain.KindAgent}
	cases := []struct {
		name string
		src  domain.Source
		a    domain.Actor
		want bool
	}{
		{"its owner", domain.Source{Owner: &owner}, domain.Actor{ID: owner}, true},
		{"anyone else", domain.Source{Owner: &owner}, person, false},
		{"shared with them", domain.Source{Owner: &owner, Grants: []domain.Grant{{PrincipalType: domain.PrincipalUser, PrincipalID: other}}}, person, true},
		{"shared with their group", domain.Source{Owner: &owner, Grants: []domain.Grant{{PrincipalType: domain.PrincipalGroup, PrincipalID: group}}}, inGroup, true},
		{"shared with everyone", domain.Source{Owner: &owner, Grants: []domain.Grant{{PrincipalType: domain.PrincipalGroup, PrincipalID: domain.EveryoneGroupID}}}, person, true},
		{"the instance's, a person", domain.Source{}, person, true},
		{"the instance's, an agent", domain.Source{}, agent, false},
		{"the instance's, management", domain.Source{}, domain.Management(domain.AuthCLI, uuid.Nil), false},
	}
	for _, c := range cases {
		if got := c.src.Sees(c.a); got != c.want {
			t.Errorf("%s: Sees = %v, want %v", c.name, got, c.want)
		}
	}
	// The creator too: a page is never read past its data's owner.
	facts := domain.DocumentFacts{CreatedBy: other, Sources: []domain.Source{{Owner: &owner}}}
	if d := domain.ExplainRead(person, facts); d.Allowed || d.Reason != domain.ReasonConnectionData {
		t.Errorf("its creator reads a page holding data they may not see: %+v", d)
	}
}

// shopSource is Dana's http source "shop", which answers 7 orders, and a
// runner that reads it.
func shopSource(t *testing.T, dana domain.Actor) (*connection.Service, *automation.Runner) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"orders": 7}`)
	}))
	t.Cleanup(srv.Close)
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(srv.Client()),
		connection.WithSharing(shares))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := conns.SetPolicy(ctx(), mgmt, connection.PolicyChange{Members: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := conns.Create(ctx(), dana, connection.Input{Name: "shop", Kind: connection.KindHTTP, URL: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	return conns, automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithConnections(conns))
}

func listed(t *testing.T, a domain.Actor, id uuid.UUID) bool {
	t.Helper()
	space := domain.SpaceOutput
	list, err := docs.List(ctx(), a, document.ListFilter{Space: &space, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list, func(d document.Document) bool { return d.ID == id })
}

func marks(t *testing.T, id uuid.UUID) []domain.Source {
	t.Helper()
	got, err := st.Sources(ctx(), []uuid.UUID{id})
	if err != nil {
		t.Fatal(err)
	}
	return got[id]
}
