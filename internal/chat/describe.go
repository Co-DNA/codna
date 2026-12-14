package chat

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Describe says what a tool call does, as one plain sentence the person
// reads before saying Do it (docs/adr/0050): "Share Loan scoring with
// product@acme.ge, to edit". A tool with no sentence of its own is named
// with what it was given.
func Describe(tool string, input json.RawMessage) string {
	var a map[string]any
	_ = json.Unmarshal(input, &a)
	str := func(k string) string {
		switch v := a[k].(type) {
		case string:
			return strings.TrimSpace(v)
		case float64:
			return fmt.Sprint(v)
		case bool:
			if v {
				return "yes"
			}
		}
		return ""
	}
	list := func(k string) string {
		switch v := a[k].(type) {
		case []any:
			var out []string
			for _, x := range v {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
			return joinAnd(out)
		case string:
			return v
		}
		return ""
	}
	q := func(s string) string { return "“" + cut(s, 80) + "”" }
	where := func() string {
		w := str("space")
		if p := str("path"); p != "" {
			w += ":" + p
		}
		return w
	}

	if localTools[tool] {
		return describeLocal(tool, a)
	}
	switch tool {
	case "search":
		s := "Search for " + q(str("query"))
		if w := where(); w != "" {
			s += " in " + w
		}
		return s
	case "get_document":
		switch {
		case str("section") != "":
			return fmt.Sprintf("Read the section %s of %s", q(str("section")), str("document"))
		case a["outline"] == true:
			return "Read the outline of " + str("document")
		case a["comments"] == true:
			return "Read the comments on " + str("document")
		}
		return "Read " + str("document")
	case "list_documents":
		if w := where(); w != "" {
			return "List the pages in " + w
		}
		return "List pages"
	case "get_file":
		return "Open a file in " + firstOf(str("document"), "a page")
	case "document_history":
		return "Read the history of " + str("document")
	case "backlinks":
		return "Find the pages linking to " + str("document")
	case "related_documents":
		return "Find pages related to " + str("document")
	case "list_access":
		return "See who " + str("document") + " is shared with"
	case "preview_share":
		return "Check who sharing would reach"
	case "whoami":
		return "Check who you are here"
	case "decide_proposal":
		switch str("decision") {
		case "send":
			return "Send a proposal of the keeper's on to the page's editors"
		case "apply":
			return "Apply a proposal of the keeper's"
		}
		return "Drop a proposal of the keeper's"
	case "brief":
		if about := str("about"); about != "" {
			return "Look up what is here on " + q(about)
		}
		return "Check where things stand"

	case "create_document":
		s := "Create the page " + q(str("title"))
		if w := where(); w != "" {
			s += " in " + w
		}
		return s
	case "update_document":
		// The older fields change part of the page; content replaces it all;
		// with neither, only what the page is called or says of itself.
		doc, sec := str("document"), str("section")
		in := doc
		if sec != "" {
			in = fmt.Sprintf("the section %s of %s", q(sec), doc)
		}
		switch _, replaces := a["replace_with"]; {
		case str("find") != "" && replaces:
			return fmt.Sprintf("Replace %s in %s", q(str("find")), doc)
		case a["section_content"] != nil:
			return "Rewrite " + in
		case str("append") != "":
			return "Add to the end of " + in
		case str("content") != "":
			return "Replace the whole text of " + doc
		case str("title") != "":
			return fmt.Sprintf("Rename %s to %s", doc, q(str("title")))
		case a["tags"] != nil:
			return "Change the tags of " + doc
		case a["frontmatter"] != nil:
			return "Change what " + doc + " says of itself"
		}
		return "Change " + doc
	case "edit_document":
		s := "Edit " + str("document")
		if why := str("change_summary"); why != "" {
			s += ": " + cut(why, 120)
		}
		return s
	case "revert_document":
		return "Undo a change to " + str("document")
	case "move_document":
		return fmt.Sprintf("Move %s to %s", str("document"), str("to"))
	case "delete_document":
		return "Delete " + str("document")
	case "share_document":
		return fmt.Sprintf("Share %s with %s, to %s", firstOf(list("documents"), "pages"), firstOf(str("recipient"), "someone"), permission(str("permission")))
	case "share_folder":
		return fmt.Sprintf("Share the folder %s with %s, to %s", str("folder"), firstOf(str("recipient"), "someone"), permission(str("permission")))
	case "unshare_folder":
		return fmt.Sprintf("Stop sharing the folder %s with %s", str("folder"), firstOf(str("recipient"), "someone"))
	case "ingest_text":
		return "Keep " + q(str("title")) + " in raw, as it is"
	case "comment":
		switch {
		case a["resolve"] == true:
			return "Resolve a comment on " + str("document")
		case a["reopen"] == true:
			return "Reopen a comment on " + str("document")
		case str("thread") != "":
			return fmt.Sprintf("Reply on %s: %s", str("document"), q(str("text")))
		}
		return fmt.Sprintf("Comment on %s: %s", str("document"), q(str("text")))
	case "suggest_edit":
		s := "Suggest a change to " + str("document")
		if why := str("reason"); why != "" {
			s += ": " + cut(why, 120)
		}
		return s
	case "put_question":
		return fmt.Sprintf("Ask %s: %s", firstOf(list("to"), "people"), q(str("text")))
	case "withdraw_question":
		return "Withdraw a question you asked"
	case "start_session":
		mode := map[string]string{"ask": ", asking before each change", "suggest": ", suggesting changes only", "read": ", only reading"}[str("mode")]
		return fmt.Sprintf("Start a sub-session%s: %s", mode, q(str("brief")))
	case "list_sessions":
		return "List the sub-sessions"
	case "wait_sessions":
		if n := list("names"); n != "" {
			return "Wait for " + n
		}
		return "Wait for the sub-sessions"
	case "read_report":
		return "Read the report of " + firstOf(str("name"), "a sub-session")
	case "send_to_session":
		return fmt.Sprintf("Write to %s: %s", firstOf(str("name"), "a sub-session"), q(str("text")))
	case "stop_session":
		return "Stop " + firstOf(str("name"), "the sub-sessions")
	case "remember":
		return "Remember: " + q(str("text"))
	case "forget":
		return "Forget: " + q(firstOf(list("lines"), "a line"))
	case "ask_agent":
		return fmt.Sprintf("Ask %s: %s", firstOf(str("agent"), "an agent"), q(str("question")))
	case "read_connection":
		conn := firstOf(str("connection"), "a connection")
		switch {
		case strings.EqualFold(str("method"), "POST"):
			return fmt.Sprintf("Send a POST to %s through %s, to read what it answers", firstOf(str("path"), "its address"), conn)
		case str("jql") != "":
			return fmt.Sprintf("Search %s for %s", conn, q(str("jql")))
		case str("sql") != "":
			return fmt.Sprintf("Query %s: %s", conn, q(str("sql")))
		case str("path") != "":
			return fmt.Sprintf("Read %s from %s", str("path"), conn)
		}
		return "Read from " + conn
	case "send_to_connection":
		return sendSentence(firstOf(str("connection"), "a connection"), a["payload"])
	case "publish_dashboard":
		return "Publish the dashboard " + firstOf(q(str("title")), str("document"))
	case "write_sheet":
		return "Write the sheet " + firstOf(q(str("title")), str("document"))
	case "create_automation":
		s := "Set up the automation " + q(str("name"))
		switch {
		case str("schedule") != "":
			s += ", to run on the schedule " + str("schedule")
		case str("triggers") != "":
			s += ", to run on " + str("triggers")
		case str("from") != "":
			s += ", to run when " + str("from") + " is sent to"
		}
		return s
	case "update_automation":
		return "Change the automation " + str("automation")
	case "run_automation":
		if a["dry_run"] == true || a["preview"] == true {
			return "Try the automation " + str("automation") + " without applying anything"
		}
		return "Run the automation " + str("automation")
	case "set_automation_enabled":
		if a["enabled"] == true {
			return "Switch on the automation " + str("automation")
		}
		return "Switch off the automation " + str("automation")
	case "delete_automation":
		return "Delete the automation " + str("automation")
	}
	return generic(tool, a)
}

// generic names a tool by what it was given, for a tool with no sentence of
// its own.
func generic(tool string, a map[string]any) string {
	name := strings.ReplaceAll(tool, "_", " ")
	name = strings.ToUpper(name[:1]) + name[1:]
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		var v string
		switch x := a[k].(type) {
		case string:
			v = x
		case float64, bool:
			v = fmt.Sprint(x)
		default:
			continue
		}
		parts = append(parts, k+": "+cut(v, 60))
		if len(parts) == 3 {
			break
		}
	}
	if len(parts) == 0 {
		return name
	}
	return name + " (" + strings.Join(parts, ", ") + ")"
}

