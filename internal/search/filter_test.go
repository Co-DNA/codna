package search_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/search"
)

var (
	userID  = uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	groupID = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
)

// Nobody has no filter. A viewer with no keys -- management, or anyone with
// nothing at all -- gets a clause that matches nothing, never an empty one:
// rendered carelessly, an empty key set hands over the entire knowledge base,
// and does so silently.
func TestAclFilterForAnEmptyKeySetMatchesNothing(t *testing.T) {
	t.Run("management matches nothing", func(t *testing.T) {
		got := search.BuildFilter(search.ViewerFor(domain.Management(domain.AuthToken, uuid.New())), search.Query{})
		if !strings.Contains(got, "acl_read:=__no_principals__") {
			t.Errorf("management filter = %q, want the clause that matches nothing", got)
		}
	})

	t.Run("member with no grants matches nothing", func(t *testing.T) {
		got := search.BuildFilter(search.Viewer{AclKeys: nil}, search.Query{})
		if got == "" {
			t.Fatal("empty filter for a member with no grants: this returns the ENTIRE index")
		}
		if !strings.Contains(got, "acl_read") {
			t.Fatalf("filter = %q, want an acl clause that matches nothing", got)
		}
		// It must not be a clause Typesense would treat as "any value".
		if strings.Contains(got, "acl_read:=[]") {
			t.Fatalf("filter = %q: an empty list is ignored by Typesense", got)
		}
	})

	t.Run("empty slice behaves like nil", func(t *testing.T) {
		nilKeys := search.BuildFilter(search.Viewer{AclKeys: nil}, search.Query{})
		emptyKeys := search.BuildFilter(search.Viewer{AclKeys: []domain.AclKey{}}, search.Query{})
		if nilKeys != emptyKeys {
			t.Errorf("nil = %q but empty slice = %q", nilKeys, emptyKeys)
		}
	})

	t.Run("member with grants filters on their keys", func(t *testing.T) {
		actor := domain.Actor{ID: userID, GroupIDs: []uuid.UUID{groupID}}
		got := search.BuildFilter(search.ViewerFor(actor), search.Query{})
		for _, want := range []string{"user:" + userID.String(), "group:" + groupID.String()} {
			if !strings.Contains(got, want) {
				t.Errorf("filter %q is missing %q", got, want)
			}
		}
	})
}

// Every viewer carries an acl clause, whatever else is filtered.
func TestEveryViewerIsFiltered(t *testing.T) {
	queries := []search.Query{
		{},
		{Text: "anything"},
		{Spaces: []domain.Space{domain.SpaceWiki}},
		{Tags: []string{"runbook"}},
		{Path: "engineering"},
		{Status: domain.StatusActive},
		{Creator: userID.String()},
		{Spaces: []domain.Space{domain.SpaceRaw, domain.SpaceOutput}, Tags: []string{"a", "b"}, Path: "x"},
	}
	viewers := []search.Viewer{
		{AclKeys: nil},
		{AclKeys: []domain.AclKey{domain.NewAclKey(domain.PrincipalUser, userID)}},
	}

	for _, v := range viewers {
		for _, q := range queries {
			got := search.BuildFilter(v, q)
			if !strings.Contains(got, "acl_read") {
				t.Errorf("filter %q for query %+v has no acl clause", got, q)
			}
		}
	}
}

