package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/model"
)

// The pages an answer used and the changes it asks to make (docs/adr/0050):
// each tool call that read a page or changed one keeps which page, so the
// answer can say where it came from; a change that waits for the person
// shows what it would do before they say Do it.

// reads are the tools whose page is one the answer read: a search's hits are
// only glimpsed, so they are not sources.
var reads = map[string]bool{"get_document": true}

// writes are the tools that write a page's text: their page is one the
// answer changed. Sharing or commenting changes no text, so it is not here.
var writes = map[string]bool{
	"create_document": true, "update_document": true, "edit_document": true, "revert_document": true,
	"move_document": true, "write_sheet": true, "publish_dashboard": true, "ingest_text": true,
}

// kept is what the chat keeps with a tool's result for itself.
type kept struct {
	Page    *PageRef `json:"page,omitempty"`
	Changed bool     `json:"changed,omitempty"`
}

// keep is the page a call that worked read or changed: as its result named
// it, or else the page it was given, looked up as the person after the call.
func (s *Service) keep(ctx context.Context, actor domain.Actor, call model.Block, res *mcp.CallToolResult, readOnly bool) *kept {
	switch {
	case readOnly && reads[call.Name]:
	case !readOnly && writes[call.Name]:
	default:
		return nil
	}
	k := &kept{Changed: !readOnly}
	if res != nil {
		if k.Page = pageIn(res.StructuredContent); k.Page != nil {
			return k
		}
	}
	var in struct {
		Document string `json:"document"`
	}
	_ = json.Unmarshal(call.Input, &in)
	if in.Document == "" || s.docs == nil {
		return nil
	}
	d, err := s.docs.Get(ctx, actor, in.Document)
	if err != nil {
		return nil
	}
	k.Page = &PageRef{DocumentID: d.ID.String(), Address: d.Address.String(), Title: d.Title, Version: d.Version}
	return k
}

