package chat

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/Co-DNA/codna/internal/model"
)

// The conversation the model is sent with each call holds what tools
// answered in every earlier turn, and a page read once was sent whole with
// every call after it: on the hosted instance whose chat was used most, page
// reads averaged 14,600 characters and tool results were four fifths of the
// history. Once the person has written again, the model has answered from
// them, and what it answered stays. Results from earlier turns are sent cut
// to their start, and so are long values the model wrote into its calls
// there, such as a page it saved. The turn in progress is sent whole: the
// model is working from it. Replayed over the hosted chats on 2026-12-16,
// this sent 71% fewer characters of history on that instance, and 18% fewer
// on the next, where most conversations are one turn.
//
// What is cut is the same on every call, and only the turn the person has
// just closed is newly cut, so the start of the conversation is sent as it
// was before and a provider's cache still serves it.

// trimmed is the conversation as the model is sent it: what tools answered
// before the person's latest message, and the long values the model wrote
// into its calls then, cut to OldResultChars. The messages kept are not
// changed.
func trimmed(msgs []stored) []stored {
	last := -1
	for i := range msgs {
		if startsTurn(msgs[i]) {
			last = i
		}
	}
	if last <= 0 {
		return msgs
	}
	out := make([]stored, len(msgs))
	copy(out, msgs)
	for i := 0; i < last; i++ {
		var blocks []model.Block
		for j, b := range msgs[i].Blocks {
			switch b.Type {
			case model.BlockToolResult:
				text, cut := cutResult(b.Text)
				if !cut {
					continue
				}
				b.Text = text
			case model.BlockToolUse:
				input, cut := cutInput(b.Input)
				if !cut {
					continue
				}
				b.Input = input
			default:
				continue
			}
			if blocks == nil {
				blocks = append([]model.Block(nil), msgs[i].Blocks...)
			}
			blocks[j] = b
		}
		if blocks != nil {
			out[i].Message = model.Message{Role: msgs[i].Role, Blocks: blocks}
		}
	}
	return out
}

// cutResult is a tool's answer from an earlier turn: whole when it is
// short, its start and a note when it is not.
func cutResult(text string) (string, bool) {
	runes := []rune(text)
	if len(runes) <= OldResultChars {
		return text, false
	}
	return string(runes[:OldResultChars]) + fmt.Sprintf(
		"\n\n[Only the first %d of %d characters are given again, as this was read before the person's latest message. Call the tool again for the rest.]",
		OldResultChars, len(runes)), true
}

// cutInput is what the model wrote into a call in an earlier turn, with
// every string longer than OldResultChars cut to its start; unchanged when
// none is.
func cutInput(input json.RawMessage) (json.RawMessage, bool) {
	if len(input) <= OldResultChars {
		return input, false
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return input, false
	}
	v, cut := cutStrings(v)
	if !cut {
		return input, false
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return input, false
	}
	return json.RawMessage(bytes.TrimSpace(b.Bytes())), true
}

// cutStrings cuts every string in a JSON value longer than OldResultChars.
func cutStrings(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		runes := []rune(x)
		if len(runes) <= OldResultChars {
			return x, false
		}
		return string(runes[:OldResultChars]) + fmt.Sprintf("… [%d more characters, given before the person's latest message]", len(runes)-OldResultChars), true
	case map[string]any:
		changed := false
		for k, e := range x {
			e, cut := cutStrings(e)
			x[k], changed = e, changed || cut
		}
		return x, changed
	case []any:
		changed := false
		for i, e := range x {
			e, cut := cutStrings(e)
			x[i], changed = e, changed || cut
		}
		return x, changed
	}
	return v, false
}
