package api

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/status"
	"github.com/Co-DNA/codna/internal/suggest"
)

// View types are declared separately from the service structs so the wire
// contract is explicit. A service can grow a field without it silently
// appearing in the API, which matters most for anything permission-related:
// acl keys and grant internals must never leak into a response by accident.

// actorView is who is calling: a person, or management. There is no role --
// docs/adr/0013 -- and kind is what a console checks to know the token it
// holds is management's.
type actorView struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Name  string    `json:"name"`
	Kind  string    `json:"kind"`
	Via   string    `json:"via"`
	// TokenID is the service token management is acting through.
	TokenID *uuid.UUID `json:"token_id,omitempty"`
}

func viewActor(a domain.Actor) actorView {
	v := actorView{ID: a.ID, Email: a.Email, Name: a.Name,
		Kind: string(domain.KindPerson), Via: string(a.Via)}
	if a.IsManagement() {
		v.Kind = string(domain.KindManagement)
		if a.TokenID != uuid.Nil {
			id := a.TokenID
			v.TokenID = &id
		}
	}
	return v
}

// meView is who is signed in, plus whether they could sign in with a password
// at all: someone who only ever came through the identity provider has none,
// and should not be offered a form to change it. AgentLastCallAt is when an
// agent last called a tool for them, null if none has: whether the agent they
// connected works, which nothing else on the web can see.
type meView struct {
	actorView
	HasPassword     bool       `json:"has_password"`
	AgentLastCallAt *time.Time `json:"agent_last_call_at"`
}

type accessView struct {
	CanRead    bool `json:"can_read"`
	CanWrite   bool `json:"can_write"`
	CanShare   bool `json:"can_share"`
	CanDelete  bool `json:"can_delete"`
	CanRestore bool `json:"can_restore"`
	CanMove    bool `json:"can_move"`
}

// personView is a name for an id: a creator, an author, someone a share can
// name.
type personView struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
	// Agent is the slug of an agent account (adr/0021), which the web shows
	// as an AI.
	Agent string `json:"agent,omitempty"`
}

type documentView struct {
	ID      uuid.UUID `json:"id"`
	Address string    `json:"address"`
	Space   string    `json:"space"`
	Path    string    `json:"path"`
	Slug    string    `json:"slug"`
	Title   string    `json:"title"`
	// Content is omitted from list responses to keep them small; Excerpt is
	// what a list row shows instead.
	Content string         `json:"content,omitempty"`
	Excerpt string         `json:"excerpt,omitempty"`
	Tags    []string       `json:"tags"`
	Status  string         `json:"status"`
	Version int32          `json:"version"`
	Front   map[string]any `json:"frontmatter,omitempty"`
	// FrontmatterText is the frontmatter as the editor puts it at the top of
	// the text: a --- block and the blank line after it, or nothing. Sent
	// back at the top of content with frontmatter_in_content, it is taken off
	// again exactly (docs/adr/0049).
	FrontmatterText string    `json:"frontmatter_text,omitempty"`
	CreatedBy       uuid.UUID `json:"created_by"`
	// Creator names CreatedBy; set on single-document responses, where one
	// lookup is cheap and a page has room to say who wrote it.
	Creator   *personView `json:"creator,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
	// DeletedAt marks a tombstone in the restore listing.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	// Quarantine is set while management holds the document out of
	// circulation, with the reason it gave; only its owner can see the
	// document then, so only its owner sees this.
	Quarantine *quarantineNoteView `json:"quarantine,omitempty"`
	Access     accessView          `json:"access"`
	// Sharing is set only for someone who may share the document, who may
	// already ask whom it is shared with (GET /api/documents/{id}/access).
	// Anyone else learns nothing here about who else reads it.
	Sharing *sharingView `json:"sharing,omitempty"`
	// Recording is set on a raw page that holds a recording: where its
	// transcript stands, and where the recording itself is served.
	Recording *recordingView `json:"recording,omitempty"`
	// Check is where a wiki page's check stands (docs/adr/0056), on
	// single-document responses and list rows.
	Check *checkView `json:"check,omitempty"`
}

type quarantineNoteView struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// sharingView is how widely a document is shared. Grants counts the people
// and groups it is shared with, Everyone as one, so 0 is "only you".
type sharingView struct {
	Grants   int  `json:"grants"`
	Everyone bool `json:"everyone"`
}

// excerptRunes is how long a list row's excerpt may be.
const excerptRunes = 160

func viewDocument(d document.Document, withContent bool) documentView {
	v := documentView{
		ID: d.ID, Address: d.Address.String(), Space: string(d.Address.Space),
		Path: d.Address.Path, Slug: d.Address.Slug, Title: d.Title,
		Tags: orEmpty(d.Tags), Status: string(d.Status), Version: d.Version,
		CreatedBy: d.CreatedBy, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		DeletedAt: d.DeletedAt,
		Access: accessView{
			CanRead: d.Access.CanRead, CanWrite: d.Access.CanWrite,
			CanShare: d.Access.CanShare, CanDelete: d.Access.CanDelete,
			CanRestore: d.Access.CanRestore, CanMove: d.Access.CanMove,
		},
	}
	if d.Sharing != nil {
		v.Sharing = &sharingView{Grants: d.Sharing.Grants, Everyone: d.Sharing.Everyone}
	}
	if withContent {
		v.Content = d.Content
		v.Front = d.FrontmatterExtra
		v.FrontmatterText = markdown.HeaderBlock(d.FrontmatterExtra)
	} else if d.DeletedAt == nil {
		// Never for a tombstone: reading one is denied by policy, and an
		// excerpt is a read.
		v.Excerpt = d.Excerpt(excerptRunes)
	}
	return v
}

func viewDocuments(docs []document.Document) []documentView {
	out := make([]documentView, 0, len(docs))
	for _, d := range docs {
		out = append(out, viewDocument(d, false))
	}
	return out
}

type revisionView struct {
	Version       int32       `json:"version"`
	Title         string      `json:"title"`
	Address       string      `json:"address"`
	Tags          []string    `json:"tags"`
	ChangeKind    string      `json:"change_kind"`
	ChangeSummary string      `json:"change_summary,omitempty"`
	AuthorID      *uuid.UUID  `json:"author_id,omitempty"`
	Author        *personView `json:"author,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
	// Content is the version's text, given only when one version is asked
	// for; there it is given even when empty, so a client can tell an empty
	// version from a history row, which carries none.
	Content *string `json:"content,omitempty"`
	// FrontmatterText is the version's frontmatter as a --- block, as on a
	// document, given with Content.
	FrontmatterText string `json:"frontmatter_text,omitempty"`
	// Suggestion is the suggested change accepting it made this version
	// from: whose AI suggested it, why, and the edits it asked for.
	Suggestion *acceptedView `json:"suggestion,omitempty"`
	// Via is how it was made (docs/adr/0033), and Tool the AI tool that
	// made it over MCP ("Claude"), when one did.
	Via  string `json:"via,omitempty"`
	Tool string `json:"tool,omitempty"`
}