// pageIn is the page a tool's structured answer is about, when it is one:
// CoDNA's tools answer a page with its id, address, title and version.
func pageIn(structured any) *PageRef {
	if structured == nil {
		return nil
	}
	raw, err := json.Marshal(structured)
	if err != nil {
		return nil
	}
	var p struct {
		ID         string `json:"id"`
		DocumentID string `json:"document_id"`
		Address    string `json:"address"`
		Title      string `json:"title"`
		Version    int32  `json:"version"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Address == "" {
		return nil
	}
	if p.ID == "" {
		p.ID = p.DocumentID
	}
	return &PageRef{DocumentID: p.ID, Address: p.Address, Title: p.Title, Version: p.Version}
}

// keptOf is the page a tool's result kept, if it kept one.
func keptOf(result model.Block) (*PageRef, bool) {
	if len(result.Keep) == 0 {
		return nil, false
	}
	var k kept
	if json.Unmarshal(result.Keep, &k) != nil || k.Page == nil {
		return nil, false
	}
	return k.Page, k.Changed
}

/* ------------------------------------------------------------- previews -- */

// Preview is what a change waiting for the person would do, to read before
// they say Do it: the page it changes and how, or the page it makes.
type Preview struct {
	// Address and Title name the page it changes. A new page has the space,
	// and folder if one was given, it goes in, and the title it will have.
	Address string `json:"address,omitempty"`
	Title   string `json:"title,omitempty"`
	// Retitled is the title the change gives the page, when it gives one.
	Retitled string `json:"retitled,omitempty"`
	// Diff is the change to the page's text, as a unified diff.
	Diff string `json:"diff,omitempty"`
	// Content is the text of a page it makes.
	Content string `json:"content,omitempty"`
	// Sends is what a send through a connection sends, exactly: a message's
	// text, or a call's JSON.
	Sends string `json:"sends,omitempty"`
	// Cut says the diff or text was too long to show whole.
	Cut bool `json:"cut,omitempty"`
	// Problem says why the change would not apply as it stands.
	Problem string `json:"problem,omitempty"`
	// Notes are what the person should know before saying yes that the
	// call's own words do not say: that an automation is made switched off,
	// that a read sends something.
	Notes []string `json:"notes,omitempty"`
	// Given is everything else the call was given, whole: what the yes is
	// to. The sentence above a change names it and is cut short, and a diff
	// shows only a page's text, so without this a script, a schedule or
	// whom something is shared with could be approved unseen.
	Given []Given `json:"given,omitempty"`
}

// Given is one thing a waiting call was given, as the tool will take it.
type Given struct {
	// Name is the argument's name, in words.
	Name string `json:"name"`
	// Value is its value: text as it is, yes or no, a number, or JSON.
	Value string `json:"value"`
	// Long says it runs over lines, or is too long for one: a script, a
	// page's HTML, rows.
	Long bool `json:"long,omitempty"`
	// Cut says it was too long to show whole.
	Cut bool `json:"cut,omitempty"`
}

// maxGiven is how many of a call's arguments are shown.
const maxGiven = 40

// MaxPreview is how much of a change's diff, or of a new page, is shown.
const MaxPreview = 20_000

// preview says what a waiting call would do, worked out as the person
// without changing anything: what it changes, as a diff or a new page's
// text where there is one, and then everything else it was given. Nil for a
// call whose sentence says all there is.
func (s *Service) preview(ctx context.Context, actor domain.Actor, call model.Block) *Preview {
	p, shown := s.shows(ctx, actor, call)
	given := givenBy(call, shown)
	notes := notesOn(call)
	if p == nil && len(given) == 0 && len(notes) == 0 {
		return nil
	}
	if p == nil {
		p = &Preview{}
	}
	p.Given = given
	p.Notes = append(p.Notes, notes...)
	return p
}

// shows is what a waiting call would change, where that can be shown better
// than by its arguments: a page's diff, a new page, what a send sends, a
// script's diff. With it, the arguments it shows whole, which are not
// listed again.
func (s *Service) shows(ctx context.Context, actor domain.Actor, call model.Block) (*Preview, []string) {
	if localTools[call.Name] {
		return localPreview(call)
	}
	if call.Name == "send_to_connection" {
		if p := sendsPreview(call.Input); p != nil {
			return p, []string{"payload"}
		}
		return nil, nil
	}
	if call.Name == "update_automation" {
		return s.automationPreview(ctx, actor, call.Input)
	}
	if s.docs == nil {
		return nil, nil
	}
	switch call.Name {
	case "remember":
		// The whole line, since the sentence above it is cut short.
		var in struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(call.Input, &in)
		line := strings.Join(strings.Fields(in.Text), " ")
		if line == "" {
			return nil, nil
		}
		p := &Preview{Title: memoryTitle}
		if page, err := s.memoryPage(ctx, actor, false); err == nil && page != nil {
			p.Address, p.Title = page.Address.String(), page.Title
		}
		p.Diff, p.Cut = clip(document.UnifiedDiff("", "- "+line+"\n"))
		return p, []string{"text"}

	case "create_document":
		var in struct {
			Space, Path, Title, Content string
		}
		if json.Unmarshal(call.Input, &in) != nil || in.Content == "" {
			return nil, nil
		}
		p := &Preview{Address: in.Space, Title: in.Title}
		if in.Path != "" {
			p.Address += ":" + strings.Trim(in.Path, "/")
		}
		p.Content, p.Cut = clip(in.Content)
		return p, []string{"content"}

	case "update_document":
		var in struct {
			Document, Content, Title string
		}
		if json.Unmarshal(call.Input, &in) != nil || in.Document == "" {
			return nil, nil
		}
		// The older fields change part of the page, as edit_document does.
		if edits, names := olderEdits(call.Input); len(edits) > 0 {
			return s.editPreview(ctx, actor, in.Document, edits, in.Title, names)
		}
		d, err := s.docs.Get(ctx, actor, in.Document)
		if err != nil {
			return &Preview{Address: in.Document, Problem: problem(err)}, nil
		}
		p := &Preview{Address: d.Address.String(), Title: d.Title}
		var shown []string
		if in.Title != "" && in.Title != d.Title {
			p.Retitled, shown = in.Title, []string{"title"}
		}
		if in.Content == "" {
			return p, shown
		}
		p.Diff, p.Cut = clip(document.UnifiedDiff(d.Content, in.Content))
		return p, append(shown, "content")

	case "edit_document":
		var in struct {
			Document string          `json:"document"`
			Edits    []markdown.Edit `json:"edits"`
			Title    string          `json:"title"`
		}
		if json.Unmarshal(call.Input, &in) != nil || in.Document == "" {
			return nil, nil
		}
		return s.editPreview(ctx, actor, in.Document, in.Edits, in.Title, []string{"edits"})
	}
	return nil, nil
}

// editPreview is what edits would do to a page, tried without saving. When
// they apply, the diff shows them whole, so the arguments named are not
// listed again; when they do not, they are, beside why.
func (s *Service) editPreview(ctx context.Context, actor domain.Actor, ref string, edits []markdown.Edit, title string, names []string) (*Preview, []string) {
	edit := document.EditInput{Edits: edits, DryRun: true}
	if title != "" {
		edit.Title = &title
	}
	res, err := s.docs.Edit(ctx, actor, ref, edit)
	if err != nil {
		p := &Preview{Address: ref, Problem: problem(err)}
		if d, gerr := s.docs.Get(ctx, actor, ref); gerr == nil {
			p.Address, p.Title = d.Address.String(), d.Title
		}
		return p, nil
	}
	p := &Preview{Address: res.Document.Address.String(), Title: res.Document.Title}
	if title != "" && title != p.Title {
		p.Retitled, names = title, append(names, "title")
	}
	p.Diff, p.Cut = clip(document.UnifiedDiff(res.Before, res.After))
	return p, names
}

// olderEdits is update_document's older fields as the edits they are, with
// the names of the fields that made them: find and replace_with, a
// section's new content, or text to append. Nil when none was given.
func olderEdits(input json.RawMessage) ([]markdown.Edit, []string) {
	var in struct {
		Append         string  `json:"append"`
		Section        string  `json:"section"`
		SectionContent *string `json:"section_content"`
		Find           string  `json:"find"`
		ReplaceWith    *string `json:"replace_with"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil, nil
	}
	switch {
	case in.Find != "" && in.ReplaceWith != nil:
		return []markdown.Edit{{Op: markdown.OpReplace, Old: in.Find, New: *in.ReplaceWith}}, []string{"find", "replace_with"}
	case in.SectionContent != nil:
		return []markdown.Edit{{Op: markdown.OpReplaceSection, Section: in.Section, Text: *in.SectionContent}}, []string{"section_content"}
	case in.Append != "":
		return []markdown.Edit{{Op: markdown.OpAppend, Section: in.Section, Text: in.Append}}, []string{"append"}
	}
	return nil, nil
}

