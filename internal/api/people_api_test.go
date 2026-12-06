package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// managementClient is what a console holds: a manage token, presented as a
// bearer, with no cookies and no person behind it.
func managementClient(t *testing.T) *client {
	t.Helper()
	_, secret, err := authSvc.IssueToken(context.Background(),
		domain.Management(domain.AuthCLI, uuid.Nil), "console", "", 0)
	if err != nil {
		t.Fatalf("issue a management token: %v", err)
	}
	c := newClient(t)
	c.auth = secret
	return c
}

// personClient adds someone and signs them in.
func personClient(t *testing.T, email, name string) *client {
	t.Helper()
	makeUser(t, email, name, testPassword)
	c := newClient(t)
	c.login(email, testPassword)
	return c
}

// createGroup makes a group through management and returns its id.
func createGroup(t *testing.T, m *client, name string) string {
	t.Helper()
	status, body := m.do("POST", "/api/groups", map[string]string{"name": name})
	if status != http.StatusCreated {
		t.Fatalf("create group %s: status %d: %v", name, status, body)
	}
	id, _ := body["group"].(map[string]any)["id"].(string)
	return id
}

// writeDoc makes a wiki document as a person and returns its id.
func writeDoc(t *testing.T, c *client, title string) string {
	t.Helper()
	status, body := c.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": title, "content": "# " + title + "\n",
	})
	if status != http.StatusCreated {
		t.Fatalf("create %s: status %d: %v", title, status, body)
	}
	return docID(body)
}

func groupBySlug(t *testing.T, body map[string]any, slug string) map[string]any {
	t.Helper()
	for _, g := range body["groups"].([]any) {
		if group, _ := g.(map[string]any); group["slug"] == slug {
			return group
		}
	}
	t.Fatalf("no group %q in %v", slug, body["groups"])
	return nil
}

func errMessage(body map[string]any) string {
	if e, ok := body["error"].(map[string]any); ok {
		if msg, ok := e["message"].(string); ok {
			return msg
		}
	}
	return ""
}

func TestGroupsAreCreatedAndFilled(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := personClient(t, "dana@codna.test", "Dana")

	status, body := m.do("POST", "/api/groups", map[string]string{
		"name": "Ops Team", "description": "Runs production",
	})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, body)
	}
	group, _ := body["group"].(map[string]any)
	if group["slug"] != "ops-team" || group["kind"] != "custom" {
		t.Errorf("group = %v, want a custom group with a slug from its name", group)
	}
	id, _ := group["id"].(string)

	status, body = m.do("POST", "/api/groups/"+id+"/members", map[string]string{
		"user": "dana@codna.test",
	})
	if status != http.StatusCreated {
		t.Fatalf("add member: status %d: %v", status, body)
	}

	status, body = m.do("GET", "/api/groups/"+id+"/members", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if members, _ := body["members"].([]any); len(members) != 1 {
		t.Fatalf("members = %v", body["members"])
	}

	// The member count is what someone reads before sharing with a group.
	_, body = dana.do("GET", "/api/groups", nil)
	if count, _ := groupBySlug(t, body, "ops-team")["member_count"].(float64); count != 1 {
		t.Errorf("member_count = %v, want 1", count)
	}

	// Being added to a group is being given what it can see: Dana is told.
	_, body = dana.do("GET", "/api/me/notifications", nil)
	told := false
	for _, n := range body["notifications"].([]any) {
		if note, _ := n.(map[string]any); note["type"] == "group.added" {
			told = true
		}
	}
	if !told {
		t.Errorf("Dana was not told she joined a group: %v", body["notifications"])
	}
}

