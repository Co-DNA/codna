package automation

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sandbox"
)

// Media links (docs/adr/0055): codna.mediaLink gives a script a stand-in for
// a link to a recording, and the stand-in becomes a link only in a call's
// body or query, when the call is made. The link itself never reaches the
// script, a page or a record.

const (
	// MaxMediaLinks is how many recordings one run may link to: at most 99,
	// for its stand-ins' two digits.
	MaxMediaLinks = 10
	// How long a link lasts, from when its call is made.
	mediaLinkDefault = time.Hour
	mediaLinkMin     = 5 * time.Minute
	mediaLinkMax     = 6 * time.Hour
)

// markRe finds a stand-in: codna-media-, the run's nonce, and which link. Its
// characters are the same written into JSON or a URL's query, so it is found
// as it was put in either.
//
// The number is always two digits, so that one stand-in is never the start of
// another (-1 of -10) where they are put in place of each other.
var markRe = regexp.MustCompile(`codna-media-([0-9a-f]{24})-([0-9]{2})`)

// mediaLinks are the links one run asked for. The nonce is the run's own, so
// a stand-in that came in from outside (a request, an answer) and was passed
// on asks for nothing.
type mediaLinks struct {
	nonce string
	asked []connection.MediaLink
}

func newMediaLinks() *mediaLinks {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("automation: no randomness for a run's nonce: %v", err))
	}
	return &mediaLinks{nonce: hex.EncodeToString(b)}
}

// ask is a stand-in for a link to the recording of the page id at address,
// good for d once made; the same page and time asked twice is one link.
func (m *mediaLinks) ask(doc domain.Address, id string, d time.Duration) (string, error) {
	seconds := int(d / time.Second)
	for _, l := range m.asked {
		if l.Document.String() == id && l.Seconds == seconds {
			return l.Mark, nil
		}
	}
	if len(m.asked) >= MaxMediaLinks {
		return "", domain.Invalid("a run links to at most %d recordings", MaxMediaLinks)
	}
	l := connection.MediaLink{
		Mark:    fmt.Sprintf("codna-media-%s-%02d", m.nonce, len(m.asked)+1),
		Address: doc.String(), Seconds: seconds,
	}
	if err := l.Document.UnmarshalText([]byte(id)); err != nil {
		return "", err
	}
	m.asked = append(m.asked, l)
	return l.Mark, nil
}

// holds says whether raw holds one of this run's stand-ins.
func (m *mediaLinks) holds(raw []byte) bool {
	return m != nil && m.nonce != "" && bytes.Contains(raw, []byte("codna-media-"+m.nonce))
}

// misplaced says why an action may not go ahead for the stand-ins it holds,
// or "": one of this run's goes only in a call's body or query, never in a
// page, an email, a post, a question, the state, or what is handed back.
func (m *mediaLinks) misplaced(action sandbox.Action) string {
	if m == nil || len(m.asked) == 0 {
		return ""
	}
	const where = "a media link goes only in a call's body or query (codna.mediaLink), where it becomes a link when the call is made"
	if action.Type == "call" {
		if m.holds(action.Then) {
			return where + "; this call's then holds one"
		}
		return ""
	}
	raw, err := json.Marshal(action)
	if err != nil || m.holds(raw) {
		return where + "; this " + strings.ReplaceAll(action.Type, "_", " ") + " holds one"
	}
	return ""
}

