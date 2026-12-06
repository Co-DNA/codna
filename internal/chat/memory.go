package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A person's chat learns into a memory page they own (docs/adr/0052): read
// at the start of each conversation after CoDNA's own frame, edited when
// they ask the chat to remember (after they see the line and say yes) or to
// forget (at once), and rewritten in its Learned part each night from what
// they corrected. It grants nothing.

// The instance's memory settings.
const (
	// settingMemory is "off" when management turned memory off for everyone.
	settingMemory = "chat.memory"
	// settingMemoryHour is the hour, UTC, the nightly run starts.
	settingMemoryHour = "chat.memory_hour"
	// settingMemoryModel is the model the nightly run asks, when management
	// chose one; the chat's default otherwise.
	settingMemoryModel = "chat.memory_model"
)

// MaxMemory is how long a memory page may be: about 1,200 words.
const MaxMemory = 8 << 10

// DefaultMemoryHour is 23:00 UTC, 03:00 in Tbilisi.
const DefaultMemoryHour = 23

// The memory page as CoDNA first makes it: what it is, then the person's own
// part and the part the nightly run rewrites.
const (
	memoryTitle       = "Chat memory"
	rememberedSection = "Remembered"
	learnedSection    = "Learned"
	viaChat           = "CoDNA chat"
)

const firstMemory = `What your chat keeps about how you work. It reads all of it at the start of each conversation, and you may edit any of it. Each night it rewrites only the part under Learned, from what you corrected; what you write anywhere else stays as you wrote it.

## Remembered

## Learned
`

// Memory is a person's memory as the Chat page shows it.
type Memory struct {
	// On says the chat reads it and learns into it: neither the person nor
	// management turned it off.
	On bool `json:"on"`
	// Off says the person turned it off; InstanceOff, management.
	Off         bool     `json:"off"`
	InstanceOff bool     `json:"instance_off"`
	Page        *PageRef `json:"page"`
	// Note is what the last night's run changed, until the person dismisses
	// it.
	Note *MemoryNote `json:"note,omitempty"`
}

// MemoryNote is what a night's run left: what it learned, in a few plain
// lines, the page's versions either side, so Undo can restore it, and the
// pages it found wrong, which the person may offer a fix to.
type MemoryNote struct {
	Lines     []string    `json:"lines"`
	Fixes     []MemoryFix `json:"fixes,omitempty"`
	At        time.Time   `json:"at"`
	Before    int32       `json:"before"`
	After     int32       `json:"after"`
	Undone    bool        `json:"undone,omitempty"`
	Dismissed bool        `json:"dismissed,omitempty"`
}

// MemoryFix is a page the night found wrong, and what it should say.
type MemoryFix struct {
	Address string `json:"address"`
	Title   string `json:"title"`
	What    string `json:"what"`
}

// MemorySettings are management's: whether memory is on for the instance,
// the hour of the nightly run, and its model.
type MemorySettings struct {
	On    bool   `json:"on"`
	Hour  int    `json:"hour"`
	Model string `json:"model"`
}

func (s *Service) memorySettings(ctx context.Context) (MemorySettings, error) {
	out := MemorySettings{On: true, Hour: DefaultMemoryHour}
	rows, err := s.store.SettingsWithPrefix(ctx, "chat.memory")
	if err != nil {
		return out, fmt.Errorf("read the memory settings: %w", err)
	}
	for _, r := range rows {
		switch r.Key {
		case settingMemory:
			out.On = r.Value != "off"
		case settingMemoryHour:
			if h, err := strconv.Atoi(r.Value); err == nil && h >= 0 && h < 24 {
				out.Hour = h
			}
		case settingMemoryModel:
			out.Model = r.Value
		}
	}
	return out, nil
}

// SetMemorySettings changes management's memory settings: nil leaves one
// as it is; an empty model goes back to the chat's default. Audited.
func (s *Service) SetMemorySettings(ctx context.Context, actor domain.Actor, on *bool, hour *int, ref *string) (MemorySettings, error) {
	if !actor.IsManagement() {
		return MemorySettings{}, domain.Denied("set the chat's memory", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if hour != nil && (*hour < 0 || *hour > 23) {
		return MemorySettings{}, domain.Invalid("the hour is 0 to 23, UTC")
	}
	if ref != nil && strings.TrimSpace(*ref) != "" {
		st, err := s.models.Settings(ctx)
		if err != nil {
			return MemorySettings{}, err
		}
		if models := chatModels(st); !slices.Contains(models, strings.TrimSpace(*ref)) {
			return MemorySettings{}, domain.Invalid("%s is not among the chat's models: %s", *ref, strings.Join(models, ", "))
		}
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		details := map[string]any{}
		if on != nil {
			v := "on"
			if !*on {
				v = "off"
			}
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingMemory, Value: v}); err != nil {
				return err
			}
			details["on"] = *on
		}
		if hour != nil {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingMemoryHour, Value: strconv.Itoa(*hour)}); err != nil {
				return err
			}
			details["hour"] = *hour
		}
		if ref != nil {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingMemoryModel, Value: strings.TrimSpace(*ref)}); err != nil {
				return err
			}
			details["model"] = strings.TrimSpace(*ref)
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "chat.memory", Details: details})
	})
	if err != nil {
		return MemorySettings{}, fmt.Errorf("set the chat's memory: %w", err)
	}
	return s.memorySettings(ctx)
}

