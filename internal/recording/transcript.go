package recording

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// What a recording's raw page says, at each point in its life. Every version
// carries the recording's provenance in its frontmatter, and `transcription`
// says where the transcript stands, for an agent reading the page.

// Values of the page's `transcription` field.
const (
	pagePending = "pending"
	// pagePartial: what was said so far is below, the rest is on its way.
	pagePartial = "partial"
	pageDone    = "done"
	pageFailed  = "failed"
	pageNone    = "none"
)

// paragraphSpan is how long one paragraph may run before the same speaker's
// next words start another, with their time: a long monologue still reads in
// pieces a reader can find their place in.
const paragraphSpan = 120.0

type page struct {
	content string
	meta    map[string]any
}

func baseMeta(r sqlcgen.Recording, transcription string) map[string]any {
	meta := map[string]any{
		"original_filename": r.Filename,
		"mime_type":         r.MimeType,
		"byte_size":         r.ByteSize,
		"source":            r.Source,
		"converter":         "transcription",
		"transcription":     transcription,
	}
	if r.Connection != nil {
		// Imported by an automation from this connection (docs/adr/0055).
		meta["connection"] = *r.Connection
	}
	if c := cutShortOf(r); c != nil {
		meta["cut_short"] = true
		if c.WholeBytes > 0 {
			meta["whole_byte_size"] = c.WholeBytes
		}
		if c.Length > 0 {
			meta["stated_length"] = Clock(c.Length)
		}
		if c.Sound != nil {
			meta["sound_until"] = Clock(*c.Sound)
		}
	}
	return meta
}

// withCutNote opens a page's content with the line that says its file is
// cut short, when it is.
func withCutNote(r sqlcgen.Recording, content string) string {
	c := cutShortOf(r)
	if c == nil {
		return content
	}
	return cutNote(c, r.ByteSize) + "\n\n" + content
}

// firstPage is what the page says when it is filed: that the transcript is on
// its way, or that there will be none.
func (s *Service) firstPage(r sqlcgen.Recording) page {
	if s.transcriber == nil {
		return page{
			content: withCutNote(r, "*This recording was not transcribed: this CoDNA has no transcription service. "+
				"The recording is kept with this page.*\n"),
			meta: baseMeta(r, pageNone),
		}
	}
	return page{
		content: withCutNote(r, "*This recording is being transcribed. The transcript will be the next version of this page.*\n"),
		meta:    baseMeta(r, pagePending),
	}
}

// meetingPage is what a meeting's page says while the call is on.
func (s *Service) meetingPage() page {
	meta := map[string]any{"source": SourceMeeting, "converter": "transcription", "transcription": pagePending}
	if s.transcriber == nil {
		meta["transcription"] = pageNone
		return page{
			content: "*This meeting is in progress. Once it is over, its recording is kept with this page.*\n",
			meta:    meta,
		}
	}
	return page{
		content: "*This meeting is in progress. Once it is over, its recording is kept with this page, " +
			"and the transcript, with who said what, follows as the page's next version.*\n",
		meta: meta,
	}
}

// meetingPlannedPage is what a planned meeting's page says until its call
// opens: when it is, in the time zone of whoever planned it, and when people
// can join. Its frontmatter has the time exactly, for an agent reading it.
func (s *Service) meetingPlannedPage(starts time.Time, opens *time.Time, zone *time.Location) page {
	p := s.meetingPage()
	if zone == nil {
		zone = time.UTC
	}
	line := fmt.Sprintf("This meeting is planned for %s (%s).", starts.In(zone).Format("Monday 2 January 2006, 15:04"), zone)
	if opens != nil {
		line += fmt.Sprintf(" Its call opens at %s, and anyone with its link can join from then.", opens.In(zone).Format("15:04"))
	}
	if s.transcriber == nil {
		line += " Once it is over, its recording is kept with this page."
	} else {
		line += " Once it is over, its recording is kept with this page, and the transcript, with who said what, " +
			"follows as the page's next version."
	}
	p.content = "*" + line + "*\n"
	p.meta["meeting_starts"] = starts.UTC().Format(time.RFC3339)
	return p
}

// meetingOverPage is what a meeting's page says once the call is over, while
// the meetings service puts its recording together: minutes, for a long one.
func (s *Service) meetingOverPage() page {
	p := s.meetingPage()
	if s.transcriber == nil {
		p.content = "*This meeting is over. Its recording is being put together, and will be kept with this page.*\n"
		return p
	}
	p.content = "*This meeting is over. Its recording is being put together, and will be kept with this page; " +
		"the transcript, with who said what, follows as the page's next version.*\n"
	return p
}

// meetingStagePage is what a meeting's page says while the call is on
// (status waiting or live), or once it is over and its recording is being
// put together: with the transcript of what was said so far below, when part
// of it has been transcribed already.
func (s *Service) meetingStagePage(ctx context.Context, row sqlcgen.Recording, status string) page {
	over := status != meet.StatusWaiting && status != meet.StatusLive
	p := s.meetingPage()
	if over {
		p = s.meetingOverPage()
	}
	sf := s.partsSoFar(ctx, row.ID)
	if sf.parts == 0 {
		return p
	}
	line := fmt.Sprintf("*This meeting is in progress. What was said up to %s is transcribed below; "+
		"the rest follows once the meeting is over.*", Clock(sf.until))
	if over {
		line = fmt.Sprintf("*This meeting is over. What was said up to %s is transcribed below; the rest is being "+
			"put together and transcribed, and the whole transcript follows as the page's next version.*", Clock(sf.until))
	}
	return soFarPage(p, line, sf)
}

