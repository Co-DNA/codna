package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// Parts: what has been said in a meeting so far, transcribed while the call
// goes on (docs/meetings.md). Someone asks, from the call or from the
// meeting's page, to put an AI tool to work on it without ending the call.
// The meetings service cuts its recording there and hands the part's tracks
// over; the worker, following the meeting, sends them to the transcription
// service as a job of their own, and the meeting's page shows the transcript
// so far. At the end only what no transcribed part holds is transcribed, and
// the parts' transcripts with it make the whole.

// Where a part stands, here.
const (
	partCutting      = "cutting"
	partQueued       = "queued"
	partTranscribing = "transcribing"
	partDone         = "done"
	partFailed       = "failed"
	partSkipped      = "skipped"
)

// partPatience is how long a part may take to transcribe before it is given
// up on: its tracks are then transcribed with the rest, at the end.
const partPatience = 30 * time.Minute

// Part is a part of a meeting, as its page shows it.
type Part struct {
	N       int
	Status  string
	AskedBy string
	// Until is where it ends on the meeting's clock, in seconds.
	Until float64
}

func partsView(rows []sqlcgen.MeetingPart) []Part {
	out := make([]Part, 0, len(rows))
	for _, p := range rows {
		if p.Status == partSkipped {
			continue
		}
		out = append(out, Part{N: int(p.N), Status: p.Status, AskedBy: p.AskedBy, Until: p.UntilS})
	}
	return out
}

// AskTranscript has what has been said so far in the meeting a page holds
// transcribed now, while the call goes on: whoever can read the page may, as
// they may join the call. The meetings service answers the part, new or one
// already on its way.
func (s *Service) AskTranscript(ctx context.Context, actor domain.Actor, docID uuid.UUID) (Part, error) {
	if err := person(actor); err != nil {
		return Part{}, err
	}
	row, m, err := s.meetingFor(ctx, docID)
	if err != nil {
		return Part{}, err
	}
	if s.meetings == nil {
		return Part{}, domain.Invalid("this CoDNA has no meetings service")
	}
	if s.transcriber == nil {
		return Part{}, domain.Invalid("this CoDNA has no transcription service")
	}
	if row.Status != StatusMeeting || (m.Status != meet.StatusWaiting && m.Status != meet.StatusLive) {
		return Part{}, domain.Conflict("this meeting has ended")
	}
	p, err := s.meetings.AskPart(ctx, m.ServiceID, meet.Person{ID: actor.ID.String(), Name: nameOf(actor)})
	if meet.IsStatus(err, http.StatusConflict) {
		var e *meet.Error
		_ = errors.As(err, &e)
		if e.Message != "" {
			return Part{}, domain.Conflict("%s", strings.TrimRight(e.Message, "."))
		}
		return Part{}, domain.Conflict("nothing is being recorded in this meeting")
	}
	if meet.IsStatus(err, http.StatusNotFound) {
		// A service that does not cut meetings into parts.
		return Part{}, domain.Invalid("this meetings service cannot transcribe a meeting before it ends")
	}
	if err != nil {
		return Part{}, refusal(err, "send what was said to be transcribed")
	}
	asked := p.AskedBy
	if asked == "" {
		asked = nameOf(actor)
	}
	if err := s.store.NoteMeetingPart(ctx, sqlcgen.NoteMeetingPartParams{
		RecordingID: row.ID, N: int32(p.N), Status: partCutting, AskedBy: asked, Attempt: domain.NewID(),
	}); err != nil {
		return Part{}, fmt.Errorf("record the part: %w", err)
	}
	s.log.Info("what was said so far asked for", "recording_id", row.ID, "part", p.N)
	s.wakeMeeting(ctx, row.ID)
	return Part{N: p.N, Status: partCutting, AskedBy: asked}, nil
}

/* -------------------------------------------------------------- worker -- */