// aiWrittenView is an accepted suggestion as the page shows what it wrote:
// the lines it put in, why, whose AI suggested it, and who accepted it when.
type aiWrittenView struct {
	Version     int32           `json:"version"`
	SuggestedBy suggesterView   `json:"suggested_by"`
	Reason      string          `json:"reason"`
	AcceptedBy  *personView     `json:"accepted_by,omitempty"`
	AcceptedAt  *time.Time      `json:"accepted_at,omitempty"`
	Lines       []addedLineView `json:"lines"`
	// Direct says a person's AI tool wrote it as them over MCP, with no
	// suggestion to accept (docs/adr/0033): SuggestedBy is that person and
	// their tool, Reason the version's summary, At when it was saved.
	Direct bool       `json:"direct,omitempty"`
	At     *time.Time `json:"at,omitempty"`
}

type addedLineView struct {
	Text     string `json:"text"`
	Replaced bool   `json:"replaced,omitempty"`
}

// acceptedView is a suggestion as the version it became shows it.
type acceptedView struct {
	SuggestedBy suggesterView   `json:"suggested_by"`
	Reason      string          `json:"reason"`
	Edits       []markdown.Edit `json:"edits"`
	Title       *string         `json:"title,omitempty"`
	Tags        *[]string       `json:"tags,omitempty"`
}

func viewAccepted(sg suggest.EditSuggestion) *acceptedView {
	v := viewEditSuggestion(sg)
	return &acceptedView{SuggestedBy: v.SuggestedBy, Reason: v.Reason, Edits: v.Edits, Title: v.Title, Tags: v.Tags}
}

func viewRevision(r document.RevisionSummary) revisionView {
	return revisionView{
		Version: r.Version, Title: r.Title, Address: r.Address.String(),
		Tags: orEmpty(r.Tags), ChangeKind: r.ChangeKind,
		ChangeSummary: r.ChangeSummary, AuthorID: r.AuthorID, CreatedAt: r.CreatedAt,
		Via: r.Via, Tool: reads.ToolOf(r.Via),
	}
}

type targetView struct {
	ID      uuid.UUID `json:"id"`
	Address string    `json:"address"`
	Title   string    `json:"title"`
}

type suggestionView struct {
	Document targetView  `json:"document"`
	Depth    int32       `json:"depth"`
	Via      []uuid.UUID `json:"via"`
}

