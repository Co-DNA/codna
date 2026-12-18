package teams

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "teams")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping teams integration tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

// fakeGraph plays Microsoft's token endpoint and the few Graph calls the
// importer makes, for one tenant whose users and recordings a test sets.
type fakeGraph struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	users      map[string]string // email -> Microsoft user ID
	recordings map[string][]Recording
	content    map[string][]byte // recording ID -> bytes
	subjects   map[string]string // meeting ID -> subject
	// invited is each meeting's invitation, the organiser aside; refuseInvited
	// makes Microsoft time out when asked for one.
	invited       map[string][]Invited
	refuseInvited bool
	// deltaAsked counts the calls made with a delta link, by user ID.
	deltaAsked map[string]int
	// gone makes the next delta link answer 410, as Microsoft does once it
	// has forgotten one.
	gone bool
	// stuck makes every delta link time out, as Microsoft's gateway can for
	// a saved one while a fresh list for the same person still answers.
	stuck bool
	// down makes every Graph call time out, as when Microsoft answers nobody.
	down bool
	// cut makes a download end early, with Content-Length still the whole.
	cut       bool
	tokens    int
	refuseAll bool
}

func newFakeGraph(t *testing.T) *fakeGraph {
	f := &fakeGraph{t: t, users: map[string]string{}, recordings: map[string][]Recording{},
		content: map[string][]byte{}, subjects: map[string]string{}, deltaAsked: map[string]int{},
		invited: map[string][]Invited{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGraph) graph() *Graph { return f.graphAs("8be88dcf-0000-0000-0000-000000000000") }

// graphAs is a client for this fake Microsoft, as the app of another tenant.
func (f *fakeGraph) graphAs(tenant string) *Graph {
	return NewGraph(tenant, "client", "secret",
		WithEndpoints(f.srv.URL+"/login", f.srv.URL+"/v1.0"), WithHTTPClient(f.srv.Client()))
}

func (f *fakeGraph) add(userID string, r Recording, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.RecordingContentURL = f.srv.URL + "/v1.0/users/" + userID + "/onlineMeetings/" + r.MeetingID + "/recordings/" + r.ID + "/content"
	r.Organizer.User.ID = userID
	f.recordings[userID] = append(f.recordings[userID], r)
	f.content[r.ID] = body
}

func (f *fakeGraph) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.Path
	if strings.HasPrefix(p, "/login/") {
		if r.FormValue("client_secret") != "secret" || r.FormValue("grant_type") != "client_credentials" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret."}`)
			return
		}
		f.tokens++
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok" || f.refuseAll {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"Forbidden","message":"No application access policy."}}`)
		return
	}
	if f.down {
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = io.WriteString(w, `{"error":{"code":"UnknownError","message":""}}`)
		return
	}
	p = strings.TrimPrefix(p, "/v1.0")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "users":
		id, ok := f.users[strings.ToLower(parts[1])]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"Request_ResourceNotFound","message":"Resource does not exist."}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(User{ID: id, Mail: parts[1], UserPrincipalName: parts[1]})
	case len(parts) == 1 && parts[0] == "users":
		_ = json.NewEncoder(w).Encode(map[string]any{"value": []User{}})
	case (len(parts) == 4 || len(parts) == 5 && parts[4] == "delta") && strings.HasPrefix(parts[3], "getAllRecordings("):
		uid := parts[1]
		if r.URL.Query().Get("$deltatoken") != "" {
			f.deltaAsked[uid]++
			if f.gone {
				f.gone = false
				w.WriteHeader(http.StatusGone)
				_, _ = io.WriteString(w, `{"error":{"code":"syncStateNotFound","message":"The delta token has expired."}}`)
				return
			}
			if f.stuck {
				w.WriteHeader(http.StatusGatewayTimeout)
				_, _ = io.WriteString(w, `{"error":{"code":"UnknownError","message":""}}`)
				return
			}
		}
		// The first page carries nothing but a next link, as Microsoft's does;
		// the next has every recording and the delta link.
		if r.URL.Query().Get("$skiptoken") == "" && r.URL.Query().Get("$deltatoken") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"value": []any{},
				"@odata.nextLink": f.srv.URL + "/v1.0" + p + "?$skiptoken=1"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": f.recordings[uid],
			"@odata.deltaLink": f.srv.URL + "/v1.0" + p + "?$deltatoken=d"})
	case len(parts) == 4 && parts[2] == "onlineMeetings":
		if r.URL.Query().Get("$select") != "participants" {
			_ = json.NewEncoder(w).Encode(map[string]string{"subject": f.subjects[parts[3]]})
			return
		}
		if f.refuseInvited {
			w.WriteHeader(http.StatusGatewayTimeout)
			_, _ = io.WriteString(w, `{"error":{"code":"UnknownError","message":""}}`)
			return
		}
		type who struct {
			UPN      string         `json:"upn"`
			Identity map[string]any `json:"identity"`
		}
		as := func(in Invited) who {
			return who{UPN: in.Address, Identity: map[string]any{"user": map[string]string{"id": in.MsUserID}}}
		}
		attendees := []who{}
		for _, in := range f.invited[parts[3]] {
			attendees = append(attendees, as(in))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"participants": map[string]any{
			"organizer": as(Invited{MsUserID: parts[1]}), "attendees": attendees}})
	case len(parts) == 7 && parts[6] == "content":
		body := f.content[parts[5]]
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		if f.cut {
			_, _ = w.Write(body[:len(body)/2])
			return
		}
		_, _ = w.Write(body)
	default:
		f.t.Errorf("fake graph: unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

// media is bytes that sniff as audio: a WAV header and some sound.
func media(n int, seed byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	for i := 0; i < n; i++ {
		b.WriteByte(byte(i) ^ seed)
	}
	return b.Bytes()
}

type harness struct {
	t     *testing.T
	ctx   context.Context
	graph *fakeGraph
	recs  *recording.Service
	blobs storage.Store
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	ctx := context.Background()
	if err := testdb.Reset(ctx, st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, ctx: ctx, graph: newFakeGraph(t), blobs: blobs,
		recs: recording.New(st, ingest.New(st, blobs), blobs)}
}

func (h *harness) service(organisers ...string) *Service {
	return New(st, h.graph.graph(), h.recs, organisers)
}

func (h *harness) person(email string) domain.Actor {
	h.t.Helper()
	u, err := st.CreateUser(h.ctx, sqlcgen.CreateUserParams{ID: domain.NewID(), Email: email, Name: strings.Split(email, "@")[0]})
	if err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Via: domain.AuthSession}
}

