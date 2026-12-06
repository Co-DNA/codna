package speech

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Co-DNA/codna/internal/markdown"
)

// PieceCharacters is the most characters a piece holds, under the service's
// own limit: a minute or so of speech, which the service answers in a few
// seconds.
const PieceCharacters = 1200

// FirstPieceCharacters is the most the first piece holds, so the voice starts
// soon after someone presses Listen.
const FirstPieceCharacters = 400

// PageText is what reading a page aloud says: its title, then its words. A
// body that opens with its own title as a heading does not say it twice.
func PageText(title, content string) string {
	title = strings.Join(strings.Fields(title), " ")
	body := markdown.SpeechText(content)
	if title == "" {
		return body
	}
	first, rest, _ := strings.Cut(body, "\n\n")
	if sameWords(first, title) {
		body = rest
	}
	said := title
	if r, _ := utf8.DecodeLastRuneInString(said); !strings.ContainsRune(".!?:;…", r) {
		said += "."
	}
	if body == "" {
		return said
	}
	return said + "\n\n" + body
}

// AnswerText is what reading a chat answer aloud says.
func AnswerText(content string) string { return markdown.SpeechText(content) }

func sameWords(a, b string) bool {
	trim := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), ".!?:;…") }
	return strings.EqualFold(trim(a), trim(b))
}

// Language is the BCP 47 hint sent with a text: "ka" when most of the
// letters near its start are Georgian, as the web reads a page's language
// (web/src/lib/lang.ts), and "" to let the service work it out otherwise.
func Language(text string) string {
	letters, georgian, n := 0, 0, 0
	for _, r := range text {
		if n++; n > 2000 {
			break
		}
		if !unicode.IsLetter(r) {
			continue
		}
		letters++
		if r >= 'ა' && r <= 'ჿ' {
			georgian++
		}
	}
	if letters > 0 && georgian*2 > letters {
		return "ka"
	}
	return ""
}

// Pieces splits text into what is sent to the service one request at a
// time: at paragraphs first, then at sentences, then at words, each piece at
// most PieceCharacters and never above max, and short ones run together. The
// first piece is shorter, so playing starts sooner. Georgian ends its
// sentences with the same marks as English.
func Pieces(text string, max int) []string {
	limit := PieceCharacters
	if max > 0 && max < limit {
		limit = max
	}
	if limit < 1 {
		limit = 1
	}
	var units []unit
	for i, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		join := "\n\n"
		if i == 0 || len(units) == 0 {
			join = ""
		}
		for j, s := range sentences(para, limit) {
			if j > 0 {
				join = s.join
			}
			units = append(units, unit{text: s.text, join: join})
		}
	}

	var pieces []string
	var cur strings.Builder
	curLen := 0
	for _, u := range units {
		target := limit
		if len(pieces) == 0 {
			target = min(limit, FirstPieceCharacters)
		}
		n := utf8.RuneCountInString(u.text)
		joinLen := utf8.RuneCountInString(u.join)
		if curLen > 0 && curLen+joinLen+n > target {
			pieces = append(pieces, cur.String())
			cur.Reset()
			curLen = 0
		}
		if curLen > 0 {
			cur.WriteString(u.join)
			curLen += joinLen
		}
		cur.WriteString(u.text)
		curLen += n
	}
	if curLen > 0 {
		pieces = append(pieces, cur.String())
	}
	return pieces
}

// unit is a stretch of text no piece splits, and what joins it to the one
// before when they share a piece.
type unit struct {
	text, join string
}

// sentences splits a paragraph at the ends of its sentences and its lines,
// and a sentence longer than limit at its words, or anywhere when it has
// none.
func sentences(para string, limit int) []unit {
	var out []unit
	join := ""
	start := 0
	runes := []rune(para)
	flush := func(end int, next string) {
		if s := strings.TrimSpace(string(runes[start:end])); s != "" {
			for i, w := range words(s, limit) {
				j := join
				if i > 0 {
					j = " "
				}
				out = append(out, unit{text: w, join: j})
			}
			join = next
		}
		start = end
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\n' {
			flush(i, "\n")
			continue
		}
		if !strings.ContainsRune(".!?…;", r) {
			continue
		}
		// Past the marks and closing quotes that end it, a sentence ends
		// where a space starts.
		j := i + 1
		for j < len(runes) && strings.ContainsRune(".!?…;)]\"'”’»", runes[j]) {
			j++
		}
		if j < len(runes) && unicode.IsSpace(runes[j]) {
			if runes[j] == '\n' {
				flush(j, "\n")
			} else {
				flush(j, " ")
			}
			i = j - 1
		}
	}
	flush(len(runes), "")
	if len(out) > 0 {
		out[0].join = ""
	}
	return out
}

// words splits text longer than limit at its spaces, or at limit when a run
// of it has no space.
func words(s string, limit int) []string {
	var out []string
	runes := []rune(s)
	for len(runes) > limit {
		cut := -1
		for i := limit; i > limit/2; i-- {
			if unicode.IsSpace(runes[i]) {
				cut = i
				break
			}
		}
		if cut < 0 {
			out = append(out, string(runes[:limit]))
			runes = runes[limit:]
			continue
		}
		out = append(out, strings.TrimSpace(string(runes[:cut])))
		runes = []rune(strings.TrimSpace(string(runes[cut:])))
	}
	if len(runes) > 0 {
		out = append(out, string(runes))
	}
	return out
}