// automationPreview is what a change to an automation does to its script,
// as a diff against the script it has, read as the person.
func (s *Service) automationPreview(ctx context.Context, actor domain.Actor, input json.RawMessage) (*Preview, []string) {
	var in struct {
		Automation string  `json:"automation"`
		Script     *string `json:"script"`
		Enabled    *bool   `json:"enabled"`
	}
	if s.automations == nil || json.Unmarshal(input, &in) != nil {
		return nil, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(in.Automation))
	if err != nil {
		return &Preview{Problem: "The automation it would change is not named by its id."}, nil
	}
	a, err := s.automations.Get(ctx, actor, id)
	if err != nil {
		return &Preview{Problem: "The automation it would change is not there, or is not yours."}, nil
	}
	p := &Preview{Title: a.Name}
	switch {
	case in.Enabled != nil && *in.Enabled && !a.Enabled:
		p.Notes = append(p.Notes, "It switches “"+a.Name+"” on: from then it runs by itself, as you.")
	case in.Enabled != nil && !*in.Enabled && a.Enabled:
		p.Notes = append(p.Notes, "It switches “"+a.Name+"” off.")
	case a.Enabled:
		p.Notes = append(p.Notes, "“"+a.Name+"” is switched on, so the change takes effect at once.")
	}
	if in.Script == nil || *in.Script == a.Script {
		return p, nil
	}
	p.Diff, p.Cut = clip(document.UnifiedDiff(a.Script, *in.Script))
	return p, []string{"script"}
}

// notesOn is what the person should know of a call that its arguments do
// not say.
func notesOn(call model.Block) []string {
	switch call.Name {
	case "create_automation":
		return []string{"It is made switched off, whatever was asked: look at it on its page, try it, then switch it on."}
	case "read_connection":
		if postsToRead(call.Input) {
			return []string{"This read sends a body to the API, with the connection's secret. The API may take it as a change."}
		}
	}
	return nil
}

// postsToRead says a read through a connection is made with POST.
func postsToRead(input json.RawMessage) bool {
	var in struct {
		Method string `json:"method"`
	}
	return json.Unmarshal(input, &in) == nil && strings.EqualFold(strings.TrimSpace(in.Method), "POST")
}