func (h *harness) run(s *Service) Report {
	h.t.Helper()
	rep, err := s.RunOnce(h.ctx)
	if err != nil {
		h.t.Fatalf("run: %v", err)
	}
	return rep
}

func at(s string) *time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return &t
}

func TestARecordingIsFiledForItsOrganiserOnce(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	body := media(5000, 1)
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1", CreatedDateTime: at("2026-11-12T09:00:00Z")}, body)
	h.graph.subjects["mtg-1"] = "Weekly risk review"
	s := h.service("Dana@Bank.test")

	rep := h.run(s)
	if rep.Listed != 1 || rep.Filed != 1 {
		t.Fatalf("first run: %+v, want 1 listed and 1 filed", rep)
	}
	mine, err := h.recs.List(h.ctx, dana, false, 10)
	if err != nil || len(mine) != 1 {
		t.Fatalf("dana's recordings: %v, %v", mine, err)
	}
	got := mine[0]
	if got.Title != "Weekly risk review (2026-11-12 09:00 UTC)" {
		t.Errorf("title %q", got.Title)
	}
	if got.Source != recording.SourceTeams {
		t.Errorf("source %q, want teams", got.Source)
	}
	m, err := h.recs.Media(h.ctx, *got.Document)
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := io.ReadAll(m.Body)
	m.Body.Close()
	if !bytes.Equal(kept, body) {
		t.Errorf("kept %d bytes, want the %d downloaded", len(kept), len(body))
	}

	// The next run asks only for what is new, and a recording Graph lists
	// again is not filed twice.
	rep = h.run(s)
	if rep.Listed != 0 || rep.Filed != 0 || h.graph.deltaAsked["ms-dana"] != 1 {
		t.Fatalf("second run: %+v, delta asked %d times; want nothing new, asked by delta link once", rep, h.graph.deltaAsked["ms-dana"])
	}
	if mine, _ := h.recs.List(h.ctx, dana, false, 10); len(mine) != 1 {
		t.Errorf("dana has %d recordings after the second run, want 1", len(mine))
	}
}