// followParts takes each part the service has cut as far as it goes now:
// sent to be transcribed, asked after, its transcript kept and the page
// written. It says whether a part is on its way, so the meeting is asked
// after again soon.
func (s *Service) followParts(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting, got meet.Meeting) (bool, error) {
	have, err := s.store.MeetingParts(ctx, row.ID)
	if err != nil {
		return false, fmt.Errorf("list parts: %w", err)
	}
	if len(got.Parts) == 0 && len(have) == 0 {
		return false, nil
	}
	known := map[int32]sqlcgen.MeetingPart{}
	for _, p := range have {
		known[p.N] = p
	}
	byN := map[int32]meet.Part{}
	for _, p := range got.Parts {
		byN[int32(p.N)] = p
		status := partCutting
		switch p.Status {
		case meet.PartReady:
			status = partQueued
		case meet.PartFailed:
			status = partFailed
		}
		if cur, ok := known[int32(p.N)]; ok && cur.Status != partCutting {
			continue
		}
		if err := s.store.NoteMeetingPart(ctx, sqlcgen.NoteMeetingPartParams{
			RecordingID: row.ID, N: int32(p.N), Status: status, AskedBy: p.AskedBy, UntilS: p.Until, Attempt: domain.NewID(),
		}); err != nil {
			return false, fmt.Errorf("record a part: %w", err)
		}
	}
	if have, err = s.store.MeetingParts(ctx, row.ID); err != nil {
		return false, fmt.Errorf("list parts: %w", err)
	}
	busy, done := false, false
	for _, p := range have {
		switch p.Status {
		case partCutting:
			busy = true
		case partQueued:
			if err := s.submitPart(ctx, row, m, p, byN[p.N]); err != nil {
				return false, err
			}
			busy = true
		case partTranscribing:
			finished, err := s.checkPart(ctx, row, p)
			if err != nil {
				return false, err
			}
			done = done || finished
			busy = busy || !finished
		}
	}
	if done {
		if err := s.write(ctx, actor, row, s.meetingStagePage(ctx, row, m.Status), "Transcribed so far"); err != nil {
			return false, err
		}
	}
	return busy, nil
}

// setPart records where a part stands.
func (s *Service) setPart(ctx context.Context, p sqlcgen.MeetingPart) error {
	if err := s.store.SetMeetingPart(ctx, sqlcgen.SetMeetingPartParams{
		RecordingID: p.RecordingID, N: p.N, Status: p.Status, JobID: p.JobID, SubmittedAt: p.SubmittedAt,
		Result: p.Result, Error: p.Error, Failures: p.Failures,
	}); err != nil {
		return fmt.Errorf("record a part: %w", err)
	}
	return nil
}

// partTrouble is a part that could not be sent or asked after: tried again
// on the meeting's next look while it may pass, and given up on otherwise,
// its tracks left for the transcript at the end.
func (s *Service) partTrouble(ctx context.Context, p sqlcgen.MeetingPart, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	temporary := meet.IsTemporary(err) || transcribe.IsTemporary(err)
	p.Failures++
	if temporary && p.Failures < s.maxFailures {
		s.log.Warn("a meeting's part could not be transcribed yet; trying again", "recording_id", p.RecordingID,
			"part", p.N, "error", err, "failures", p.Failures)
		return s.setPart(ctx, p)
	}
	s.log.Warn("a meeting's part was not transcribed; the transcript at the end holds it", "recording_id", p.RecordingID,
		"part", p.N, "error", err)
	p.Status, p.Error = partFailed, err.Error()
	return s.setPart(ctx, p)
}