// Membership takes effect on the member's next request, because nothing
// downstream has memorised who is in what.
func TestJoiningAGroupGrantsWhatTheGroupCanSee(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")

	groupID := createGroup(t, m, "Ops")
	docID := writeDoc(t, owner, "Deploy Runbook")
	if status, body := owner.do("POST", "/api/share", map[string]any{
		"documents": []string{docID}, "recipient": "group:ops", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share with group: status %d: %v", status, body)
	}

	// Not yet a member: not visible, and reported as absent rather than denied.
	if status, _ := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusNotFound {
		t.Errorf("status %d before joining, want 404", status)
	}

	if status, body := m.do("POST", "/api/groups/"+groupID+"/members",
		map[string]string{"user": "dana@codna.test"}); status != http.StatusCreated {
		t.Fatalf("add member: %v", body)
	}

	// Now visible, with no reindex and no re-login: the session resolves
	// membership per request.
	if status, body := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusOK {
		t.Errorf("status %d after joining: %v", status, body)
	}
}

func TestLeavingAGroupTakesTheAccessWithIt(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")

	groupID := createGroup(t, m, "Ops")
	m.do("POST", "/api/groups/"+groupID+"/members", map[string]string{"user": "dana@codna.test"})
	docID := writeDoc(t, owner, "Deploy Runbook")
	owner.do("POST", "/api/share", map[string]any{"documents": []string{docID}, "recipient": "group:ops"})

	if status, _ := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusOK {
		t.Fatal("the member could not read the group's document")
	}

	status, _ := m.do("DELETE", "/api/groups/"+groupID+"/members?user=dana@codna.test", nil)
	if status != http.StatusNoContent {
		t.Fatalf("remove member: status %d", status)
	}

	if status, _ := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusNotFound {
		t.Errorf("status %d after leaving, want 404", status)
	}
}

// Running the instance is management's. A group is a statement about who
// people are, and a person who could make one could name it "leadership" and
// add themselves; so no person changes groups or accounts -- including the
// first person, who used to be the admin.
func TestNoPersonChangesGroupsOrAccounts(t *testing.T) {
	setup(t)
	m := managementClient(t)
	first := personClient(t, "first@codna.test", "First")
	dana := makeUser(t, "dana@codna.test", "Dana", testPassword)
	groupID := createGroup(t, m, "Ops")

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/groups", map[string]string{"name": "Leadership"}},
		{"PATCH", "/api/groups/" + groupID, map[string]string{"name": "Mine"}},
		{"DELETE", "/api/groups/" + groupID, nil},
		{"POST", "/api/groups/" + groupID + "/members", map[string]string{"user": "first@codna.test"}},
		{"GET", "/api/users", nil},
		{"POST", "/api/users", map[string]string{"email": "new@codna.test", "name": "New"}},
		{"POST", "/api/users/" + dana.ID.String() + "/active", map[string]bool{"active": false}},
		{"POST", "/api/users/" + dana.ID.String() + "/password", map[string]string{"password": "a-new-password-12"}},
		{"GET", "/api/tokens", nil},
		{"GET", "/api/admin/status", nil},
		{"GET", "/api/manage/audit", nil},
	} {
		status, body := first.do(tc.method, tc.path, tc.body)
		if status != http.StatusForbidden || !strings.Contains(errMessage(body), "management_only") {
			t.Errorf("%s %s: status %d (%q), want 403 management_only", tc.method, tc.path, status, errMessage(body))
		}
	}

	// But listing groups is open: sharing with a group means knowing it exists.
	if status, _ := first.do("GET", "/api/groups", nil); status != http.StatusOK {
		t.Errorf("a person cannot list groups, so they cannot share with one")
	}
	if status, _ := first.do("GET", "/api/me/groups", nil); status != http.StatusOK {
		t.Errorf("a person cannot see their own memberships")
	}
}