func TestAForgottenDeltaLinkStartsTheListAgainWithoutRefiling(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))
	s := h.service("dana@bank.test")
	h.run(s)

	h.graph.gone = true
	h.graph.add("ms-dana", Recording{ID: "rec-2", MeetingID: "mtg-2"}, media(3000, 2))
	rep := h.run(s)
	if rep.Listed != 1 || rep.Filed != 1 {
		t.Fatalf("after the link was forgotten: %+v, want only the new recording listed and filed", rep)
	}
	if mine, _ := h.recs.List(h.ctx, dana, false, 10); len(mine) != 2 {
		t.Errorf("dana has %d recordings, want 2", len(mine))
	}
}

func TestADeltaLinkMicrosoftTimesOutOnStartsTheListAgain(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))
	s := h.service("dana@bank.test")
	h.run(s)

	h.graph.stuck = true
	h.graph.add("ms-dana", Recording{ID: "rec-2", MeetingID: "mtg-2"}, media(3000, 2))
	rep := h.run(s)
	if rep.Listed != 1 || rep.Filed != 1 {
		t.Fatalf("with the saved link timing out: %+v, want the new recording listed and filed", rep)
	}
	if mine, _ := h.recs.List(h.ctx, dana, false, 10); len(mine) != 2 {
		t.Errorf("dana has %d recordings, want 2", len(mine))
	}
	people, err := Organisers(h.ctx, st, []string{"dana@bank.test"})
	if err != nil || len(people) != 1 {
		t.Fatalf("organisers: %v %+v", err, people)
	}
	if people[0].LastError != "" {
		t.Errorf("dana's list shows trouble %q after it was started again and answered", people[0].LastError)
	}

	// Still timing out next run: started again once more, nothing kept twice.
	if rep := h.run(s); rep.Listed != 0 || rep.Filed != 0 {
		t.Errorf("the run after: %+v, want nothing new", rep)
	}
	if h.graph.deltaAsked["ms-dana"] != 2 {
		t.Errorf("the saved link was asked %d times, want once a run", h.graph.deltaAsked["ms-dana"])
	}
}

func TestARecordingWaitsForItsOrganisersAccount(t *testing.T) {
	h := newHarness(t)
	h.graph.users["nino@bank.test"] = "ms-nino"
	h.graph.add("ms-nino", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))
	s := h.service("nino@bank.test")

	rep := h.run(s)
	if rep.Unmatched != 1 || rep.Filed != 0 {
		t.Fatalf("no account yet: %+v, want it unmatched", rep)
	}
	list, _ := List(h.ctx, st, false, 10)
	if len(list) != 1 || list[0].Status != StatusUnmatched {
		t.Fatalf("list: %+v", list)
	}

	// Their first sign-in makes the account; the next look files it.
	nino := h.person("nino@bank.test")
	s.now = func() time.Time { return time.Now().Add(-time.Hour) }
	_ = st.TeamsRecordingUnmatched(h.ctx, sqlcgen.TeamsRecordingUnmatchedParams{GraphID: "rec-1", NextTryAt: time.Now().Add(-time.Minute)})
	rep = h.run(s)
	if rep.Filed != 1 {
		t.Fatalf("with an account: %+v, want it filed", rep)
	}
	if mine, _ := h.recs.List(h.ctx, nino, false, 10); len(mine) != 1 {
		t.Errorf("nino has %d recordings, want 1", len(mine))
	}
}

