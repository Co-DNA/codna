package connection_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

/* --------------------------------------- people's own connections (0025) -- */

// withSharing is a Service that can share connections and tell people.
func withSharing(t *testing.T) *connection.Service {
	t.Helper()
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return connection.New(st, box, connection.WithSharing(sharing.New(st)))
}

// members lets people make their own connections, pointing only at hosts
// when any are given.
func members(t *testing.T, hosts ...string) {
	t.Helper()
	yes := true
	ch := connection.PolicyChange{Members: &yes}
	if hosts != nil {
		ch.Hosts = &hosts
	}
	if _, err := svc.SetPolicy(ctx(), mgmt, ch); err != nil {
		t.Fatal(err)
	}
}

func told(t *testing.T, who domain.Actor, kind string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(ctx(),
		`SELECT count(*) FROM notifications WHERE recipient_id = $1 AND type = $2`, who.ID, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// People make their own connections once management lets them, under names
// of their own. Nobody else reaches them, and management may only switch one
// off or remove it.
func TestPeopleMakeTheirOwnConnectionsWhenManagementLetsThem(t *testing.T) {
	reset(t)
	dana, erin := person(t, "dana"), person(t, "erin")
	ads := connection.Input{
		Name: "ads", URL: "https://ads.example.com/v1/hook",
		HeaderName: "Authorization", HeaderValue: "Bearer dana-secret",
	}

	if _, err := svc.Create(ctx(), dana, ads); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a person made a connection before management let them: %v", err)
	}
	yes := true
	if _, err := svc.SetPolicy(ctx(), dana, connection.PolicyChange{Members: &yes}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person set who may make connections: %v", err)
	}
	members(t)

	mine, err := svc.Create(ctx(), dana, ads)
	if err != nil {
		t.Fatal(err)
	}
	if mine.Owner == nil || mine.Owner.ID != dana.ID || mine.Ref != "ads" || mine.Call() != "actions.post('ads', { … })" {
		t.Errorf("dana's = %+v", mine)
	}
	ads.HeaderValue = "Bearer erin-secret"
	theirs, err := svc.Create(ctx(), erin, ads)
	if err != nil {
		t.Fatalf("erin could not use the name dana did: %v", err)
	}
	if _, err := svc.Create(ctx(), dana, ads); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("dana made a second ads: %v", err)
	}

	// Dana's is not there for Erin, by its id or by the name they share.
	if _, err := svc.Get(ctx(), erin, mine.ID.String()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin read dana's: %v", err)
	}
	if err := svc.Delete(ctx(), erin, mine.ID.String()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin removed dana's: %v", err)
	}
	if got, err := svc.Get(ctx(), erin, "ads"); err != nil || got.ID != theirs.ID {
		t.Errorf("erin's ads = %+v (%v), want her own", got, err)
	}

	// Management sees both by whose they are, and may switch one off, but
	// not change where it goes.
	all, err := svc.List(ctx(), mgmt)
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, c := range all {
		refs = append(refs, c.Ref)
	}
	if !slices.Equal(refs, []string{"dana@codna.test/ads", "erin@codna.test/ads"}) {
		t.Errorf("management sees %v", refs)
	}
	off := false
	if got, err := svc.Update(ctx(), mgmt, "dana@codna.test/ads", connection.Change{Enabled: &off}); err != nil || got.Enabled {
		t.Errorf("management switching dana's off = %+v (%v)", got, err)
	}
	elsewhere := "https://elsewhere.example.com/hook"
	if _, err := svc.Update(ctx(), mgmt, mine.ID.String(), connection.Change{URL: &elsewhere}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management changed where dana's goes: %v", err)
	}

	// Allowed hosts bound where a person's may point, a host allowing its
	// subdomains; the instance's are management's to decide.
	members(t, "example.com")
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "crm", URL: "https://crm.other.org/hook"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("dana pointed one at a host not allowed: %v", err)
	}
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "crm", URL: "https://api.example.com/hook"}); err != nil {
		t.Errorf("dana could not use an allowed host's subdomain: %v", err)
	}
	other := "https://crm.other.org/hook"
	if _, err := svc.Update(ctx(), dana, "crm", connection.Change{URL: &other}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("dana moved one to a host not allowed: %v", err)
	}
	make1(t, connection.Input{Name: "ops", URL: "https://hooks.other.org/x"})

	if _, err := svc.Create(ctx(), domain.Actor{ID: domain.NewID(), Kind: domain.KindAgent}, ads); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("an agent made a connection: %v", err)
	}

	// What people do to their connections is in management's audit, by who
	// they are, and never with a secret.
	rows, err := st.ListManagementAudit(ctx(), sqlcgen.ListManagementAuditParams{RowLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var byDana int
	for _, a := range rows {
		if bytes.Contains(a.Details, []byte("secret")) {
			t.Errorf("the audit holds a secret: %s", a.Details)
		}
		var d map[string]any
		_ = json.Unmarshal(a.Details, &d)
		if a.Action == "connection.create" && a.Via == "person" && d["by"] == dana.ID.String() {
			byDana++
		}
	}
	if byDana != 2 {
		t.Errorf("the audit has %d of dana's connections, want 2 (ads and crm)", byDana)
	}
}

// A connection shared with a person or a group is theirs to use by its name,
// and only its owner changes it. When names collide, the script says whose.
func TestASharedConnectionIsUsedByItsNameAndChangedOnlyByItsOwner(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	sh := withSharing(t)
	dana, erin, frank, gita := person(t, "dana"), person(t, "erin"), person(t, "frank"), person(t, "gita")

	ads, err := sh.Create(ctx(), dana, connection.Input{Name: "ads", URL: "https://ads.example.com/hook"})
	if err != nil {
		t.Fatal(err)
	}
	if _, reason := sh.Usable(ctx(), erin, "ads"); reason == "" {
		t.Fatal("erin used dana's before it was shared")
	}
	if _, err := sh.Share(ctx(), dana, "ads", "erin@codna.test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Share(ctx(), erin, ads.ID.String(), "frank@codna.test", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin shared what is dana's: %v", err)
	}
	if _, err := sh.Share(ctx(), mgmt, ads.ID.String(), "frank@codna.test", ""); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management shared dana's: %v", err)
	}

	got, reason := sh.Usable(ctx(), erin, "ads")
	if reason != "" || got.ID != ads.ID || got.Label() != "dana@codna.test/ads" {
		t.Fatalf("erin's ads = %+v (%s), want dana's", got, reason)
	}
	if list, _ := sh.List(ctx(), erin); len(list) != 1 || list[0].Ref != "ads" || list[0].Owner.Email != "dana@codna.test" {
		t.Errorf("erin sees %+v", list)
	}
	if _, err := sh.Update(ctx(), erin, ads.ID.String(), connection.Change{Description: new(string)}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin changed dana's: %v", err)
	}
	if told(t, erin, connection.NotifyShared) != 1 || told(t, dana, connection.NotifyShared) != 0 {
		t.Error("erin should be told, and dana not")
	}
	if g, _ := sh.Get(ctx(), dana, "ads"); len(g.Shared) != 1 || g.Shared[0].Ref() != "erin@codna.test" {
		t.Errorf("dana sees it shared with %+v", g.Shared)
	}

	// Two shared with Frank under one name: the bare name is refused, with
	// the full forms. Erin's own wins for her.
	if _, err := sh.Share(ctx(), dana, "ads", "everyone", ""); err != nil {
		t.Fatal(err)
	}
	erins, err := sh.Create(ctx(), erin, connection.Input{Name: "ads", URL: "https://ads2.example.com/hook"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Share(ctx(), erin, "ads", "frank@codna.test", ""); err != nil {
		t.Fatal(err)
	}
	if _, reason := sh.Usable(ctx(), frank, "ads"); !strings.Contains(reason, "dana@codna.test/ads") || !strings.Contains(reason, "erin@codna.test/ads") {
		t.Errorf("frank's bare ads = %q, want both full forms", reason)
	}
	if c, reason := sh.Usable(ctx(), frank, "erin@codna.test/ads"); reason != "" || c.ID != erins.ID {
		t.Errorf("frank naming erin's = %+v (%s)", c, reason)
	}
	if c, _ := sh.Usable(ctx(), erin, "ads"); c.ID != erins.ID {
		t.Errorf("erin's bare ads = %+v, want her own", c)
	}

	// Gita has dana's through Everyone and no other, so her bare name is
	// dana's, until the instance has an ads: then the bare name is the
	// instance's for everyone who has none of their own, whatever was shared
	// with them, and a shared one is named in full. Sharing an ads with
	// someone does not make their scripts send to it.
	if c, _ := sh.Usable(ctx(), gita, "ads"); c.ID != ads.ID {
		t.Errorf("gita's bare ads = %+v, want dana's, shared with everyone", c)
	}
	inst := make1(t, connection.Input{Name: "ads", URL: "https://hooks.example.com/i"})
	if c, reason := sh.Usable(ctx(), frank, "instance/ads"); reason != "" || c.ID != inst.ID {
		t.Errorf("frank naming the instance's = %+v (%s)", c, reason)
	}
	for who, p := range map[string]domain.Actor{"gita": gita, "frank": frank} {
		if c, reason := sh.Usable(ctx(), p, "ads"); reason != "" || c.ID != inst.ID {
			t.Errorf("%s's bare ads = %+v (%s), want the instance's, not one shared with them", who, c, reason)
		}
	}
	if c, reason := sh.Usable(ctx(), gita, "dana@codna.test/ads"); reason != "" || c.ID != ads.ID {
		t.Errorf("gita naming dana's = %+v (%s)", c, reason)
	}
	if c, _ := sh.Usable(ctx(), erin, "ads"); c.ID != erins.ID {
		t.Errorf("erin's bare ads = %+v, want her own still", c)
	}
	list, err := sh.List(ctx(), gita)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		want := "ads"
		if c.Owner != nil {
			want = c.Label()
		}
		if c.Name == "ads" && c.Ref != want {
			t.Errorf("gita's list names %s as %q, want %q", c.Label(), c.Ref, want)
		}
	}

	// Unshared, the next run is refused, and erin is told.
	if err := sh.Unshare(ctx(), dana, "ads", "everyone"); err != nil {
		t.Fatal(err)
	}
	if err := sh.Unshare(ctx(), dana, "ads", "erin@codna.test"); err != nil {
		t.Fatal(err)
	}
	if _, reason := sh.Usable(ctx(), erin, "dana@codna.test/ads"); reason == "" {
		t.Error("erin still uses dana's once unshared")
	}
	if told(t, erin, connection.NotifyUnshared) != 1 {
		t.Error("erin was not told")
	}
	if c, _ := sh.Usable(ctx(), gita, "ads"); c.ID != inst.ID {
		t.Errorf("gita's bare ads = %+v, want the instance's again", c)
	}

	// Once its owner has left, it stops.
	if _, err := people.New(st).SetActive(ctx(), mgmt, erin.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, reason := sh.Usable(ctx(), frank, "erin@codna.test/ads"); !strings.Contains(reason, "left") {
		t.Errorf("frank still uses erin's after she left: %q", reason)
	}
}

// Handed over, a departed person's connections arrive switched off under a
// name free among the new owner's, still shared as they were.
func TestADepartedPersonsConnectionsGoWithTheirAutomations(t *testing.T) {
	reset(t)
	members(t)
	sh := withSharing(t)
	dana, erin := person(t, "dana"), person(t, "erin")
	person(t, "frank")
	if _, err := sh.Create(ctx(), dana, connection.Input{Name: "ads", URL: "https://ads.example.com/hook"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Share(ctx(), dana, "ads", "frank@codna.test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Create(ctx(), erin, connection.Input{Name: "ads", URL: "https://ads2.example.com/hook"}); err != nil {
		t.Fatal(err)
	}

	ppl := people.New(st)
	if _, err := ppl.SetActive(ctx(), mgmt, dana.ID, false); err != nil {
		t.Fatal(err)
	}
	tr, err := ppl.Transfer(ctx(), mgmt, dana.ID, "erin@codna.test", people.TransferOptions{Automations: true})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Connections != 1 {
		t.Errorf("moved %d connections, want 1", tr.Connections)
	}
	got, err := sh.Get(ctx(), erin, "ads-2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Owner.ID != erin.ID || len(got.Shared) != 1 || got.Shared[0].Ref() != "frank@codna.test" {
		t.Errorf("handed over = %+v", got)
	}
}
