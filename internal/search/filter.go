package search

import (
	"fmt"
	"strings"

	"github.com/Co-DNA/codna/internal/domain"
)

// Viewer is who a search runs as: the principal keys that may grant them a
// document. Nothing else -- there is no viewer who sees everything.
type Viewer struct {
	AclKeys []domain.AclKey
}

// ViewerFor builds a Viewer from an actor. Management has no keys, so its
// filter matches nothing, behind the routes that already keep it out.
func ViewerFor(a domain.Actor) Viewer {
	return Viewer{AclKeys: a.AclKeys()}
}

// Query is a search request before it is turned into Typesense parameters.
type Query struct {
	Text   string
	Spaces []domain.Space
	Tags   []string
	// Path confines a search to a folder and what is beneath it. The Searcher
	// turns it into Paths, the folders themselves, because the index matches
	// a path by its words: a prefix of "ops" also caught ops-old.
	Path string
	// Paths are folders matched exactly. Given Path alone, BuildFilter
	// matches that one folder and nothing beneath it.
	Paths   []string
	Status  domain.DocumentStatus
	Creator string
	// Check is where a wiki page's check stands (docs/adr/0056): checked,
	// expired or outdated. Pages indexed before checks were kept carry no
	// state, so unchecked is not a filter here; list_documents has it.
	Check   string
	Page    int
	PerPage int
	// WordsOnly keeps a search to the page's words where search by meaning
	// is on (docs/adr/0064): a search made on every keystroke, of half a
	// word, has no meaning to embed and should not cost an embedding.
	WordsOnly bool
}

// impossibleFilter matches nothing. It is deliberately a value no ACL key can
// take, since keys are always "user:<uuid>" or "group:<uuid>".
const impossibleFilter = "acl_read:=__no_principals__"

// BuildFilter renders the filter_by expression for a query.
//
// Every filter carries exactly one ACL clause. The branch below is the most
// security-sensitive code in CoDNA, because an empty key set -- management, or
// anyone with no keys at all -- looks harmless to a careless implementation:
// rendering it into "acl_read:=[]" makes Typesense ignore the clause and hand
// over the entire knowledge base. That failure is silent, passes any test
// written with a viewer who happens to have a key, and is total. Hence the
// explicit branch, and hence BuildFilter being a pure function with its own
// tests rather than string concatenation at the call site.
func BuildFilter(v Viewer, q Query) string {
	var clauses []string

	switch {
	case len(v.AclKeys) == 0:
		clauses = append(clauses, impossibleFilter)
	default:
		keys := make([]string, 0, len(v.AclKeys))
		for _, k := range v.AclKeys {
			keys = append(keys, safeBareValue(k.String()))
		}
		clauses = append(clauses, fmt.Sprintf("acl_read:=[%s]", strings.Join(keys, ",")))
	}

	if q.Status != "" {
		clauses = append(clauses, "status:="+safeBareValue(string(q.Status)))
	}
	if len(q.Spaces) > 0 {
		spaces := make([]string, 0, len(q.Spaces))
		for _, s := range q.Spaces {
			spaces = append(spaces, safeBareValue(string(s)))
		}
		clauses = append(clauses, fmt.Sprintf("space:=[%s]", strings.Join(spaces, ",")))
	}
	if q.Creator != "" {
		clauses = append(clauses, "created_by:="+safeBareValue(q.Creator))
	}
	if q.Check != "" {
		clauses = append(clauses, "check_state:="+safeBareValue(q.Check))
	}
	if len(q.Tags) > 0 {
		tags := make([]string, 0, len(q.Tags))
		for _, t := range q.Tags {
			tags = append(tags, "`"+escapeQuotedValue(t)+"`")
		}
		clauses = append(clauses, fmt.Sprintf("tags:=[%s]", strings.Join(tags, ",")))
	}
	paths := q.Paths
	if len(paths) == 0 && q.Path != "" {
		paths = []string{q.Path}
	}
	if len(paths) > 0 {
		quoted := make([]string, 0, len(paths))
		for _, p := range paths {
			quoted = append(quoted, "`"+escapeQuotedValue(p)+"`")
		}
		clauses = append(clauses, fmt.Sprintf("path:=[%s]", strings.Join(quoted, ",")))
	}

	return strings.Join(clauses, " && ")
}

// Values reach filter_by two ways, and they need different treatment.
//
// escapeQuotedValue is for values wrapped in backticks -- tags and paths.
// Backtick is Typesense's string delimiter, so stripping it is enough: with no
// way to close the literal early, the rest of the value stays inert text. Tags
// may legitimately contain spaces and punctuation, so nothing else is removed.
func escapeQuotedValue(s string) string {
	return strings.NewReplacer("`", "", "\\", "", "\n", " ", "\r", " ").Replace(s)
}

// safeBareValue is for values that appear unquoted -- ACL keys, space, status,
// created_by. These have no delimiter protecting them, so a value like
// "u1 || acl_read:=[user:*]" would be read as filter syntax and widen the ACL.
// An allowlist is the only safe approach here; every value that legitimately
// appears in these positions is a UUID, an enum name, or a principal key, all
// of which fit this charset.
func safeBareValue(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == ':':
			b.WriteRune(r)
		default:
			// Dropped, not replaced: a substitute character could still be
			// meaningful to the filter parser.
		}
	}
	return b.String()
}