func permission(p string) string {
	switch p {
	case "write":
		return "edit"
	case "", "read":
		return "read"
	}
	return p
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" && v != "“”" {
			return v
		}
	}
	return ""
}

func joinAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	if len(items) > 4 {
		return strings.Join(items[:3], ", ") + fmt.Sprintf(" and %d more", len(items)-3)
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func cut(s string, n int) string {
	s = oneLine(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// sendSentence says what a send through a connection does: a message posted,
// an issue moved or commented on, or a call made.
func sendSentence(conn string, payload any) string {
	q := func(s string) string { return "“" + cut(strings.TrimSpace(s), 80) + "”" }
	switch p := payload.(type) {
	case string:
		return fmt.Sprintf("Send to %s: %s", conn, q(p))
	case map[string]any:
		if t, ok := p["transition"].(map[string]any); ok {
			return fmt.Sprintf("Move %v to %v in %s", t["key"], t["to"], conn)
		}
		if c, ok := p["comment"].(map[string]any); ok {
			body, _ := c["body"].(string)
			return fmt.Sprintf("Comment on %v in %s: %s", c["key"], conn, q(body))
		}
		if m, ok := p["method"].(string); ok {
			path, _ := p["path"].(string)
			return fmt.Sprintf("%s %s through %s", strings.ToUpper(m), path, conn)
		}
		if t, ok := p["text"].(string); ok && t != "" {
			return fmt.Sprintf("Send to %s: %s", conn, q(t))
		}
	}
	return "Send a message to " + conn
}