func TestManagementGivesOrThrowsAwayARecordingNobodyMatched(t *testing.T) {
	h := newHarness(t)
	h.graph.users["gone@bank.test"] = "ms-gone"
	h.graph.add("ms-gone", Recording{ID: "rec-given-1", MeetingID: "mtg-1"}, media(3000, 1))
	h.graph.add("ms-gone", Recording{ID: "rec-thrown-2", MeetingID: "mtg-2"}, media(3000, 2))
	s := h.service("gone@bank.test")
	h.run(s)
	lead := h.person("lead@bank.test")
	mgmt := domain.Actor{ID: domain.ManagementID, Kind: domain.KindManagement}

	if _, err := Assign(h.ctx, st, mgmt, "rec-given", lead.ID); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if _, err := Discard(h.ctx, st, mgmt, "rec-thrown"); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if _, err := Discard(h.ctx, st, mgmt, "rec-"); err == nil {
		t.Error("a prefix under 6 characters was taken")
	}
	rep := h.run(s)
	if rep.Filed != 1 {
		t.Fatalf("after assign: %+v, want the given one filed", rep)
	}
	if mine, _ := h.recs.List(h.ctx, lead, false, 10); len(mine) != 1 {
		t.Errorf("lead has %d recordings, want 1", len(mine))
	}
	all, _ := List(h.ctx, st, true, 10)
	statuses := map[string]string{}
	for _, f := range all {
		statuses[f.GraphID] = f.Status
	}
	if statuses["rec-given-1"] != StatusFiled || statuses["rec-thrown-2"] != StatusDiscarded {
		t.Errorf("statuses %v", statuses)
	}
	if _, err := Assign(h.ctx, st, mgmt, "rec-thrown", lead.ID); err == nil {
		t.Error("a discarded recording was given to someone")
	}
}

// Recordings of one meeting share the first hundred or so characters of their
// Graph IDs. The list still tells them apart, and each is settled by its own ID.
func TestRecordingsOfOneMeetingHaveTheirOwnIDs(t *testing.T) {
	h := newHarness(t)
	h.graph.users["gone@bank.test"] = "ms-gone"
	shared := strings.Repeat("MeetingSharedPrefix", 8)
	h.graph.add("ms-gone", Recording{ID: shared + "-first", MeetingID: "mtg-1"}, media(3000, 1))
	h.graph.add("ms-gone", Recording{ID: shared + "-second", MeetingID: "mtg-1"}, media(3000, 2))
	h.run(h.service("gone@bank.test"))
	lead := h.person("lead@bank.test")
	mgmt := domain.Actor{ID: domain.ManagementID, Kind: domain.KindManagement}

	all, _ := List(h.ctx, st, true, 10)
	if len(all) != 2 || all[0].ID == all[1].ID || len(all[0].ID) != 10 {
		t.Fatalf("ids %+v, want two different 10-character IDs", all)
	}
	var second Fetched
	for _, f := range all {
		if f.GraphID == shared+"-second" {
			second = f
		}
	}
	if _, err := Assign(h.ctx, st, mgmt, strings.ToUpper(second.ID), lead.ID); err != nil {
		t.Fatalf("assign by the listed ID: %v", err)
	}
	if _, err := Discard(h.ctx, st, mgmt, shared[:20]); err == nil {
		t.Error("a Graph ID prefix both recordings share was taken as one")
	}
	if rep := h.run(h.service("gone@bank.test")); rep.Filed != 1 {
		t.Fatalf("after assign: %+v, want the second one filed", rep)
	}
	all, _ = List(h.ctx, st, true, 10)
	for _, f := range all {
		if want := map[bool]string{true: StatusFiled, false: StatusUnmatched}[f.GraphID == second.GraphID]; f.Status != want {
			t.Errorf("%s is %s, want %s", f.GraphID[len(shared):], f.Status, want)
		}
	}
}

func TestADownloadCutShortIsTriedAgainNotFiledHalf(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(20000, 1))
	h.graph.cut = true
	s := h.service("dana@bank.test")

	rep := h.run(s)
	if rep.Failed != 1 || rep.Filed != 0 {
		t.Fatalf("cut short: %+v, want a failed try", rep)
	}
	if mine, _ := h.recs.List(h.ctx, dana, false, 10); len(mine) != 0 {
		t.Fatalf("a half recording was filed: %+v", mine)
	}
	list, _ := List(h.ctx, st, false, 10)
	if len(list) != 1 || list[0].Attempts != 1 || list[0].Status != StatusWaiting || !list[0].NextTryAt.After(time.Now()) {
		t.Fatalf("after the failure: %+v", list)
	}
}