// recordedPage is what a meeting's page says once its recording is kept and
// the rest of it is being transcribed: the parts transcribed already below.
func (s *Service) recordedPage(ctx context.Context, row sqlcgen.Recording) page {
	p := s.firstPage(row)
	if row.Source != SourceMeeting || s.transcriber == nil {
		return p
	}
	sf := s.partsSoFar(ctx, row.ID)
	if sf.parts == 0 {
		return p
	}
	return soFarPage(p, fmt.Sprintf("*What was said up to %s is transcribed below. The rest of the meeting is being "+
		"transcribed, and the whole transcript follows as the page's next version.*", Clock(sf.until)), sf)
}

// soFarPage puts what was said so far under a page's line, and says in its
// frontmatter how far it goes, for an agent reading the page.
func soFarPage(p page, line string, sf soFar) page {
	p.content = line + "\n\n" + Render(sf.result.Segments)
	p.meta["transcription"] = pagePartial
	p.meta["transcribed_until"] = Clock(sf.until)
	p.meta["speakers"] = sf.result.Speakers
	if sf.result.Language != "" {
		p.meta["language"] = sf.result.Language
	}
	if sf.result.Engine != "" {
		p.meta["engine"] = sf.result.Engine
	}
	return p
}

// meetingFailedPage says why a meeting's recording never arrived.
func meetingFailedPage(reason string) page {
	reason = strings.TrimRight(strings.TrimSpace(reason), ".")
	return page{
		content: fmt.Sprintf("*This meeting's recording did not reach CoDNA: %s.*\n", reason),
		meta: map[string]any{"source": SourceMeeting, "converter": "transcription",
			"transcription": pageFailed, "transcription_error": reason},
	}
}

// emptyMeetingPage is a meeting in which nothing was recorded, saying why:
// called off before it began, nobody joined, or nobody turned their
// microphone on.
func emptyMeetingPage(reason string) page {
	content := "*Nothing was recorded in this meeting: nobody in it turned their microphone on.*\n"
	switch {
	case strings.HasPrefix(reason, "it was called off"):
		content = "*This meeting was called off before it began.*\n"
	case strings.HasPrefix(reason, "nobody joined"):
		content = "*Nothing was recorded in this meeting: nobody joined it.*\n"
	}
	return page{
		content: content,
		meta:    map[string]any{"source": SourceMeeting, "converter": "transcription", "transcription": pageNone},
	}
}

// failedPage says why there is no transcript.
func failedPage(r sqlcgen.Recording, reason string) page {
	reason = strings.TrimRight(strings.TrimSpace(reason), ".")
	meta := baseMeta(r, pageFailed)
	meta["transcription_error"] = reason
	return page{
		content: withCutNote(r, fmt.Sprintf("*This recording could not be transcribed: %s. "+
			"The recording is kept with this page, and can be transcribed again.*\n", reason)),
		meta: meta,
	}
}

// transcriptPage is the transcript: a paragraph for each turn, opening with
// who spoke and when.
func transcriptPage(r sqlcgen.Recording, res transcribe.Result) page {
	meta := baseMeta(r, pageDone)
	meta["length"] = Clock(res.Duration)
	meta["length_seconds"] = int(math.Round(res.Duration))
	if res.Language != "" {
		meta["language"] = res.Language
	}
	if res.Engine != "" {
		meta["engine"] = res.Engine
	}
	speakers := res.Speakers
	if speakers == nil {
		speakers = []string{}
	}
	meta["speakers"] = speakers
	meta["kept_for_training"] = res.Retained
	if n := strings.TrimSpace(res.Notice); n != "" {
		meta["transcription_notice"] = n
	}
	return page{content: withCutNote(r, Render(res.Segments)), meta: meta}
}

// Render writes segments as paragraphs: one per turn, opening with the
// speaker in bold and the time it started, as `**Speaker 1** (0:05) …`.
// Consecutive segments by one speaker join, until paragraphSpan has passed.
func Render(segments []transcribe.Segment) string {
	var b strings.Builder
	var (
		open    bool
		speaker string
		start   float64
	)
	for _, seg := range segments {
		text := strings.Join(strings.Fields(seg.Text), " ")
		if text == "" {
			continue
		}
		who := strings.Join(strings.Fields(seg.Speaker), " ")
		if open && who == speaker && seg.Start-start < paragraphSpan {
			b.WriteByte(' ')
			b.WriteString(text)
			continue
		}
		if open {
			b.WriteString("\n\n")
		}
		open, speaker, start = true, who, seg.Start
		if who != "" {
			b.WriteString("**" + escapeLabel(who) + "** ")
		}
		b.WriteString("(" + Clock(seg.Start) + ") ")
		b.WriteString(text)
	}
	if !open {
		return "*The recording was transcribed, and no speech was found in it.*\n"
	}
	b.WriteByte('\n')
	return b.String()
}

// escapeLabel keeps a speaker's label from closing its own bold.
func escapeLabel(s string) string {
	return strings.ReplaceAll(s, "*", `\*`)
}

// Clock is a time in a recording as people write it: 0:05, 12:40, 1:02:34.
func Clock(seconds float64) string {
	if seconds < 0 || math.IsNaN(seconds) {
		seconds = 0
	}
	t := int(seconds)
	h, m, sec := t/3600, t/60%60, t%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}
