package chat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Co-DNA/codna/internal/model"
)

/* ------------------------------------------- the tools a call is given -- */

// The chat's model is given CoDNA's core tools with every call, and the
// rest only once it turns them on. All 71 of CoDNA's MCP tools, with their
// descriptions and schemas, came to about 18,700 tokens, sent again on every
// call of every turn: on 2026-12-16 a hosted instance's chat read about
// 70,000 tokens a call, and a question that searched, read a page and
// answered paid for the whole list three times. The core and the list of
// the rest come to about 5,000. The conversations so far had used search,
// get_document, list_documents, create_document, edit_document and brief.

// coreTools are the tools every call is given, as far as the person's session
// offers them: finding and reading pages, writing them, commenting, and
// asking the agents the instructions list.
var coreTools = map[string]bool{
	"brief": true, "search": true, "get_document": true, "list_documents": true,
	"create_document": true, "edit_document": true, "update_document": true,
	"comment": true, "ask_agent": true,
}

// moreToolsName is the chat's own tool that turns on the others.
const moreToolsName = "more_tools"

// catalogueLine is the most of a tool's description the catalogue shows.
const catalogueLine = 160

func moreToolsSpec() model.ToolSpec {
	return model.ToolSpec{Name: moreToolsName,
		Description: "Turn on more of CoDNA's tools, named under More tools in your instructions. They stay on for the rest of the conversation: call them once this answers.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"tools":{"type":"array","items":{"type":"string"},"description":"The names of the tools to turn on"}},"required":["tools"]}`)}
}

// toolSet is what a call is given of CoDNA's tools: the core ones and those
// the conversation sent so far turned on or called, in the order the
// session lists them, then more_tools when any are left out. A tool stays on
// once on, so the list changes as seldom as it can: a provider reads its
// cache only for a prompt that starts the same.
func toolSet(all []model.ToolSpec, sent []stored) []model.ToolSpec {
	on := turnedOn(sent)
	out := make([]model.ToolSpec, 0, len(coreTools)+len(on)+1)
	left := false
	for _, t := range all {
		if coreTools[t.Name] || on[t.Name] {
			out = append(out, t)
		} else {
			left = true
		}
	}
	if left {
		out = append(out, moreToolsSpec())
	}
	return out
}

// turnedOn are the tools named in the conversation's calls: those more_tools
// was asked for, and every tool the model called, which keeps the call's
// tool given while the call is in what is sent.
func turnedOn(msgs []stored) map[string]bool {
	on := map[string]bool{}
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if b.Type != model.BlockToolUse {
				continue
			}
			if b.Name != moreToolsName {
				on[b.Name] = true
				continue
			}
			for _, name := range moreToolsAsked(b.Input) {
				on[name] = true
			}
		}
	}
	return on
}

// moreToolsAsked are the names a more_tools call gave.
func moreToolsAsked(input json.RawMessage) []string {
	var in struct {
		Tools []string `json:"tools"`
	}
	_ = json.Unmarshal(input, &in)
	var out []string
	for _, name := range in.Tools {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// catalogue is the part of the frame that names the tools left out of the
// core, each with the start of what it does, so the model knows what it can
// turn on. Empty when none are left out.
func catalogue(all []model.ToolSpec) string {
	var b strings.Builder
	for _, t := range all {
		if coreTools[t.Name] {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", t.Name, firstSentence(t.Description, catalogueLine))
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nMore tools: besides the tools you are given, CoDNA has these. To use one, call " + moreToolsName +
		" with its name first, then call it.\n" + b.String()
}

// firstSentence is a description's first sentence, or its first limit
// characters.
func firstSentence(desc string, limit int) string {
	desc = oneLine(desc)
	for i, r := range desc {
		if strings.ContainsRune(".:;", r) {
			next := i + utf8.RuneLen(r)
			if next == len(desc) || desc[next] == ' ' {
				desc = desc[:next]
				break
			}
		}
	}
	if utf8.RuneCountInString(desc) > limit {
		desc = string([]rune(desc)[:limit-1]) + "…"
	}
	return desc
}

// moreTools answers a more_tools call: which of the tools it named are on
// now. all is every tool the session offers.
func moreTools(call model.Block, all map[string]toolInfo) model.Block {
	out := model.Block{Type: model.BlockToolResult, ID: call.ID, Name: call.Name}
	var on, already, none []string
	for _, name := range moreToolsAsked(call.Input) {
		switch _, ok := all[name]; {
		case !ok:
			none = append(none, name)
		case coreTools[name]:
			already = append(already, name)
		default:
			on = append(on, name)
		}
	}
	var says []string
	if len(on) > 0 {
		says = append(says, fmt.Sprintf("On now: %s. Call them as you need; they stay on for the rest of the conversation.", strings.Join(on, ", ")))
	}
	if len(already) > 0 {
		says = append(says, fmt.Sprintf("Already given to you: %s.", strings.Join(already, ", ")))
	}
	if len(none) > 0 {
		says = append(says, fmt.Sprintf("There is no tool called %s; the ones to turn on are under More tools in your instructions.", strings.Join(none, ", ")))
	}
	if len(says) == 0 {
		says = append(says, "Name the tools to turn on, from More tools in your instructions.")
	}
	out.Text = strings.Join(says, " ")
	out.IsError = len(on) == 0 && len(already) == 0
	return out
}