// Deleting a group must take its grants with it, or a future group issued the
// same id inherits access nobody granted it.
func TestDeletingAGroupRevokesWhatItCouldSee(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")

	groupID := createGroup(t, m, "Ops")
	m.do("POST", "/api/groups/"+groupID+"/members", map[string]string{"user": "dana@codna.test"})
	docID := writeDoc(t, owner, "Deploy Runbook")
	owner.do("POST", "/api/share", map[string]any{"documents": []string{docID}, "recipient": "group:ops"})

	if status, _ := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusOK {
		t.Fatal("setup: the member could not read the shared document")
	}

	if status, _ := m.do("DELETE", "/api/groups/"+groupID, nil); status != http.StatusNoContent {
		t.Fatal("could not delete the group")
	}

	if status, _ := dana.do("GET", "/api/documents/"+docID, nil); status != http.StatusNotFound {
		t.Errorf("status %d after the group was deleted, want 404", status)
	}
	// And the grant is gone rather than orphaned.
	status, body := owner.do("GET", "/api/documents/"+docID+"/access", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	for _, g := range body["access"].([]any) {
		grant, _ := g.(map[string]any)
		principal, _ := grant["principal"].(map[string]any)
		if principal["type"] == "group" {
			t.Errorf("a grant to the deleted group survived: %v", grant)
		}
	}
	// The lost grant is a revocation like any other: recorded, and queued for
	// the index, which carried the group's key on this document. Through the
	// outbox, so a deletion made without the server's hooks converges too.
	var revoked, queued int
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM access_events WHERE document_id = $1 AND principal_type = 'group' AND action = 'revoked'`,
		docID).Scan(&revoked); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM events WHERE document_id = $1 AND event_type = 'access.revoked'`,
		docID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if revoked != 1 || queued != 1 {
		t.Errorf("access events = %d, outbox events = %d; want one of each", revoked, queued)
	}
}

// Deactivation rather than deletion: a departed colleague authored documents
// and made grants, and deleting the row would attribute all of it to nobody.
func TestDeactivatingAnAccountStopsItSigningIn(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := makeUser(t, "dana@codna.test", "Dana", testPassword)
	signedIn := newClient(t)
	signedIn.login("dana@codna.test", testPassword)

	status, body := m.do("POST", "/api/users/"+dana.ID.String()+"/active",
		map[string]bool{"active": false})
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}

	c := newClient(t)
	status, _ = c.do("POST", "/api/auth/login", map[string]string{
		"email": "dana@codna.test", "password": testPassword,
	})
	if status != http.StatusUnauthorized {
		t.Errorf("a deactivated account signed in: status %d", status)
	}

	// Reactivating does not bring back the sessions deactivation ended:
	// whoever held one has to sign in again.
	if status, _ := m.do("POST", "/api/users/"+dana.ID.String()+"/active",
		map[string]bool{"active": true}); status != http.StatusOK {
		t.Fatalf("reactivate: status %d", status)
	}
	if status, _ := signedIn.do("GET", "/api/auth/me", nil); status != http.StatusUnauthorized {
		t.Errorf("a session from before the deactivation still works: status %d", status)
	}
}

// Everyone is built in: every person is in it, nobody edits it, and its roster
// is not a staff directory.
func TestEveryoneIsBuiltIn(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := personClient(t, "dana@codna.test", "Dana")
	everyone := domain.EveryoneGroupID.String()

	_, body := dana.do("GET", "/api/me/groups", nil)
	mine, _ := body["groups"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["kind"] != "everyone" {
		t.Errorf("a new person's groups = %v, want Everyone", body["groups"])
	}
	_, body = dana.do("GET", "/api/groups", nil)
	if g := groupBySlug(t, body, "everyone"); g["member_count"] != float64(1) || g["kind"] != "everyone" {
		t.Errorf("Everyone = %v, want one person and kind everyone", g)
	}

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/api/groups/" + everyone, map[string]string{"name": "Staff"}},
		{"DELETE", "/api/groups/" + everyone, nil},
		{"POST", "/api/groups/" + everyone + "/members", map[string]string{"user": "dana@codna.test"}},
		{"DELETE", "/api/groups/" + everyone + "/members?user=dana@codna.test", nil},
		{"GET", "/api/groups/" + everyone + "/members", nil},
	} {
		if status, _ := m.do(tc.method, tc.path, tc.body); status != http.StatusConflict {
			t.Errorf("management %s %s: status %d, want 409", tc.method, tc.path, status)
		}
	}
	if status, _ := dana.do("GET", "/api/groups/"+everyone+"/members", nil); status != http.StatusConflict {
		t.Errorf("a person listed Everyone's members: status %d", status)
	}
}