type principalView struct {
	Type  string    `json:"type"`
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
	// Name is what people call them -- a person's name, a group's -- where
	// known; label stays the email or slug a request can name them by.
	Name string `json:"name,omitempty"`
	// Agent marks an agent (adr/0021), labelled agent:<slug>.
	Agent bool `json:"agent,omitempty"`
	// Responsible is who answers for an agent, as far as the caller may
	// know them; only in a document's access list.
	Responsible []namedView `json:"responsible,omitempty"`
}

type namedView struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func viewPrincipal(p sharing.Principal) principalView {
	v := principalView{Type: string(p.Type), ID: p.ID, Label: p.Label, Name: p.Name, Agent: p.Agent}
	for _, n := range p.Responsible {
		v.Responsible = append(v.Responsible, namedView{ID: n.ID, Name: n.Name})
	}
	return v
}

type grantView struct {
	Principal  principalView `json:"principal"`
	Permission string        `json:"permission"`
	Reason     string        `json:"reason"`
	GrantedBy  *uuid.UUID    `json:"granted_by,omitempty"`
	BatchID    *uuid.UUID    `json:"batch_id,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	// CanRevoke: the caller may take this grant back. The creator may take
	// back any; an editor only the ones they made (adr/0020).
	CanRevoke bool `json:"can_revoke"`
}

type searchHitView struct {
	ID      string   `json:"id"`
	Address string   `json:"address"`
	Title   string   `json:"title"`
	Space   string   `json:"space"`
	Tags    []string `json:"tags"`
	Snippet string   `json:"snippet"`
	Score   int64    `json:"score"`
	// Check is where a wiki page's check stands (docs/adr/0056): checked,
	// expired or outdated; absent when unchecked.
	Check string `json:"check,omitempty"`
	// ByMeaning says the page was found by what it means and not by its
	// words (docs/adr/0064): the snippet is the passage that matched.
	ByMeaning bool `json:"by_meaning,omitempty"`
}

func viewSearchHit(h search.Hit) searchHitView {
	return searchHitView{
		ID: h.Document.ID, Address: h.Document.Address, Title: h.Document.Title,
		Space: h.Document.Space, Tags: orEmpty(h.Document.Tags),
		Snippet: h.Snippet, Score: h.Score, ByMeaning: h.ByMeaning,
	}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

type ingestView struct {
	IngestionID uuid.UUID `json:"ingestion_id"`
	DocumentID  uuid.UUID `json:"document_id"`
	Address     string    `json:"address"`
	Title       string    `json:"title"`
	Converter   string    `json:"converter"`
	// Warning is set when conversion succeeded but produced something worth a
	// second look -- most often a PDF that yielded almost no text, which means
	// it was probably a scan.
	Warning string `json:"warning,omitempty"`
}

func viewIngestion(r ingest.Result) ingestView {
	return ingestView{
		IngestionID: r.IngestionID, DocumentID: r.DocumentID,
		Address: r.Address.String(), Title: r.Title,
		Converter: r.Converter, Warning: r.Warning,
	}
}

type uploadFailure struct {
	Filename string `json:"filename"`
	Error    string `json:"error"`
}

// ingestionRowView is the history of what a person has uploaded, failures
// included -- a failed ingestion has no document to look for, so without this
// it would simply appear to have vanished.
type ingestionRowView struct {
	ID        uuid.UUID `json:"id"`
	Filename  string    `json:"filename"`
	MimeType  string    `json:"mime_type"`
	ByteSize  int64     `json:"byte_size"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	Address   string    `json:"address,omitempty"`
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Transcription is where a recording's transcript stands (uploading,
	// meeting, queued, transcribing, done, failed, untranscribed), and Progress how far
	// the service has got.
	Transcription string   `json:"transcription,omitempty"`
	Progress      *float64 `json:"progress,omitempty"`
	// RecordingID is set on a recording not yet kept: still arriving, or
	// waiting to be put together, so it has no ingestion of its own yet.
	RecordingID *uuid.UUID `json:"recording_id,omitempty"`
}

func viewIngestionRows(rows []ingest.Record) []ingestionRowView {
	out := make([]ingestionRowView, 0, len(rows))
	for _, r := range rows {
		out = append(out, ingestionRowView{
			ID: r.ID, Filename: r.Filename, MimeType: r.MimeType,
			ByteSize: r.ByteSize, Status: r.Status, Error: r.Error,
			Address: r.Address, Source: r.Source, CreatedAt: r.CreatedAt,
			Transcription: r.Transcription, Progress: r.Progress,
		})
	}
	return out
}