func TestOnlyThePeopleListedAreAskedAbout(t *testing.T) {
	h := newHarness(t)
	h.person("dana@bank.test")
	h.person("other@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.users["other@bank.test"] = "ms-other"
	h.graph.add("ms-other", Recording{ID: "rec-x", MeetingID: "mtg-x"}, media(3000, 1))
	// Graph naming another organiser in dana's list is not trusted either.
	h.graph.add("ms-dana", Recording{ID: "rec-y", MeetingID: "mtg-y"}, media(3000, 2))
	h.graph.recordings["ms-dana"][0].Organizer.User.ID = "ms-other"

	rep := h.run(h.service("dana@bank.test"))
	if rep.Listed != 0 || rep.Filed != 0 {
		t.Fatalf("%+v: nothing of anyone else's should be kept", rep)
	}
}

// A listed @domain covers every person with an account at that domain, as
// they come. Someone there without Teams fails nobody else's run, and people
// elsewhere, agents and people who left are never asked about.
func TestADomainCoversEveryoneWithAnAccountThere(t *testing.T) {
	h := newHarness(t)
	h.person("dana@bank.test")
	h.person("nomicrosoft@bank.test") // has no Microsoft account
	h.person("outside@else.test")
	left := h.person("left@bank.test")
	if _, err := st.Pool().Exec(h.ctx, "UPDATE users SET is_active = false WHERE id = $1", left.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(h.ctx, "UPDATE users SET kind = 'agent' WHERE email = $1", h.person("bot@bank.test").Email); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"dana", "outside", "left", "bot"} {
		addr := e + "@bank.test"
		if e == "outside" {
			addr = "outside@else.test"
		}
		h.graph.users[addr] = "ms-" + e
		h.graph.add("ms-"+e, Recording{ID: "rec-" + e, MeetingID: "mtg-" + e}, media(3000, 1))
	}
	s := h.service("@BANK.test")

	rep := h.run(s) // h.run fails the test on an error: nomicrosoft@ must not cause one
	if rep.Organised != 2 || rep.Filed != 1 {
		t.Fatalf("%+v: want dana and nomicrosoft asked about, and only dana's recording filed", rep)
	}
	all, _ := List(h.ctx, st, true, 10)
	if len(all) != 1 || all[0].GraphID != "rec-dana" {
		t.Fatalf("kept %+v, want only dana's", all)
	}

	// Someone new at the domain is covered from their first sign-in on.
	h.person("nino@bank.test")
	h.graph.users["nino@bank.test"] = "ms-nino"
	h.graph.add("ms-nino", Recording{ID: "rec-nino", MeetingID: "mtg-nino"}, media(3000, 2))
	if rep := h.run(s); rep.Filed != 1 {
		t.Fatalf("after nino joined: %+v, want nino's recording filed", rep)
	}

	people, err := Organisers(h.ctx, st, []string{"@bank.test"})
	if err != nil {
		t.Fatal(err)
	}
	via := map[string]string{}
	for _, p := range people {
		if p.Listed {
			via[p.Email] = p.Via
		}
	}
	if len(via) != 3 || via["dana@bank.test"] != "bank.test" || via["nomicrosoft@bank.test"] != "bank.test" {
		t.Errorf("status lists %v, want dana, nino and nomicrosoft via bank.test", via)
	}
}

// A company in two Microsoft tenants: each person is fetched through their own
// tenant's app, and their recordings are downloaded with it. A Graph client
// refuses a URL that is not its own, so a recording fetched with the wrong
// tenant's app fails instead of passing quietly.
func TestTwoTenantsFetchTheirOwnPeople(t *testing.T) {
	h := newHarness(t)
	second := newFakeGraph(t)
	h.person("dana@bank.test")
	h.person("nino@sister.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-dana", MeetingID: "mtg-1"}, media(3000, 1))
	second.users["nino@sister.test"] = "ms-nino"
	second.add("ms-nino", Recording{ID: "rec-nino", MeetingID: "mtg-2"}, media(3000, 2))

	s := New(st, h.graph.graph(), h.recs, []string{"@bank.test"},
		WithTenant(second.graphAs("fe74fd08-0000-0000-0000-000000000000"), []string{"@sister.test"}))
	rep := h.run(s)
	if rep.Organised != 2 || rep.Filed != 2 || rep.Failed != 0 {
		t.Fatalf("%+v: want dana and nino asked about through their own tenants, both filed", rep)
	}
	people, _ := Organisers(h.ctx, st, []string{"@bank.test", "@sister.test"})
	tenants := map[string]string{}
	for _, p := range people {
		tenants[p.Email] = p.Tenant
	}
	if tenants["dana@bank.test"] != "8be88dcf-0000-0000-0000-000000000000" || tenants["nino@sister.test"] != "fe74fd08-0000-0000-0000-000000000000" {
		t.Errorf("tenants %v", tenants)
	}

	// Someone found before there could be two tenants belongs to the first.
	if _, err := st.Pool().Exec(h.ctx, "UPDATE teams_organisers SET tenant_id = NULL WHERE email = 'dana@bank.test'"); err != nil {
		t.Fatal(err)
	}
	h.run(s)
	people, _ = Organisers(h.ctx, st, []string{"@bank.test"})
	for _, p := range people {
		if p.Email == "dana@bank.test" && p.Tenant != "8be88dcf-0000-0000-0000-000000000000" {
			t.Errorf("dana's tenant after the claim: %q", p.Tenant)
		}
	}

	// Moved to the other tenant's list by address: said, not fetched twice.
	moved := New(st, h.graph.graph(), h.recs, []string{"@bank.test"},
		WithTenant(second.graphAs("fe74fd08-0000-0000-0000-000000000000"), []string{"@sister.test", "dana@bank.test"}))
	if _, err := moved.RunOnce(h.ctx); err == nil || !strings.Contains(err.Error(), "found in tenant 8be88dcf") {
		t.Errorf("dana listed in both: %v, want her said to be found in the first tenant", err)
	}
}