// submitPart sends a part's tracks to the transcription service as one job,
// each under its speaker's name, streamed from the meetings service.
func (s *Service) submitPart(ctx context.Context, row sqlcgen.Recording, m sqlcgen.Meeting, p sqlcgen.MeetingPart, part meet.Part) error {
	if s.transcriber == nil {
		p.Status, p.Error = partSkipped, "no transcription service"
		return s.setPart(ctx, p)
	}
	if len(part.Tracks) == 0 {
		// Nobody spoke in it: nothing to send, and nothing to add.
		empty, _ := json.Marshal(transcribe.Result{Speakers: []string{}, Segments: []transcribe.Segment{}, Duration: p.UntilS})
		p.Status, p.Result = partDone, empty
		return s.setPart(ctx, p)
	}
	if len(part.Tracks) > transcribe.MaxTracks {
		p.Status, p.Error = partFailed, "more tracks than one job takes"
		return s.setPart(ctx, p)
	}
	policy, err := s.readPolicy(ctx, true)
	if err != nil {
		return s.partTrouble(ctx, p, err)
	}
	if !policy.Tracks {
		p.Status, p.Error = partFailed, "the transcription service takes no tracks"
		return s.setPart(ctx, p)
	}
	tracks := make([]transcribe.Track, 0, len(part.Tracks))
	var opened []io.Closer
	defer func() {
		for _, c := range opened {
			_ = c.Close()
		}
	}()
	base := strings.TrimSuffix(row.Filename, fileExt(row.Filename))
	for i, t := range part.Tracks {
		dl, err := s.meetings.File(ctx, m.ServiceID, t.Path)
		if err != nil {
			return s.partTrouble(ctx, p, err)
		}
		opened = append(opened, dl.Body)
		size := dl.Size
		if size < 0 {
			size = t.Bytes
		}
		mime := t.ContentType
		if mime == "" {
			mime = dl.ContentType
		}
		tracks = append(tracks, transcribe.Track{
			Speaker: speakerName(t.Speaker, i), Offset: max(t.Offset, 0),
			Filename: fmt.Sprintf("%s-p%d-t%d%s", base, p.N, i+1, fileExt(t.Path)), MIMEType: mime, Size: size, Body: dl.Body,
		})
	}
	job, err := s.transcriber.SubmitTracks(ctx, transcribe.TrackSubmission{
		Key: p.Attempt.String(), Filename: fmt.Sprintf("%s-part-%d", base, p.N), Tracks: tracks,
	})
	if err != nil {
		return s.partTrouble(ctx, p, err)
	}
	now := time.Now()
	p.Status, p.JobID, p.SubmittedAt, p.Failures = partTranscribing, &job.ID, &now, 0
	s.log.Info("a meeting's part sent for transcription", "recording_id", row.ID, "part", p.N, "job_id", job.ID,
		"tracks", len(tracks))
	return s.setPart(ctx, p)
}

// checkPart asks how a part's job stands, and keeps its transcript when it
// is done. It says whether the part is through, one way or another.
func (s *Service) checkPart(ctx context.Context, row sqlcgen.Recording, p sqlcgen.MeetingPart) (bool, error) {
	if p.JobID == nil {
		p.Status = partQueued
		return false, s.setPart(ctx, p)
	}
	job, err := s.transcriber.Job(ctx, *p.JobID)
	if transcribe.IsStatus(err, http.StatusNotFound) {
		// Lost: sent again under the same key, it is the same attempt.
		p.Status, p.JobID = partQueued, nil
		return false, s.setPart(ctx, p)
	}
	if err != nil {
		return false, s.partTrouble(ctx, p, err)
	}
	switch job.Status {
	case transcribe.StatusDone:
		if job.Result == nil {
			p.Status, p.Error = partFailed, "the transcription service finished without a transcript"
			return true, s.setPart(ctx, p)
		}
		result, err := json.Marshal(job.Result)
		if err != nil {
			return false, err
		}
		p.Status, p.Result = partDone, result
		if err := s.setPart(ctx, p); err != nil {
			return false, err
		}
		s.log.Info("a meeting's part transcribed", "recording_id", row.ID, "part", p.N,
			"segments", len(job.Result.Segments), "retained", job.Result.Retained)
		s.release(ctx, *p.JobID)
		return true, nil
	case transcribe.StatusFailed:
		p.Status, p.Error = partFailed, job.Error
		return true, s.setPart(ctx, p)
	}
	if p.SubmittedAt != nil && time.Since(*p.SubmittedAt) > partPatience {
		p.Status, p.Error = partFailed, "the transcription service took too long"
		s.release(ctx, *p.JobID)
		return true, s.setPart(ctx, p)
	}
	return false, nil
}