// unfiledRows are recordings that have no ingestion yet, as rows of the
// ingestion history: still arriving, or waiting to be put together.
func unfiledRows(recs []recording.Recording) []ingestionRowView {
	out := make([]ingestionRowView, 0, len(recs))
	for _, r := range recs {
		id := r.ID
		out = append(out, ingestionRowView{
			ID: r.ID, Filename: r.Filename, MimeType: r.MIMEType, ByteSize: r.Bytes,
			Status: "processing", CreatedAt: r.Created, Transcription: r.Status,
			RecordingID: &id,
		})
	}
	return out
}

type automationView struct {
	// Model is what its asks go to; empty is the instance's default.
	Model       string    `json:"model,omitempty"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Kind        string    `json:"kind"`
	Enabled     bool      `json:"enabled"`
	Triggers    []string  `json:"triggers"`
	Scope       struct {
		Space      string   `json:"space,omitempty"`
		PathPrefix string   `json:"path_prefix,omitempty"`
		Tags       []string `json:"tags,omitempty"`
		// Document is the one page it hears of (adr/0055), by id.
		Document string `json:"document,omitempty"`
	} `json:"scope"`
	Schedule  string     `json:"schedule,omitempty"`
	Timezone  string     `json:"timezone,omitempty"`
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
	LastRunAt *time.Time `json:"last_run_at,omitempty"`
	Script    string     `json:"script"`
	OwnerID   uuid.UUID  `json:"owner_id"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	// Why CoDNA switched it off, while it stays off.
	DisabledReason string     `json:"disabled_reason,omitempty"`
	DisabledAt     *time.Time `json:"disabled_at,omitempty"`
	// AsksModel says its script calls actions.ask: the web UI lists it as an
	// agent (docs/adr/0026), with the last page its model wrote.
	AsksModel    bool        `json:"asks_model"`
	LatestReport *reportView `json:"latest_report,omitempty"`
	// From is how its owner names the incoming connection it listens to,
	// and ConnectionID which it is: an incoming automation's (adr/0027).
	// Empty from with an id: its owner may no longer use it.
	From         string     `json:"from,omitempty"`
	ConnectionID *uuid.UUID `json:"connection_id,omitempty"`
	// State is what it keeps between runs (adr/0029): its owner's to see.
	State json.RawMessage `json:"state"`
	// Waiting is how many later steps wait (adr/0031), on one read.
	Waiting int `json:"waiting"`
}

type reportView struct {
	DocumentID uuid.UUID  `json:"document_id"`
	Address    string     `json:"address"`
	Title      string     `json:"title"`
	At         *time.Time `json:"at,omitempty"`
}

func viewAutomation(a automation.Automation) automationView {
	v := automationView{
		ID: a.ID, Name: a.Name, Description: a.Description, Kind: string(a.Kind),
		Enabled: a.Enabled, Triggers: emptyStrings(a.Triggers), Schedule: a.Schedule,
		Timezone: a.Timezone, NextRunAt: a.NextRunAt, LastRunAt: a.LastRunAt,
		Script: a.Script, OwnerID: a.OwnerID,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		DisabledReason: a.DisabledReason, DisabledAt: a.DisabledAt, Model: a.Model,
		AsksModel: automation.AsksModel(a.Script), From: a.From, ConnectionID: a.ConnectionID,
		State: a.State, Waiting: a.Waiting,
	}
	if len(v.State) == 0 {
		v.State = json.RawMessage(`{}`)
	}
	if r := a.LatestReport; r != nil {
		v.LatestReport = &reportView{DocumentID: r.DocumentID, Address: r.Address, Title: r.Title, At: r.At}
	}
	v.Scope.Space = a.Scope.Space
	v.Scope.PathPrefix = a.Scope.PathPrefix
	v.Scope.Tags = a.Scope.Tags
	v.Scope.Document = a.Scope.Document
	return v
}

func viewAutomations(list []automation.Automation) []automationView {
	out := make([]automationView, 0, len(list))
	for _, a := range list {
		out = append(out, viewAutomation(a))
	}
	return out
}

