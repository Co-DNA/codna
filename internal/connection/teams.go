package connection

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// teamsHosts are where a Teams workflow's address is: Power Automate's, on
// Logic Apps or the Power Platform. The Office 365 connectors Teams had
// before are retired, and not taken.
var teamsHosts = []string{"logic.azure.com", "powerplatform.com"}

func teamsHost(host string) bool {
	for _, h := range teamsHosts {
		if strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// teamsMessage is what a script gives a Teams connection when it wants more
// than a line: a heading, the text, and a link with its button's words.
type teamsMessage struct {
	Title  string `json:"title"`
	Text   string `json:"text"`
	URL    string `json:"url"`
	Button string `json:"button"`
	// Type and Attachments are a message that already carries its cards,
	// which goes as it is.
	Type        string          `json:"type"`
	Attachments json.RawMessage `json:"attachments"`
}

// teamsBody makes what a script posts into the message a Teams workflow
// takes: a string becomes a card's text; { title, text, url, button } a card
// with a heading and a button that opens the link; a message of type
// "message" with its attachments goes as it is.
func teamsBody(trimmed string) (json.RawMessage, string) {
	var m teamsMessage
	switch trimmed[0] {
	case '"':
		if err := json.Unmarshal([]byte(trimmed), &m.Text); err != nil {
			return nil, "the payload is not JSON"
		}
	case '{':
		if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
			return nil, "Teams takes a message: a string, or an object with text, and title, url and button if you like"
		}
		if m.Type == "message" && len(m.Attachments) > 0 {
			return json.RawMessage(trimmed), ""
		}
	default:
		return nil, "Teams takes a message: a string, or an object with text, and title, url and button if you like"
	}
	m.Title, m.Text, m.URL, m.Button = strings.TrimSpace(m.Title), strings.TrimSpace(m.Text), strings.TrimSpace(m.URL), strings.TrimSpace(m.Button)
	if m.Text == "" && m.Title == "" {
		return nil, "a Teams message needs its text"
	}
	if m.URL != "" {
		if u, err := url.Parse(m.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Sprintf("a Teams message's url is a web address, and %q is not one", m.URL)
		}
	}
	body := []map[string]any{}
	if m.Title != "" {
		body = append(body, map[string]any{"type": "TextBlock", "text": m.Title, "weight": "Bolder", "size": "Medium", "wrap": true})
	}
	if m.Text != "" {
		body = append(body, map[string]any{"type": "TextBlock", "text": m.Text, "wrap": true})
	}
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard", "version": "1.4", "body": body,
	}
	if m.URL != "" {
		button := m.Button
		if button == "" {
			button = "Open"
		}
		card["actions"] = []map[string]any{{"type": "Action.OpenUrl", "title": button, "url": m.URL}}
	}
	out, err := json.Marshal(map[string]any{
		"type": "message",
		"attachments": []map[string]any{{
			"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card,
		}},
	})
	if err != nil {
		return nil, "the payload is not JSON"
	}
	return out, ""
}