// partsInFlight says whether a part is being transcribed, and sets aside
// those not sent yet: a meeting that is over is transcribed without them.
func (s *Service) partsInFlight(ctx context.Context, row sqlcgen.Recording) (bool, error) {
	if err := s.store.SkipMeetingParts(ctx, sqlcgen.SkipMeetingPartsParams{RecordingID: row.ID}); err != nil {
		return false, fmt.Errorf("set parts aside: %w", err)
	}
	parts, err := s.store.MeetingParts(ctx, row.ID)
	if err != nil {
		return false, fmt.Errorf("list parts: %w", err)
	}
	for _, p := range parts {
		if p.Status == partTranscribing {
			return true, nil
		}
	}
	return false, nil
}

// doneParts is the numbers of a meeting's transcribed parts.
func (s *Service) doneParts(ctx context.Context, id uuid.UUID) (map[int]bool, error) {
	parts, err := s.store.MeetingParts(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list parts: %w", err)
	}
	done := map[int]bool{}
	for _, p := range parts {
		if p.Status == partDone {
			done[int(p.N)] = true
		}
	}
	return done, nil
}

// skipAllParts sets every part aside: the meeting is transcribed whole.
func (s *Service) skipAllParts(ctx context.Context, id uuid.UUID) error {
	return s.store.SkipMeetingParts(ctx, sqlcgen.SkipMeetingPartsParams{RecordingID: id, AllParts: true})
}

/* ------------------------------------------------------------ the text -- */

// soFar is what a meeting's transcribed parts say together.
type soFar struct {
	result transcribe.Result
	// until is where the last of them ends, on the meeting's clock.
	until float64
	parts int
}

// partsSoFar is the transcript of a meeting's transcribed parts, in order.
func (s *Service) partsSoFar(ctx context.Context, id uuid.UUID) soFar {
	parts, err := s.store.MeetingParts(ctx, id)
	if err != nil {
		s.log.Warn("could not list a meeting's parts", "recording_id", id, "error", err)
		return soFar{}
	}
	var sf soFar
	var results []transcribe.Result
	for _, p := range parts {
		if p.Status != partDone || p.Result == nil {
			continue
		}
		var r transcribe.Result
		if err := json.Unmarshal(p.Result, &r); err != nil {
			continue
		}
		results = append(results, r)
		sf.until = max(sf.until, p.UntilS)
		sf.parts++
	}
	sf.result = joinResults(results...)
	return sf
}

// joinResults puts transcripts of a meeting's parts together: their words in
// the order they were said, every speaker once, kept for training if any was.
func joinResults(results ...transcribe.Result) transcribe.Result {
	out := transcribe.Result{Speakers: []string{}, Segments: []transcribe.Segment{}}
	seen := map[string]bool{}
	for _, r := range results {
		out.Segments = append(out.Segments, r.Segments...)
		for _, sp := range r.Speakers {
			if !seen[sp] {
				seen[sp] = true
				out.Speakers = append(out.Speakers, sp)
			}
		}
		out.Duration = max(out.Duration, r.Duration)
		out.Retained = out.Retained || r.Retained
		if out.Language == "" {
			out.Language = r.Language
		}
		if r.Engine != "" {
			out.Engine = r.Engine
		}
		if out.Notice == "" {
			out.Notice = r.Notice
		}
	}
	sort.SliceStable(out.Segments, func(i, j int) bool { return out.Segments[i].Start < out.Segments[j].Start })
	return out
}