// runView reports what a run did, including what it was refused. A rejected
// action with its reason is the only way a user learns their script has been
// failing against their own permissions.
type runView struct {
	ID         uuid.UUID `json:"id"`
	Status     string    `json:"status"`
	DurationMS int32     `json:"duration_ms"`
	LimitHit   string    `json:"limit_hit,omitempty"`
	Actions    []struct {
		Type       string `json:"type"`
		Document   string `json:"document,omitempty"`
		Principal  string `json:"principal,omitempty"`
		Permission string `json:"permission,omitempty"`
		Tag        string `json:"tag,omitempty"`
		Message    string `json:"message,omitempty"`
		Applied    bool   `json:"applied"`
		Reason     string `json:"reason,omitempty"`
		// Unchanged: its effect already held, which Reason says how. Not a
		// refusal.
		Unchanged bool `json:"unchanged,omitempty"`
		// A post's connection, what it sent, and how its delivery went.
		Target   string               `json:"target,omitempty"`
		Payload  json.RawMessage      `json:"payload,omitempty"`
		Delivery *automation.Delivery `json:"delivery,omitempty"`
	} `json:"actions"`
	Reads     int32     `json:"reads"`
	Logs      string    `json:"logs,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Inputs is what its reads of sources answered (adr/0025), each cut
	// short; absent when it read none, or once it is 30 days old.
	Inputs json.RawMessage `json:"inputs,omitempty"`
	// State is what the automation kept when the run started (adr/0029);
	// absent when it kept nothing, or once it is 30 days old.
	State json.RawMessage `json:"state,omitempty"`
}

func viewRuns(runs []automation.Run) []runView {
	out := make([]runView, 0, len(runs))
	for _, r := range runs {
		v := runView{
			ID: r.ID, Status: string(r.Status), DurationMS: r.DurationMS,
			LimitHit: r.LimitHit, Reads: r.Reads, Logs: r.Logs,
			Error: r.Error, CreatedAt: r.CreatedAt, Inputs: r.Inputs, State: r.State,
		}
		for _, a := range r.Actions {
			v.Actions = append(v.Actions, struct {
				Type       string               `json:"type"`
				Document   string               `json:"document,omitempty"`
				Principal  string               `json:"principal,omitempty"`
				Permission string               `json:"permission,omitempty"`
				Tag        string               `json:"tag,omitempty"`
				Message    string               `json:"message,omitempty"`
				Applied    bool                 `json:"applied"`
				Reason     string               `json:"reason,omitempty"`
				Unchanged  bool                 `json:"unchanged,omitempty"`
				Target     string               `json:"target,omitempty"`
				Payload    json.RawMessage      `json:"payload,omitempty"`
				Delivery   *automation.Delivery `json:"delivery,omitempty"`
			}{
				Type: a.Type, Document: a.Document, Principal: a.Principal,
				Permission: a.Permission, Tag: a.Tag, Message: a.Message,
				Applied: a.Applied, Reason: a.Reason, Unchanged: a.Unchanged,
				Target: a.Target, Payload: a.Payload, Delivery: a.Delivery,
			})
		}
		out = append(out, v)
	}
	return out
}

func emptyStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

type groupView struct {
	ID          uuid.UUID `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	// Kind is "custom", or "everyone" for the built-in group every person is
	// in, which nobody edits.
	Kind        string    `json:"kind"`
	MemberCount int64     `json:"member_count"`
	CreatedAt   time.Time `json:"created_at"`
}

func viewGroup(g people.Group) groupView {
	return groupView{
		ID: g.ID, Slug: g.Slug, Name: g.Name, Description: g.Description, Kind: g.Kind,
		MemberCount: g.MemberCount, CreatedAt: g.CreatedAt,
	}
}

func viewGroups(list []people.Group) []groupView {
	out := make([]groupView, 0, len(list))
	for _, g := range list {
		out = append(out, viewGroup(g))
	}
	return out
}

type memberView struct {
	ID      uuid.UUID `json:"id"`
	Email   string    `json:"email"`
	Name    string    `json:"name"`
	Active  bool      `json:"active"`
	AddedAt time.Time `json:"added_at"`
}

func viewMember(m people.Member) memberView {
	return memberView{
		ID: m.ID, Email: m.Email, Name: m.Name, Active: m.Active, AddedAt: m.AddedAt,
	}
}

func viewMembers(list []people.Member) []memberView {
	out := make([]memberView, 0, len(list))
	for _, m := range list {
		out = append(out, viewMember(m))
	}
	return out
}

type userView struct {
	ID     uuid.UUID `json:"id"`
	Email  string    `json:"email"`
	Name   string    `json:"name"`
	Active bool      `json:"active"`
	// SSOOnly is an account without a password, which signs in through the
	// identity provider and is never given one by management.
	SSOOnly bool `json:"sso_only"`
	// Groups answers "why can this person see that?" without a second request.
	Groups    []groupView `json:"groups"`
	CreatedAt time.Time   `json:"created_at"`
}

func viewUser(u people.User) userView {
	return userView{
		ID: u.ID, Email: u.Email, Name: u.Name, Active: u.Active, SSOOnly: u.SSOOnly,
		Groups: viewGroups(u.Groups), CreatedAt: u.CreatedAt,
	}
}

func viewUsers(list []people.User) []userView {
	out := make([]userView, 0, len(list))
	for _, u := range list {
		out = append(out, viewUser(u))
	}
	return out
}

type refView struct {
	ID      uuid.UUID `json:"id"`
	Address string    `json:"address"`
	Title   string    `json:"title"`
}

func viewRef(r suggest.Ref) refView {
	return refView{ID: r.ID, Address: r.Address.String(), Title: r.Title}
}