// in are the links a call carries, by the stand-ins in its body and query,
// or why it may not be made: a stand-in in a header, or one this run did not
// make (from an earlier run, or from outside).
func (m *mediaLinks) in(call connection.Call) ([]connection.MediaLink, string) {
	for name, value := range call.Headers {
		if markRe.MatchString(value) {
			return nil, fmt.Sprintf("a media link goes in a call's body or query, not a header (%s)", name)
		}
	}
	where, query, _ := strings.Cut(call.Path, "?")
	if markRe.MatchString(where) {
		return nil, "a media link goes in a call's body or query, not its path"
	}
	var out []connection.MediaLink
	seen := map[string]bool{}
	for _, found := range append(markRe.FindAllSubmatch(call.Body, -1), markRe.FindAllSubmatch([]byte(query), -1)...) {
		mark := string(found[0])
		if seen[mark] {
			continue
		}
		seen[mark] = true
		n, _ := strconv.Atoi(string(found[2]))
		if m == nil || string(found[1]) != m.nonce || n < 1 || n > len(m.asked) {
			return nil, "it holds a media link this run did not make: a link is made by codna.mediaLink in the run that sends it, never kept or handed back"
		}
		out = append(out, m.asked[n-1])
	}
	return out, ""
}

// linkOptions are what codna.mediaLink was asked: how long the link lasts,
// and whom else the page must be readable by.
type linkOptions struct {
	expires time.Duration
	// as is a person who must be able to read the page too: whoever asked
	// for the link, such as a dashboard's actor, so that a script run on
	// their word links nothing they could not open themselves.
	as *uuid.UUID
}

// mediaLinkOptions reads codna.mediaLink's options: expires as '30m' or '2h'
// (or a number of seconds), an hour when not given; as, a person's id, or a
// person as a script is given one ({ id }).
func mediaLinkOptions(options json.RawMessage) (linkOptions, error) {
	var o struct {
		Expires any `json:"expires"`
		As      any `json:"as"`
	}
	if len(bytes.TrimSpace(options)) > 0 {
		if err := json.Unmarshal(options, &o); err != nil {
			return linkOptions{}, domain.Invalid("its options are { expires, as }")
		}
	}
	var out linkOptions
	switch as := o.As.(type) {
	case nil:
	case string, map[string]any:
		ref, _ := as.(string)
		if m, ok := as.(map[string]any); ok {
			ref, _ = m["id"].(string)
		}
		id, err := uuid.Parse(ref)
		if err != nil {
			return linkOptions{}, domain.Invalid("as is a person, such as the event's actor")
		}
		out.as = &id
	default:
		return linkOptions{}, domain.Invalid("as is a person, such as the event's actor")
	}
	d, err := mediaLinkTime(o.Expires)
	if err != nil {
		return linkOptions{}, err
	}
	out.expires = d
	return out, nil
}

// mediaLinkTime is how long a link is asked to last.
func mediaLinkTime(expires any) (time.Duration, error) {
	d := mediaLinkDefault
	switch v := expires.(type) {
	case nil:
	case string:
		parsed, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return 0, domain.Invalid("expires is a time such as '30m' or '2h', and %q is not one", v)
		}
		d = parsed
	case float64:
		d = time.Duration(v * float64(time.Second))
	default:
		return 0, domain.Invalid("expires is a time such as '30m' or '2h'")
	}
	if d < mediaLinkMin || d > mediaLinkMax {
		return 0, domain.Invalid("a media link lasts at least %s and at most %s", "5 minutes", "6 hours")
	}
	return d.Truncate(time.Second), nil
}

// holdsALink says whether an action carries a working media link of this
// instance: one an API echoed into a request or an answer the script was
// given. Links are made only from codna.mediaLink's stand-ins, as a call is
// made; one passed on would go further than its recording was shared.
func holdsALink(publicURL string, action sandbox.Action) bool {
	if publicURL == "" {
		return false
	}
	raw, err := json.Marshal(action)
	if err != nil {
		return true
	}
	prefix := publicURL + connection.MediaPath
	escaped, _ := json.Marshal(prefix)
	return bytes.Contains(raw, []byte(prefix)) || bytes.Contains(raw, bytes.Trim(escaped, `"`)) ||
		// Written with escaped slashes (as PHP writes JSON), as the action's
		// own JSON then writes those backslashes.
		bytes.Contains(raw, []byte(strings.ReplaceAll(prefix, "/", `\\/`)))
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
