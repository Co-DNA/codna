// Package document is the write path for knowledge: creating, editing, moving,
// deleting and restoring documents.
//
// Every mutation here commits its change, a revision snapshot, and an outbox
// event in one transaction. Indexing, link resolution, notifications and
// automations are all downstream consumers of that event -- see
// docs/architecture.md.
package document

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Document is the service-level view, including what the requesting actor may
// do with it.
type Document struct {
	ID      uuid.UUID
	Address domain.Address
	Title   string
	Content string
	Tags    []string
	Status  domain.DocumentStatus
	Version int32

	FrontmatterExtra map[string]any

	CreatedBy uuid.UUID
	UpdatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
	// QuarantinedAt is set while management holds the document out of
	// circulation: its owner still has it; nobody else does.
	QuarantinedAt *time.Time

	Access domain.Access
	// Sharing is how widely the document is shared, for someone who may share
	// it -- the people who may already ask whom it is shared with -- and nil
	// for anyone else.
	Sharing *Sharing
}

// Sharing summarises a document's grants for a page or a list row: enough to
// say "Only you" or "Everyone" without asking who, which is a request of its
// own (sharing.ListAccess). It is counted from the grants the policy check
// already loaded, so a list of documents costs no query more for it.
type Sharing struct {
	// Grants is how many people and groups it is shared with, Everyone
	// counting as one.
	Grants int
	// Everyone says it is shared with the built-in Everyone group.
	Everyone bool
}

// CreateInput describes a new document. Slug is derived from the title when
// omitted, which is what makes "create a page called X" work without the
// caller having to invent an address.
type CreateInput struct {
	Space            domain.Space
	Path             string
	Slug             string
	Title            string
	Content          string
	Tags             []string
	Status           domain.DocumentStatus
	FrontmatterExtra map[string]any
	// ChangeSummary is the first revision's summary: who or what made it,
	// when that is not a person writing by hand.
	ChangeSummary string
	// HeaderIsFrontmatter says the --- block at the top of Content is the
	// whole of the page's frontmatter, as the editor sends it: one whose YAML
	// does not read is refused rather than kept as text. See UpdateInput.
	HeaderIsFrontmatter bool
}

// UpdateInput describes an edit. Nil fields are left unchanged, so a caller
// editing only tags does not resubmit the body and risk clobbering a
// concurrent edit to it.
type UpdateInput struct {
	Title            *string
	Content          *string
	Tags             *[]string
	Status           *domain.DocumentStatus
	FrontmatterExtra *map[string]any
	ChangeSummary    string

	// HeaderIsFrontmatter says the --- block at the top of Content is the
	// whole of the page's frontmatter (docs/adr/0049), as the editor sends
	// the text with the block put back at its top: a block whose YAML does
	// not read is refused, and no block at all leaves no frontmatter.
	// Without it, a block that reads is still taken off the text and made the
	// frontmatter, but one that does not stays in the text, as a rule and
	// what follows it would, and no block leaves the frontmatter as it was.
	HeaderIsFrontmatter bool

	// ExpectedVersion enables optimistic concurrency. An agent that reads,
	// modifies and writes should always set it; without it the last writer
	// silently wins.
	ExpectedVersion *int32
}

// access is what the policy needs about a page besides its row: who it is
// shared with, and whose data it holds (docs/adr/0038).
type access struct {
	grants  []domain.Grant
	sources []domain.Source
}

func toDocument(row sqlcgen.Document, actor domain.Actor, acc access) Document {
	d := Document{
		ID: row.ID,
		Address: domain.Address{
			Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug,
		},
		Title:            row.Title,
		Content:          row.Content,
		Tags:             row.Tags,
		Status:           domain.DocumentStatus(row.Status),
		Version:          row.Version,
		FrontmatterExtra: decodeJSONMap(row.FrontmatterExtra),
		CreatedBy:        row.CreatedBy,
		UpdatedBy:        row.UpdatedBy,
		CreatedAt:        row.CreatedAt,
		UpdatedAt:        row.UpdatedAt,
		DeletedAt:        row.DeletedAt,
		QuarantinedAt:    row.QuarantinedAt,
		Access:           domain.AccessFor(actor, factsFrom(row, acc)),
	}
	if d.Access.CanShare {
		d.Sharing = sharingOf(acc.grants)
	}
	return d
}

func sharingOf(grants []domain.Grant) *Sharing {
	s := &Sharing{Grants: len(grants)}
	for _, g := range grants {
		if g.PrincipalType == domain.PrincipalGroup && g.PrincipalID == domain.EveryoneGroupID {
			s.Everyone = true
		}
	}
	return s
}

func factsFrom(row sqlcgen.Document, acc access) domain.DocumentFacts {
	return domain.DocumentFacts{
		ID:        row.ID,
		Space:     domain.Space(row.Space),
		Status:    domain.DocumentStatus(row.Status),
		CreatedBy: row.CreatedBy,
		Deleted:   row.DeletedAt != nil,
		// Read by the policy, which refuses every share of a quarantined
		// document.
		Quarantined: row.QuarantinedAt != nil,
		Grants:      acc.grants,
		Sources:     acc.sources,
	}
}

func decodeJSONMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		// Frontmatter that will not decode is not worth failing a read over;
		// it is metadata, and the body is what matters.
		return map[string]any{}
	}
	return out
}

func encodeJSONMap(m map[string]any) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

// describedSource bounds how much of a body an excerpt or a description is
// cut from: how it opens is what is wanted, and a large document should not
// cost a full plain-text pass for it.
const describedSource = 8 << 10

// Excerpt is what a list row says about a document beside its title, in at
// most maxRunes. What its author says it is comes first -- a description in
// its frontmatter, or a summary -- and otherwise how its body opens, less the
// heading that repeats the title and the callout so many pages open with
// alike (markdown.Lede): agents often begin a page "> Status: built.", and a
// list of rows that all begin so says nothing about any of them.
func (d Document) Excerpt(maxRunes int) string {
	return d.described(maxRunes, markdown.Lede)
}

// Description is what a skill says it is for (docs/adr/0022), in at most
// maxRunes: what its author says, as for Excerpt, or else its first
// paragraph alone (markdown.Opening), without the steps that follow it.
func (d Document) Description(maxRunes int) string {
	return d.described(maxRunes, markdown.Opening)
}

func (d Document) described(maxRunes int, opening func(string, int) string) string {
	for _, key := range []string{"description", "summary"} {
		if said := frontString(d.FrontmatterExtra, key); said != "" {
			return markdown.Excerpt(capBytes(said, describedSource), maxRunes)
		}
	}
	return opening(capBytes(d.Content, describedSource), maxRunes)
}

// frontString is a frontmatter value that is text, under key in any case:
// hand-written files say "Description" as often as "description", and CoDNA
// reads its own keys that way too.
func frontString(front map[string]any, key string) string {
	v, ok := front[key]
	if !ok {
		for k, val := range front {
			if strings.EqualFold(k, key) {
				v = val
				break
			}
		}
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// capBytes cuts a string to at most n bytes without splitting a rune.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