type candidateView struct {
	Document    refView  `json:"document"`
	Tags        []string `json:"tags"`
	SharedTags  int      `json:"shared_tags"`
	CoCitations int      `json:"co_citations"`
	Score       float32  `json:"score"`
}

type suggestionDecisionView struct {
	ID        uuid.UUID `json:"id"`
	Source    refView   `json:"source"`
	Target    refView   `json:"target"`
	Rationale string    `json:"rationale,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func viewSuggestion(sg suggest.Suggestion) suggestionDecisionView {
	return suggestionDecisionView{
		ID: sg.ID, Source: viewRef(sg.Source), Target: viewRef(sg.Target),
		Rationale: sg.Rationale, Status: sg.Status, CreatedAt: sg.CreatedAt,
	}
}

// editSuggestionView is a suggested change to a page (adr/0024) as its
// reviewer sees it: who suggested it and why, the diff they saw, and whether
// it still applies to the page as it is now.
type editSuggestionView struct {
	ID          uuid.UUID     `json:"id"`
	Document    refView       `json:"document"`
	SuggestedBy suggesterView `json:"suggested_by"`
	Reason      string        `json:"reason"`
	Title       *string       `json:"title,omitempty"`
	Tags        *[]string     `json:"tags,omitempty"`
	// Edits are what was asked for, in edit_document's shape: the review
	// shows the call that made the suggestion under its diff.
	Edits           []markdown.Edit `json:"edits"`
	Diff            string          `json:"diff"`
	Status          string          `json:"status"`
	DecisionReason  string          `json:"decision_reason,omitempty"`
	BaseVersion     int32           `json:"base_version"`
	CurrentVersion  int32           `json:"current_version"`
	AcceptedVersion *int32          `json:"accepted_version,omitempty"`
	Problem         string          `json:"no_longer_applies,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	DecidedAt       *time.Time      `json:"decided_at,omitempty"`
}

// suggesterView names who suggested a change: a person, or an agent by its
// name and slug. The id tells a page whether the reader is the suggester.
type suggesterView struct {
	ID    *uuid.UUID `json:"id,omitempty"`
	Name  string     `json:"name"`
	Agent string     `json:"agent,omitempty"`
	// Tool is the AI tool the person suggested it through ("Claude"), when
	// that was recorded (docs/adr/0033).
	Tool string `json:"tool,omitempty"`
	// Automation is the automation whose script suggested it, run as the
	// person (docs/adr/0035).
	Automation string `json:"automation,omitempty"`
}

func viewEditSuggestion(sg suggest.EditSuggestion) editSuggestionView {
	if sg.Edits == nil {
		sg.Edits = []markdown.Edit{}
	}
	by := suggesterView{ID: sg.SuggestedBy.ID, Name: sg.SuggestedBy.Name, Agent: sg.SuggestedBy.Agent, Tool: reads.ToolOf(sg.Via),
		Automation: domain.AutomationOf(sg.Via)}
	if by.Name == "" {
		by.Name = sg.SuggestedBy.String()
	}
	return editSuggestionView{
		ID: sg.ID, Document: viewRef(sg.Document), SuggestedBy: by, Reason: sg.Reason,
		Title: sg.Title, Tags: sg.Tags, Edits: sg.Edits, Diff: sg.Diff, Status: sg.Status,
		DecisionReason: sg.DecisionReason, BaseVersion: sg.BaseVersion, CurrentVersion: sg.CurrentVersion,
		AcceptedVersion: sg.AcceptedVersion, Problem: sg.Problem, CreatedAt: sg.CreatedAt, DecidedAt: sg.DecidedAt,
	}
}

func viewEditSuggestions(list []suggest.EditSuggestion) []editSuggestionView {
	out := make([]editSuggestionView, 0, len(list))
	for _, sg := range list {
		out = append(out, viewEditSuggestion(sg))
	}
	return out
}