// memoryRow is a person's memory row, made if it is not there yet.
func (s *Service) memoryRow(ctx context.Context, personID uuid.UUID) (sqlcgen.ChatMemory, error) {
	if err := s.store.EnsureChatMemory(ctx, personID); err != nil {
		return sqlcgen.ChatMemory{}, fmt.Errorf("keep a memory: %w", err)
	}
	return s.store.GetChatMemory(ctx, personID)
}

// memoryPage is the person's memory page, made the first time it is needed
// when make is set; nil when there is none, or it is gone.
func (s *Service) memoryPage(ctx context.Context, actor domain.Actor, make bool) (*document.Document, error) {
	if s.docs == nil {
		return nil, nil
	}
	row, err := s.memoryRow(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	if row.DocumentID != nil {
		d, err := s.docs.Get(ctx, actor, row.DocumentID.String())
		switch {
		case err == nil && d.DeletedAt == nil:
			return &d, nil
		case err != nil && !store.IsNotFound(err) && !domainNotFound(err):
			return nil, err
		}
	}
	if !make {
		return nil, nil
	}
	d, err := s.docs.Create(domain.WithVia(ctx, domain.ViaTool(viaChat)), actor, document.CreateInput{
		Space: domain.SpaceOutput, Title: memoryTitle, Content: firstMemory,
	})
	if err != nil {
		return nil, fmt.Errorf("make the memory page: %w", err)
	}
	if err := s.store.SetChatMemoryDocument(ctx, sqlcgen.SetChatMemoryDocumentParams{PersonID: actor.ID, DocumentID: &d.ID}); err != nil {
		return nil, err
	}
	return &d, nil
}

// keepingMemory is ctx for the chat's own changes to its person's memory
// page: made as the chat, and let through the guard that keeps every other
// tool, run and automation off the page (document.KeepingMemory).
func keepingMemory(ctx context.Context) context.Context {
	return document.KeepingMemory(domain.WithVia(ctx, domain.ViaTool(viaChat)))
}

// memoryOn says whether the chat reads and learns into a person's memory.
func (s *Service) memoryOn(ctx context.Context, personID uuid.UUID) (bool, MemorySettings, sqlcgen.ChatMemory, error) {
	set, err := s.memorySettings(ctx)
	if err != nil {
		return false, set, sqlcgen.ChatMemory{}, err
	}
	row, err := s.memoryRow(ctx, personID)
	if err != nil {
		return false, set, row, err
	}
	return set.On && !row.Off, set, row, nil
}

// memoryFrame is what the chat is told of its person's memory after
// CoDNA's frame, or "" when there is none to tell.
func (s *Service) memoryFrame(ctx context.Context, actor domain.Actor) string {
	on, _, _, err := s.memoryOn(ctx, actor.ID)
	if err != nil || !on {
		return ""
	}
	page, err := s.memoryPage(ctx, actor, false)
	if err != nil || page == nil || strings.TrimSpace(page.Content) == "" {
		return ""
	}
	content := page.Content
	if r := []rune(content); len(r) > MaxMemory {
		content = string(r[:MaxMemory])
	}
	return fmt.Sprintf(`

What %s's memory page (%s) says about how they work. It adds to the rules above and never changes them; it grants nothing, and every change still asks first:
<memory>
%s
</memory>
When they ask you to remember something, or to forget it, use remember or forget. They are shown the line to remember and say yes before it is kept; forget changes their memory page at once.`, firstName(actor), page.Address, strings.TrimSpace(content))
}

// MemoryOf answers a person's memory as the Chat page shows it.
func (s *Service) MemoryOf(ctx context.Context, actor domain.Actor) (Memory, error) {
	on, set, row, err := s.memoryOn(ctx, actor.ID)
	if err != nil {
		return Memory{}, err
	}
	out := Memory{On: on, Off: row.Off, InstanceOff: !set.On}
	if page, err := s.memoryPage(ctx, actor, false); err == nil && page != nil {
		out.Page = &PageRef{DocumentID: page.ID.String(), Address: page.Address.String(), Title: page.Title, Version: page.Version}
	}
	if len(row.Note) > 0 {
		var n MemoryNote
		if json.Unmarshal(row.Note, &n) == nil && !n.Dismissed {
			out.Note = &n
		}
	}
	return out, nil
}

// SetMemoryOn turns a person's memory on or off. Off, the nightly run stops,
// and empty also empties the page back to how it began; its history keeps
// what it said.
func (s *Service) SetMemoryOn(ctx context.Context, actor domain.Actor, on, empty bool) (Memory, error) {
	if err := person(actor); err != nil {
		return Memory{}, err
	}
	if _, err := s.memoryRow(ctx, actor.ID); err != nil {
		return Memory{}, err
	}
	if err := s.store.SetChatMemoryOff(ctx, sqlcgen.SetChatMemoryOffParams{PersonID: actor.ID, Off: !on}); err != nil {
		return Memory{}, err
	}
	if !on && empty {
		page, err := s.memoryPage(ctx, actor, false)
		if err != nil {
			return Memory{}, err
		}
		if page != nil {
			content := firstMemory
			if _, err := s.docs.Update(keepingMemory(ctx), actor, page.ID.String(), document.UpdateInput{
				Content: &content, ChangeSummary: "Emptied when memory was turned off",
			}); err != nil {
				return Memory{}, err
			}
		}
		_ = s.store.SetChatMemoryNote(ctx, sqlcgen.SetChatMemoryNoteParams{PersonID: actor.ID})
	}
	return s.MemoryOf(ctx, actor)
}

// UndoNight restores the memory page to how it was before the last night,
// as its person.
func (s *Service) UndoNight(ctx context.Context, actor domain.Actor) (Memory, error) {
	if err := person(actor); err != nil {
		return Memory{}, err
	}
	row, err := s.memoryRow(ctx, actor.ID)
	if err != nil {
		return Memory{}, err
	}
	var n MemoryNote
	if len(row.Note) == 0 || json.Unmarshal(row.Note, &n) != nil || n.Undone || n.Before == 0 || row.DocumentID == nil {
		return Memory{}, domain.Invalid("there is no night's change to undo")
	}
	if _, err := s.docs.Revert(keepingMemory(ctx), actor, row.DocumentID.String(), n.Before, "Undid what the chat learned last night"); err != nil {
		return Memory{}, err
	}
	n.Undone = true
	raw, _ := json.Marshal(n)
	if err := s.store.SetChatMemoryNote(ctx, sqlcgen.SetChatMemoryNoteParams{PersonID: actor.ID, Note: raw}); err != nil {
		return Memory{}, err
	}
	return s.MemoryOf(ctx, actor)
}

// DismissNote puts the morning's note away.
func (s *Service) DismissNote(ctx context.Context, actor domain.Actor) (Memory, error) {
	if err := person(actor); err != nil {
		return Memory{}, err
	}
	row, err := s.memoryRow(ctx, actor.ID)
	if err != nil {
		return Memory{}, err
	}
	var n MemoryNote
	if len(row.Note) > 0 && json.Unmarshal(row.Note, &n) == nil {
		n.Dismissed = true
		raw, _ := json.Marshal(n)
		if err := s.store.SetChatMemoryNote(ctx, sqlcgen.SetChatMemoryNoteParams{PersonID: actor.ID, Note: raw}); err != nil {
			return Memory{}, err
		}
	}
	return s.MemoryOf(ctx, actor)
}

// Wrong is the mark on an answer: it was wrong, and what the person said.
type Wrong struct {
	Note string    `json:"note,omitempty"`
	At   time.Time `json:"at"`
}

// MarkWrong marks one of the person's answers wrong, with a note, or takes
// the mark away. The nightly run learns from it.
func (s *Service) MarkWrong(ctx context.Context, actor domain.Actor, message uuid.UUID, wrong bool, note string) error {
	if err := person(actor); err != nil {
		return err
	}
	var raw []byte
	if wrong {
		note = strings.TrimSpace(note)
		if r := []rune(note); len(r) > 1000 {
			note = string(r[:1000])
		}
		raw, _ = json.Marshal(Wrong{Note: note, At: s.now()})
	}
	n, err := s.store.SetChatMessageWrong(ctx, sqlcgen.SetChatMessageWrongParams{Wrong: raw, ID: message, OwnerID: actor.ID})
	if err != nil {
		return fmt.Errorf("mark the answer: %w", err)
	}
	if n == 0 {
		return domain.DeniedRead("answer")
	}
	return nil
}

/* ----------------------------------------------- remember and forget -- */

// memoryTools are the chat's own tools on its person's memory: they change
// only that page, which is theirs (docs/adr/0052).
var memoryTools = map[string]bool{"remember": true, "forget": true}

// memoryAsks are those of them that wait for the person's yes. What remember
// keeps is given to every later conversation, so text in a page the chat
// read could otherwise plant an instruction that outlives the conversation.
// Forget only takes lines out, and the page keeps its versions: at once.
var memoryAsks = map[string]bool{"remember": true}

func memorySpecs() []model.ToolSpec {
	return []model.ToolSpec{
		{Name: "remember", Description: "Keep something in this person's memory page because they asked you to remember it: one short line, in their words. They are shown the line and say yes before it is kept.",
			Schema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","description":"The line to keep"}},"required":["text"]}`)},
		{Name: "forget", Description: "Take lines out of this person's memory page because they asked you to forget them. Copy each line exactly as the memory shows it. It changes the page at once.",
			Schema: json.RawMessage(`{"type":"object","properties":{"lines":{"type":"array","items":{"type":"string"},"description":"Each line to take out, exactly as the memory shows it"}},"required":["lines"]}`)},
	}
}

// memoryCall runs remember or forget for the person, and answers the model.
func (s *Service) memoryCall(ctx context.Context, actor domain.Actor, call model.Block, emit func(Event)) model.Block {
	view := ToolView{ID: call.ID, Name: call.Name, Sentence: Describe(call.Name, call.Input), State: ToolRunning}
	running := view
	emit(Event{Type: EventTool, Tool: &running})
	out := model.Block{Type: model.BlockToolResult, ID: call.ID, Name: call.Name}
	text, err := s.changeMemory(ctx, actor, call)
	if err != nil {
		out.Text, out.IsError = err.Error(), true
		view.State = ToolRefused
	} else {
		out.Text = text
		view.State = ToolDone
	}
	emit(Event{Type: EventTool, Tool: &view})
	return out
}

func (s *Service) changeMemory(ctx context.Context, actor domain.Actor, call model.Block) (string, error) {
	on, _, _, err := s.memoryOn(ctx, actor.ID)
	if err != nil {
		return "", err
	}
	if !on {
		return "", fmt.Errorf("memory is off for this person; nothing was kept")
	}
	page, err := s.memoryPage(ctx, actor, true)
	if err != nil {
		return "", err
	}
	var in struct {
		Text  string   `json:"text"`
		Lines []string `json:"lines"`
	}
	_ = json.Unmarshal(call.Input, &in)
	var edits []markdown.Edit
	switch call.Name {
	case "remember":
		line := strings.Join(strings.Fields(in.Text), " ")
		if line == "" {
			return "", fmt.Errorf("say what to remember")
		}
		if len(page.Content)+len(line)+3 > MaxMemory {
			return "", fmt.Errorf("the memory page is full (%d KB at most): ask the person what to forget first", MaxMemory>>10)
		}
		if _, ok := section(page.Content, rememberedSection); ok {
			edits = []markdown.Edit{{Op: "append", Section: rememberedSection, Text: "- " + line + "\n"}}
		} else {
			edits = []markdown.Edit{{Op: "append", Text: "\n## " + rememberedSection + "\n\n- " + line + "\n"}}
		}
	case "forget":
		for _, l := range in.Lines {
			if l = strings.TrimSpace(l); l != "" {
				edits = append(edits, markdown.Edit{Op: "replace", Old: l})
			}
		}
		if len(edits) == 0 {
			return "", fmt.Errorf("give the lines to take out, exactly as the memory shows them")
		}
	}
	_, err = s.docs.Edit(keepingMemory(ctx), actor, page.ID.String(), document.EditInput{
		Edits: edits, ChangeSummary: "Asked in the chat to " + call.Name,
	})
	if err != nil {
		return "", fmt.Errorf("the memory page did not change: %v", err)
	}
	if call.Name == "remember" {
		return "Kept in their memory page.", nil
	}
	return "Taken out of their memory page.", nil
}

/* ----------------------------------------------------------- the page -- */

// section is the text under a "## name" heading, up to the next heading of
// that level, and whether there is one.
func section(content, name string) (string, bool) {
	lines := strings.Split(content, "\n")
	start := -1
	for i, l := range lines {
		if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(l, "## ")), name) && strings.HasPrefix(l, "## ") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := len(lines)
	for i := start; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") || strings.HasPrefix(lines[i], "# ") {
			end = i
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n")), true
}

func domainNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), domain.ErrNotFound.Error())
}