// Hostile values must not escape their clause.
//
// The check is structural: split the filter into top-level clauses -- those
// outside any backtick literal -- and assert exactly one of them constrains
// acl_read. Injected text that ends up inside a backticked literal is inert,
// so counting raw occurrences of "acl_read" would flag harmless cases and miss
// the shape of the actual attack.
func TestFilterValuesCannotBreakOut(t *testing.T) {
	viewer := search.Viewer{AclKeys: []domain.AclKey{domain.NewAclKey(domain.PrincipalUser, userID)}}
	injection := "|| acl_read:=[user:*]"

	cases := []struct {
		name  string
		query search.Query
	}{
		{"tag closes the literal", search.Query{Tags: []string{"x` " + injection + " `y"}}},
		{"tag with bare injection", search.Query{Tags: []string{"runbook " + injection}}},
		{"path", search.Query{Path: "eng` " + injection + " `"}},
		{"creator is unquoted", search.Query{Creator: "u1 " + injection}},
		{"status is unquoted", search.Query{Status: domain.DocumentStatus("active " + injection)}},
		{"space is unquoted", search.Query{Spaces: []domain.Space{domain.Space("wiki " + injection)}}},
		{"newlines", search.Query{Tags: []string{"a\nb"}, Creator: "c\rd"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := search.BuildFilter(viewer, c.query)

			if strings.Count(got, "`")%2 != 0 {
				t.Fatalf("unbalanced backticks: %q", got)
			}

			// A clause constrains acl_read only if it *starts* with it:
			// filter syntax is "field:operator value". The string appearing
			// inside some other clause's value is inert.
			var aclClauses int
			for _, clause := range topLevelClauses(got) {
				if !strings.HasPrefix(clause, "acl_read:") {
					continue
				}
				aclClauses++
				want := "acl_read:=[user:" + userID.String() + "]"
				if clause != want {
					t.Errorf("acl clause = %q, want %q", clause, want)
				}
			}
			if aclClauses != 1 {
				t.Errorf("%d top-level acl clauses in %q, want 1", aclClauses, got)
			}
		})
	}
}

// topLevelClauses splits on " && " or " || " occurring outside backtick
// literals.
//
// Splitting on OR as well as AND is the point. An injected " || acl_read:=..."
// widens the filter rather than narrowing it, so it is the dangerous form --
// and a splitter that only knew about AND would report the whole thing as one
// clause and see nothing wrong.
func topLevelClauses(filter string) []string {
	var (
		out    []string
		cur    strings.Builder
		quoted bool
	)
	for i := 0; i < len(filter); i++ {
		if filter[i] == '`' {
			quoted = !quoted
		}
		if !quoted && (strings.HasPrefix(filter[i:], " && ") || strings.HasPrefix(filter[i:], " || ")) {
			out = append(out, cur.String())
			cur.Reset()
			i += 3
			continue
		}
		cur.WriteByte(filter[i])
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// Unquoted positions accept only an allowlisted charset, because nothing
// delimits them.
func TestBareValuesAreAllowlisted(t *testing.T) {
	got := search.BuildFilter(viewer, search.Query{Creator: "abc-123_x.y:z !@#$%^&*()[]{}|"})
	want := acl + " && created_by:=abc-123_x.y:z"
	if got != want {
		t.Errorf("filter = %q, want %q", got, want)
	}
}

// Every filter starts with the viewer's acl clause; these are about what
// follows it.
var (
	viewer = search.Viewer{AclKeys: []domain.AclKey{domain.NewAclKey(domain.PrincipalUser, userID)}}
	acl    = "acl_read:=[user:" + userID.String() + "]"
)

func TestFilterClauses(t *testing.T) {
	cases := []struct {
		name  string
		query search.Query
		want  string
	}{
		{"status", search.Query{Status: domain.StatusActive}, "status:=active"},
		{"single space", search.Query{Spaces: []domain.Space{domain.SpaceWiki}}, "space:=[wiki]"},
		{"multiple spaces", search.Query{Spaces: []domain.Space{domain.SpaceWiki, domain.SpaceRaw}}, "space:=[wiki,raw]"},
		{"tags are backticked", search.Query{Tags: []string{"a b", "c"}}, "tags:=[`a b`,`c`]"},
		{"a path alone is that one folder", search.Query{Path: "engineering"}, "path:=[`engineering`]"},
		{"paths are folders matched exactly", search.Query{Path: "eng", Paths: []string{"eng", "eng/ops"}}, "path:=[`eng`,`eng/ops`]"},
		{"creator", search.Query{Creator: "u1"}, "created_by:=u1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := search.BuildFilter(viewer, c.query); got != acl+" && "+c.want {
				t.Errorf("filter = %q, want %q", got, c.want)
			}
		})
	}

	t.Run("clauses are ANDed", func(t *testing.T) {
		got := search.BuildFilter(viewer, search.Query{
			Status: domain.StatusActive, Spaces: []domain.Space{domain.SpaceWiki},
		})
		if got != acl+" && status:=active && space:=[wiki]" {
			t.Errorf("filter = %q", got)
		}
	})
}