// tokenView is a service token without its secret, which is shown once at
// creation and never stored.
type tokenView struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      string     `json:"scope"`
	Owner      string     `json:"owner"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func viewToken(t auth.ServiceToken) tokenView {
	return tokenView{
		ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scope: t.Scope,
		Owner: t.Owner, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt,
		CreatedAt: t.CreatedAt,
	}
}

// auditView is one thing management did. Ids only, never content.
type auditView struct {
	ID        uuid.UUID      `json:"id"`
	Action    string         `json:"action"`
	Via       string         `json:"via"`
	TokenID   *uuid.UUID     `json:"token_id,omitempty"`
	User      *uuid.UUID     `json:"user_id,omitempty"`
	Group     *uuid.UUID     `json:"group_id,omitempty"`
	Document  *uuid.UUID     `json:"document_id,omitempty"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"request_id,omitempty"`
	At        time.Time      `json:"at"`
}

func viewAudit(r audit.Row) auditView {
	details := r.Details
	if details == nil {
		details = map[string]any{}
	}
	return auditView{
		ID: r.ID, Action: r.Action, Via: r.Via, TokenID: r.TokenID,
		User: r.User, Group: r.Group, Document: r.Document,
		Details: details, RequestID: r.RequestID, At: r.At,
	}
}

type statusView struct {
	InstanceID  string                `json:"instance_id"`
	OrgName     string                `json:"org_name"`
	Version     string                `json:"version"`
	StartedAt   time.Time             `json:"started_at"`
	UptimeSec   int64                 `json:"uptime_seconds"`
	Documents   map[string]spaceCount `json:"documents"`
	Users       onOff                 `json:"users"`
	Groups      int64                 `json:"groups"`
	Automations onOff                 `json:"automations"`
	Ingestions  struct {
		Failed       int64 `json:"failed"`
		StorageBytes int64 `json:"storage_bytes"`
	} `json:"ingestions"`
	Outbox struct {
		Backlog     int64 `json:"backlog"`
		DeadLetters int64 `json:"dead_letters"`
	} `json:"outbox"`
	LastMaintenanceAt *time.Time     `json:"last_maintenance_at,omitempty"`
	Settings          map[string]any `json:"settings"`
}

type spaceCount struct {
	Live       int64 `json:"live"`
	Tombstoned int64 `json:"tombstoned"`
}

type onOff struct {
	Active   int64 `json:"active"`
	Inactive int64 `json:"inactive"`
}

func viewStatus(s status.Snapshot) statusView {
	v := statusView{
		InstanceID: s.InstanceID, OrgName: s.OrgName, Version: s.Version,
		StartedAt: s.StartedAt, UptimeSec: int64(s.Uptime.Seconds()),
		Documents: map[string]spaceCount{},
		Users:     onOff{s.Users.On, s.Users.Off}, Groups: s.Groups,
		Automations:       onOff{s.Automations.On, s.Automations.Off},
		LastMaintenanceAt: s.LastMaintenanceAt, Settings: s.Settings,
	}
	for space, c := range s.Documents {
		v.Documents[space] = spaceCount{c.Live, c.Tombstoned}
	}
	v.Ingestions.Failed = s.Ingestions.Failed
	v.Ingestions.StorageBytes = s.Ingestions.StorageBytes
	v.Outbox.Backlog = s.Outbox.Backlog
	v.Outbox.DeadLetters = s.Outbox.DeadLetters
	return v
}

type deadEventView struct {
	ID         uuid.UUID  `json:"id"`
	Type       string     `json:"type"`
	DocumentID *uuid.UUID `json:"document_id,omitempty"`
	Attempts   int32      `json:"attempts"`
	LastError  string     `json:"last_error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func viewDeadEvents(list []status.DeadEvent) []deadEventView {
	out := make([]deadEventView, 0, len(list))
	for _, e := range list {
		out = append(out, deadEventView{
			ID: e.ID, Type: e.Type, DocumentID: e.DocumentID,
			Attempts: e.Attempts, LastError: e.LastError, CreatedAt: e.CreatedAt,
		})
	}
	return out
}

type folderView struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Documents  int64  `json:"documents"`
	HasFolders bool   `json:"has_folders"`
}

type treeView struct {
	Space     string         `json:"space"`
	Path      string         `json:"path"`
	Folders   []folderView   `json:"folders"`
	Documents []documentView `json:"documents"`
}

func viewTree(t document.Tree) treeView {
	folders := make([]folderView, 0, len(t.Folders))
	for _, f := range t.Folders {
		folders = append(folders, folderView{Name: f.Name, Path: f.Path, Documents: f.Documents, HasFolders: f.HasFolders})
	}
	return treeView{Space: string(t.Space), Path: t.Path, Folders: folders, Documents: viewDocuments(t.Documents)}
}

// folderPathView is one folder of a whole space: its path and the tree's count.
type folderPathView struct {
	Path      string `json:"path"`
	Documents int64  `json:"documents"`
}

type foldersView struct {
	Space   string           `json:"space"`
	Folders []folderPathView `json:"folders"`
}

func viewFolders(space domain.Space, list []document.FolderPath) foldersView {
	folders := make([]folderPathView, 0, len(list))
	for _, f := range list {
		folders = append(folders, folderPathView{Path: f.Path, Documents: f.Documents})
	}
	return foldersView{Space: string(space), Folders: folders}
}

// ownsView is what a person owns, for deciding where it should go when they
// leave.
type ownsView struct {
	Documents struct {
		Live    int64 `json:"live"`
		Deleted int64 `json:"deleted"`
	} `json:"documents"`
	Automations struct {
		Enabled  int64 `json:"enabled"`
		Disabled int64 `json:"disabled"`
	} `json:"automations"`
}