// The people a share field offers are the people the person asking could
// already find out about -- a named group's roster, whoever they shared with,
// whoever shared with them -- and nobody else: not everyone in Everyone, not
// management, not someone deactivated, and not themselves.
func TestThePeopleAPersonCanName(t *testing.T) {
	setup(t)
	m := managementClient(t)
	me := personClient(t, "me@codna.test", "Me")
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "erin@codna.test", "Erin", testPassword)
	frank := personClient(t, "frank@codna.test", "Frank")
	makeUser(t, "gina@codna.test", "Gina", testPassword)
	hank := makeUser(t, "hank@codna.test", "Hank", testPassword)
	// Two people called the same thing come in email order.
	makeUser(t, "sam.b@codna.test", "Sam", testPassword)
	makeUser(t, "sam.a@codna.test", "Sam", testPassword)

	ops := createGroup(t, m, "Ops")
	for _, who := range []string{"me@codna.test", "dana@codna.test", "hank@codna.test", "sam.a@codna.test", "sam.b@codna.test"} {
		if status, body := m.do("POST", "/api/groups/"+ops+"/members", map[string]string{"user": who}); status != http.StatusCreated {
			t.Fatalf("add %s: %d %v", who, status, body)
		}
	}
	if status, body := m.do("POST", "/api/users/"+hank.ID.String()+"/active", map[string]bool{"active": false}); status != http.StatusOK {
		t.Fatalf("deactivate: %d %v", status, body)
	}

	mine := writeDoc(t, me, "Mine")
	if status, body := me.do("POST", "/api/share", map[string]any{
		"documents": []string{mine}, "recipient": "erin@codna.test",
	}); status != http.StatusOK {
		t.Fatalf("share with Erin: %d %v", status, body)
	}
	// A share with Everyone names nobody: Gina stays out of it.
	if status, body := me.do("POST", "/api/share", map[string]any{
		"documents": []string{mine}, "recipient": "everyone",
	}); status != http.StatusOK {
		t.Fatalf("share with Everyone: %d %v", status, body)
	}
	his := writeDoc(t, frank, "His")
	if status, body := frank.do("POST", "/api/share", map[string]any{
		"documents": []string{his}, "recipient": "me@codna.test",
	}); status != http.StatusOK {
		t.Fatalf("share with me: %d %v", status, body)
	}

	status, body := me.do("GET", "/api/me/people", nil)
	if status != http.StatusOK {
		t.Fatalf("people: %d %v", status, body)
	}
	var got []string
	for _, p := range body["people"].([]any) {
		person := p.(map[string]any)
		if person["id"] == nil || person["name"] == nil {
			t.Errorf("person = %v, want an id, a name and an email", person)
		}
		got = append(got, person["email"].(string))
	}
	want := []string{"dana@codna.test", "erin@codna.test", "frank@codna.test", "sam.a@codna.test", "sam.b@codna.test"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("people = %v, want %v", got, want)
	}

	t.Run("someone in no group who has shared with nobody can name only the named groups", func(t *testing.T) {
		gina := newClient(t)
		gina.login("gina@codna.test", testPassword)
		_, body := gina.do("GET", "/api/me/people", nil)
		var got []string
		for _, p := range body["people"].([]any) {
			got = append(got, p.(map[string]any)["email"].(string))
		}
		want := []string{"dana@codna.test", "me@codna.test", "sam.a@codna.test", "sam.b@codna.test"}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("people = %v, want %v", got, want)
		}
	})

	t.Run("management has nobody to name", func(t *testing.T) {
		if status, _ := m.do("GET", "/api/me/people", nil); status != http.StatusForbidden {
			t.Errorf("status %d, want 403", status)
		}
	})
}