// said are the arguments a call's sentence states. One of them is not
// listed again when the sentence holds it whole.
var said = map[string][]string{
	"create_document": {"title", "space", "path"}, "update_document": {"document"}, "edit_document": {"document"},
	"revert_document": {"document"}, "move_document": {"document", "to"}, "delete_document": {"document"},
	"share_document": {"documents", "recipient"}, "share_folder": {"folder", "recipient"},
	"unshare_folder": {"folder", "recipient"}, "ingest_text": {"title"}, "comment": {"document", "text"},
	"suggest_edit": {"document"}, "put_question": {"text"}, "remember": {"text"}, "ask_agent": {"agent", "question"},
	"send_to_connection": {"connection"}, "read_connection": {"connection", "path", "jql", "sql"},
	"publish_dashboard": {"title"}, "write_sheet": {"title"}, "create_automation": {"name"},
	"update_automation": {"automation"}, "run_automation": {"automation"}, "set_automation_enabled": {"automation"},
	"delete_automation": {"automation"},
}

// givenBy is what a call was given, in the order it was given, without what
// shown already shows whole and what its sentence says whole. Nothing is
// left out for being long: it is cut at MaxPreview and says so.
func givenBy(call model.Block, shown []string) []Given {
	skip := map[string]bool{}
	for _, name := range shown {
		skip[name] = true
	}
	sentence := Describe(call.Name, call.Input)
	inSentence := map[string]bool{}
	for _, name := range said[call.Name] {
		inSentence[name] = true
	}
	dec := json.NewDecoder(bytes.NewReader(call.Input))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	out := []Given{}
	for dec.More() && len(out) < maxGiven {
		kt, err := dec.Token()
		key, isKey := kt.(string)
		var raw json.RawMessage
		if err != nil || !isKey || dec.Decode(&raw) != nil {
			break
		}
		if skip[key] {
			continue
		}
		value, ok := givenValue(raw)
		if !ok {
			continue
		}
		g := Given{Name: strings.ReplaceAll(key, "_", " ")}
		g.Long = strings.ContainsAny(value, "\r\n") || len([]rune(value)) > 100
		if !g.Long && inSentence[key] && strings.Contains(sentence, value) {
			continue
		}
		g.Value, g.Cut = clip(value)
		out = append(out, g)
	}
	return out
}

// givenValue is an argument's value as the person reads it. Null says
// nothing was given; an empty text is said, since to some tools it means
// "clear this".
func givenValue(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0 || string(raw) == "null":
		return "", false
	case string(raw) == "true":
		return "yes", true
	case string(raw) == "false":
		return "no", true
	case raw[0] == '"':
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return string(raw), true
		}
		if strings.TrimSpace(text) == "" {
			return "(empty)", true
		}
		return strings.TrimRight(text, "\r\n"), true
	case raw[0] == '{' || raw[0] == '[':
		var pretty bytes.Buffer
		if json.Indent(&pretty, raw, "", "  ") != nil {
			return string(raw), true
		}
		return pretty.String(), true
	}
	return string(raw), true
}

// clip cuts what a preview shows to MaxPreview characters, at a line.
func clip(s string) (string, bool) {
	r := []rune(s)
	if len(r) <= MaxPreview {
		return s, false
	}
	cut := string(r[:MaxPreview])
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i+1]
	}
	return cut, true
}

// problem says, for the person, why a change would not apply.
func problem(err error) string {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return "The page it would change is not there, or you cannot read it."
	case errors.Is(err, domain.ErrForbidden):
		return "You cannot change that page."
	}
	// The error's own words, without what it is filed under: a dry run
	// saves nothing anyway.
	msg := err.Error()
	for _, kind := range []error{domain.ErrInvalid, domain.ErrConflict, domain.ErrVersionConflict} {
		msg = strings.TrimSuffix(msg, ": "+kind.Error())
	}
	msg = strings.TrimPrefix(msg, "nothing was saved: ")
	return "As it stands, this change would not apply: " + msg
}

// sendsPreview is what a send through a connection would send: a message's
// text as it is, anything else as indented JSON.
func sendsPreview(input json.RawMessage) *Preview {
	var in struct {
		Connection string          `json:"connection"`
		Payload    json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(input, &in) != nil || len(in.Payload) == 0 {
		return nil
	}
	p := &Preview{Address: in.Connection}
	var text string
	if json.Unmarshal(in.Payload, &text) == nil {
		p.Sends, p.Cut = clip(text)
		return p
	}
	var v any
	if json.Unmarshal(in.Payload, &v) != nil {
		return nil
	}
	pretty, _ := json.MarshalIndent(v, "", "  ")
	p.Sends, p.Cut = clip(string(pretty))
	return p
}