func viewOwns(o people.Owns) ownsView {
	var v ownsView
	v.Documents.Live, v.Documents.Deleted = o.DocumentsLive, o.DocumentsDeleted
	v.Automations.Enabled, v.Automations.Disabled = o.AutomationsEnabled, o.AutomationsDisabled
	return v
}

// transferView is what one transfer moved.
type transferView struct {
	ID          uuid.UUID  `json:"id"`
	From        personView `json:"from"`
	To          personView `json:"to"`
	Documents   int        `json:"documents"`
	Automations int        `json:"automations"`
	Connections int        `json:"connections"`
	At          time.Time  `json:"at"`
}

func viewTransfer(t people.Transfer) transferView {
	return transferView{
		ID:          t.ID,
		From:        personView{ID: t.From.ID, Name: t.From.Name, Email: t.From.Email},
		To:          personView{ID: t.To.ID, Name: t.To.Name, Email: t.To.Email},
		Documents:   t.Documents,
		Automations: t.Automations,
		Connections: t.Connections,
		At:          t.At,
	}
}

// docMetaView is a document as management may see it: never a title, a path,
// a slug, tags or content. The test that walks management's views fails on any
// field that would carry one.
type docMetaView struct {
	ID            uuid.UUID      `json:"id"`
	Space         string         `json:"space"`
	Status        string         `json:"status"`
	Owner         docOwnerView   `json:"owner"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     *time.Time     `json:"deleted_at,omitempty"`
	QuarantinedAt *time.Time     `json:"quarantined_at,omitempty"`
	Grants        []docGrantView `json:"grants"`
}

type docOwnerView struct {
	ID     uuid.UUID `json:"id"`
	Email  string    `json:"email"`
	Name   string    `json:"name"`
	Active bool      `json:"active"`
}

type docGrantView struct {
	ID         uuid.UUID        `json:"id"`
	Principal  docPrincipalView `json:"principal"`
	Permission string           `json:"permission"`
	Reason     string           `json:"reason"`
	GrantedAt  time.Time        `json:"granted_at"`
}

type docPrincipalView struct {
	Type  string    `json:"type"`
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
}

// docDetailView adds what has been done to the document.
type docDetailView struct {
	docMetaView
	Quarantines  []quarantineView  `json:"quarantines"`
	OwnerChanges []ownerChangeView `json:"owner_changes"`
}

type quarantineView struct {
	ID              uuid.UUID  `json:"id"`
	Reason          string     `json:"reason"`
	At              time.Time  `json:"at"`
	ReleasedAt      *time.Time `json:"released_at,omitempty"`
	RestoredSharing *bool      `json:"restored_sharing,omitempty"`
	Grants          int        `json:"grants"`
}

type ownerChangeView struct {
	From       *uuid.UUID `json:"from,omitempty"`
	To         *uuid.UUID `json:"to,omitempty"`
	TransferID uuid.UUID  `json:"transfer_id"`
	At         time.Time  `json:"at"`
}

func viewDocMeta(d breakglass.Doc) docMetaView {
	v := docMetaView{
		ID: d.ID, Space: string(d.Space), Status: string(d.Status),
		Owner:     docOwnerView{ID: d.Owner.ID, Email: d.Owner.Email, Name: d.Owner.Name, Active: d.Owner.Active},
		CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, DeletedAt: d.DeletedAt,
		QuarantinedAt: d.QuarantinedAt, Grants: make([]docGrantView, 0, len(d.Grants)),
	}
	for _, g := range d.Grants {
		v.Grants = append(v.Grants, docGrantView{
			ID:         g.ID,
			Principal:  docPrincipalView{Type: string(g.PrincipalType), ID: g.PrincipalID, Label: g.Label},
			Permission: string(g.Permission), Reason: g.Reason, GrantedAt: g.GrantedAt,
		})
	}
	return v
}

func viewDocDetail(d breakglass.Detail) docDetailView {
	v := docDetailView{
		docMetaView:  viewDocMeta(d.Doc),
		Quarantines:  make([]quarantineView, 0, len(d.Quarantines)),
		OwnerChanges: make([]ownerChangeView, 0, len(d.OwnerChanges)),
	}
	for _, q := range d.Quarantines {
		v.Quarantines = append(v.Quarantines, quarantineView{
			ID: q.ID, Reason: q.Reason, At: q.At, ReleasedAt: q.ReleasedAt,
			RestoredSharing: q.RestoredSharing, Grants: q.Grants,
		})
	}
	for _, c := range d.OwnerChanges {
		v.OwnerChanges = append(v.OwnerChanges, ownerChangeView{From: c.From, To: c.To, TransferID: c.TransferID, At: c.At})
	}
	return v
}