func TestAnUnknownOrganiserIsReportedAndTheRestGoOn(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1"}, media(3000, 1))

	rep, err := h.service("nobody@bank.test", "dana@bank.test").RunOnce(h.ctx)
	if err == nil || !strings.Contains(err.Error(), "nobody@bank.test") {
		t.Fatalf("err %v, want one naming the unknown organiser", err)
	}
	if rep.Filed != 1 {
		t.Fatalf("%+v: dana's recording should be filed all the same", rep)
	}
	if mine, _ := h.recs.List(h.ctx, dana, false, 10); len(mine) != 1 {
		t.Errorf("dana has %d recordings", len(mine))
	}
	people, _ := Organisers(h.ctx, st, []string{"nobody@bank.test", "dana@bank.test"})
	if len(people) != 2 {
		t.Errorf("organisers %+v, want both, the unknown one not yet found", people)
	}
}

func TestAWrongSecretIsReportedInMicrosoftsWords(t *testing.T) {
	f := newFakeGraph(t)
	g := NewGraph("8be88dcf-0000-0000-0000-000000000000", "client", "wrong",
		WithEndpoints(f.srv.URL+"/login", f.srv.URL+"/v1.0"), WithHTTPClient(f.srv.Client()))
	_, err := g.UserByEmail(context.Background(), "dana@bank.test")
	var ge *GraphError
	if !errors.As(err, &ge) || ge.Code != "invalid_client" || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("err %v, want Microsoft's invalid_client and never the secret", err)
	}
}

func TestTheTokenIsSentOnlyToGraph(t *testing.T) {
	f := newFakeGraph(t)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the app's token went to %s", r.URL)
	}))
	defer elsewhere.Close()
	_, err := f.graph().Recordings(context.Background(), elsewhere.URL+"/steal?$skiptoken=1")
	if err == nil {
		t.Fatal("a link off Graph was followed")
	}
}

func TestTitles(t *testing.T) {
	when := at("2026-11-12T09:30:00Z")
	for _, c := range []struct {
		subject string
		at      *time.Time
		want    string
	}{
		{"Board", when, "Board (2026-11-12 09:30 UTC)"},
		{"", when, "Teams meeting, 2026-11-12 09:30 UTC"},
		{"Board", nil, "Board"},
		{"", nil, "Teams meeting"},
	} {
		if got := Title(c.subject, c.at); got != c.want {
			t.Errorf("Title(%q, %v) = %q, want %q", c.subject, c.at, got, c.want)
		}
	}
}
