package recording

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// The worker takes a recording one step at a time: put its pieces together,
// file its page, send it to the service, ask how it stands. Between steps the
// recording is held by nobody, so a meeting that takes an hour to transcribe
// keeps no worker waiting on it, and a worker that dies mid-step leaves the
// step to be taken again once its lease runs out. Every step can be: the
// recording records what each one did, and a submission carries an
// idempotency key the service answers again with the same job.

// Run takes recordings until the context ends. Safe on every replica, as the
// import worker is.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.poll)
	defer ticker.Stop()
	s.log.Info("recording worker started", "worker_id", s.workerID, "transcribes", s.transcriber != nil)
	for {
		for {
			worked, err := s.RunOnce(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Error("recording worker", "error", err)
			}
			if !worked || err != nil || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			s.log.Info("recording worker stopped")
			return nil
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// RunOnce takes one step of one recording, reporting whether there was one
// due. Exported so tests can drive the worker without waiting on timers.
func (s *Service) RunOnce(ctx context.Context) (bool, error) {
	s.tidy(ctx)
	row, err := s.store.ClaimRecording(ctx, sqlcgen.ClaimRecordingParams{
		WorkerID: &s.workerID, LeaseSeconds: int32(s.lease / time.Second),
	})
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim recording: %w", err)
	}
	stepCtx, stop := context.WithCancel(ctx)
	held := make(chan struct{})
	go func() {
		defer close(held)
		s.hold(stepCtx, row.ID)
	}()
	err = s.step(stepCtx, row)
	stop()
	<-held
	if err != nil && ctx.Err() == nil {
		// The step left the recording as it was; its lease runs out and the
		// step is taken again.
		s.log.Error("recording step failed", "recording_id", row.ID, "error", err)
	}
	return true, nil
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// hold renews the lease while a step runs: putting together, or sending, a
// recording of gigabytes takes longer than a lease.
func (s *Service) hold(ctx context.Context, id uuid.UUID) {
	t := time.NewTicker(s.renewEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := s.store.RenewRecording(ctx, sqlcgen.RenewRecordingParams{
				ID: id, WorkerID: &s.workerID, LeaseSeconds: int32(s.lease / time.Second),
			}); err != nil && ctx.Err() == nil {
				s.log.Warn("could not renew a recording's lease", "recording_id", id, "error", err)
			}
		}
	}
}

// step takes a recording as far as it can go now.
func (s *Service) step(ctx context.Context, row sqlcgen.Recording) error {
	user, err := s.store.GetUser(ctx, row.UserID)
	if err != nil {
		return fmt.Errorf("load the recording's owner: %w", err)
	}
	actor := domain.Actor{ID: user.ID, Email: user.Email, Name: user.Name}

	if row.Status == StatusMeeting {
		return s.followMeeting(ctx, actor, row)
	}
	if row.IngestionID == nil {
		id, cut, err := s.assemble(ctx, actor, row)
		if err != nil {
			return err
		}
		if err := s.store.SetRecordingOriginal(ctx, sqlcgen.SetRecordingOriginalParams{
			ID: row.ID, WorkerID: &s.workerID, IngestionID: &id, CutShort: cut,
		}); err != nil {
			return fmt.Errorf("record the original: %w", err)
		}
		row.IngestionID, row.CutShort = &id, cut
	}
	ing, err := s.store.GetIngestion(ctx, *row.IngestionID)
	if err != nil {
		return fmt.Errorf("load the original: %w", err)
	}
	row.ByteSize = ing.ByteSize

	if row.DocumentID == nil {
		p := s.firstPage(row)
		filed, err := s.ingest.FileOriginal(ctx, actor, *row.IngestionID, row.Title, p.content, p.meta)
		if err != nil {
			return fmt.Errorf("file the page: %w", err)
		}
		if err := s.store.SetRecordingDocument(ctx, sqlcgen.SetRecordingDocumentParams{
			ID: row.ID, WorkerID: &s.workerID, DocumentID: &filed.Document.ID,
		}); err != nil {
			return fmt.Errorf("record the page: %w", err)
		}
		row.DocumentID = &filed.Document.ID
		s.log.Info("recording filed", "recording_id", row.ID, "address", filed.Address.String(), "bytes", row.ByteSize)
	}
	if row.ReceivedAt != nil {
		if err := s.dropPieces(ctx, row.ID); err != nil {
			s.log.Warn("could not drop a recording's pieces", "recording_id", row.ID, "error", err)
		}
	}

	if s.transcriber == nil {
		if err := s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{
			ID: *row.IngestionID, DocumentID: row.DocumentID,
		}); err != nil {
			return fmt.Errorf("finish ingestion: %w", err)
		}
		return s.leave(ctx, row, StatusUntranscribed, nil, nil, "", 0, time.Now())
	}
	if row.JobID == nil {
		return s.submit(ctx, actor, row, ing)
	}
	return s.check(ctx, actor, row)
}

// assemble puts a recording's pieces together into its original, read one
// piece at a time, and says what is known of it if it is a file cut short.
func (s *Service) assemble(ctx context.Context, actor domain.Actor, row sqlcgen.Recording) (uuid.UUID, []byte, error) {
	pieces, err := s.store.RecordingPieces(ctx, row.ID)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("list pieces: %w", err)
	}
	for i, p := range pieces {
		if int(p.N) != i {
			return uuid.Nil, nil, fmt.Errorf("piece %d is missing", i)
		}
	}
	if len(pieces) == 0 || len(pieces) != int(row.Pieces) {
		return uuid.Nil, nil, fmt.Errorf("%d of %d pieces are here", len(pieces), row.Pieces)
	}
	r := &pieceReader{ctx: ctx, s: s, pieces: pieces}
	defer r.close()
	watch := &cutWatch{}
	id, n, err := s.ingest.KeepStream(ctx, actor, row.Filename, row.MimeType, io.TeeReader(r, watch))
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("keep the recording: %w", err)
	}
	if n != row.ByteSize {
		s.log.Warn("a recording came to other than its pieces", "recording_id", row.ID, "bytes", n, "pieces_bytes", row.ByteSize)
	}
	row.ByteSize = n
	return id, s.cutShort(row, watch.result(n)), nil
}

// pieceReader reads pieces one after another, opening each only when the one
// before it is done.
type pieceReader struct {
	ctx    context.Context
	s      *Service
	pieces []sqlcgen.RecordingPiece
	cur    io.ReadCloser
}

func (p *pieceReader) Read(b []byte) (int, error) {
	for {
		if p.cur == nil {
			if len(p.pieces) == 0 {
				return 0, io.EOF
			}
			rc, err := p.s.blobs.Get(p.ctx, p.pieces[0].StorageKey)
			if err != nil {
				return 0, fmt.Errorf("open piece %d: %w", p.pieces[0].N, err)
			}
			p.cur, p.pieces = rc, p.pieces[1:]
		}
		n, err := p.cur.Read(b)
		if errors.Is(err, io.EOF) {
			p.close()
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (p *pieceReader) close() {
	if p.cur != nil {
		_ = p.cur.Close()
		p.cur = nil
	}
}

func (s *Service) dropPieces(ctx context.Context, id uuid.UUID) error {
	pieces, err := s.store.RecordingPieces(ctx, id)
	if err != nil {
		return err
	}
	for _, p := range pieces {
		if err := s.blobs.Delete(context.WithoutCancel(ctx), p.StorageKey); err != nil {
			return err
		}
	}
	return s.store.DeleteRecordingPieces(ctx, id)
}

// submit sends the recording to the service: a meeting as its tracks, one per
// person, when the service takes them, and anything else as it was kept.
func (s *Service) submit(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, ing sqlcgen.Ingestion) error {
	if row.Source == SourceMeeting {
		tracks, err := s.store.RecordingTracks(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("list tracks: %w", err)
		}
		if len(tracks) > 0 {
			p, err := s.readPolicy(ctx, true)
			if err != nil {
				return s.trouble(ctx, actor, row, err)
			}
			if p.Tracks {
				return s.submitTracks(ctx, actor, row, ing, tracks)
			}
		}
	}
	if row.Source == SourceMeeting {
		// The mix holds the whole meeting: parts transcribed while the call
		// was on are not needed for the transcript.
		if err := s.skipAllParts(ctx, row.ID); err != nil {
			return fmt.Errorf("set parts aside: %w", err)
		}
	}
	if ing.StorageKey == nil {
		return s.fail(ctx, actor, row, "the recording is not stored")
	}
	body, err := s.blobs.Get(ctx, *ing.StorageKey)
	if err != nil {
		return s.fail(ctx, actor, row, "the recording is not stored")
	}
	defer body.Close()
	key := uuid.Nil
	if row.Attempt != nil {
		key = *row.Attempt
	}
	job, err := s.transcriber.Submit(ctx, transcribe.Submission{
		Key: key.String(), Filename: ing.Filename, MIMEType: ing.MimeType, Size: ing.ByteSize, Body: body,
	})
	if err != nil {
		return s.trouble(ctx, actor, row, err)
	}
	s.log.Info("recording sent for transcription", "recording_id", row.ID, "job_id", job.ID, "bytes", ing.ByteSize)
	return s.leave(ctx, row, StatusTranscribing, &job.ID, progressOf(job), "", 0, time.Now().Add(s.poll))
}

// submitTracks sends a meeting's tracks as one job, each under its speaker's
// name, so the transcript says who said what. Tracks that went missing leave
// the mix to be sent instead.
func (s *Service) submitTracks(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, ing sqlcgen.Ingestion, tracks []sqlcgen.RecordingTrack) error {
	list := make([]transcribe.Track, 0, len(tracks))
	var opened []io.Closer
	defer func() {
		for _, c := range opened {
			_ = c.Close()
		}
	}()
	var total int64
	for _, t := range tracks {
		body, err := s.blobs.Get(ctx, t.StorageKey)
		if err != nil {
			s.log.Warn("a meeting's track is not stored; sending its mix", "recording_id", row.ID, "track", t.N, "error", err)
			if err := s.dropTracks(ctx, row.ID); err != nil {
				return fmt.Errorf("drop tracks: %w", err)
			}
			return s.submit(ctx, actor, row, ing)
		}
		opened = append(opened, body)
		list = append(list, transcribe.Track{Speaker: t.Speaker, Offset: t.OffsetSeconds, Filename: t.Filename,
			MIMEType: t.MimeType, Size: t.ByteSize, Body: body})
		total += t.ByteSize
	}
	key := uuid.Nil
	if row.Attempt != nil {
		key = *row.Attempt
	}
	job, err := s.transcriber.SubmitTracks(ctx, transcribe.TrackSubmission{
		Key: key.String(), Filename: ing.Filename, Tracks: list,
	})
	if err != nil {
		return s.trouble(ctx, actor, row, err)
	}
	s.log.Info("meeting sent for transcription", "recording_id", row.ID, "job_id", job.ID,
		"tracks", len(list), "bytes", total)
	return s.leave(ctx, row, StatusTranscribing, &job.ID, progressOf(job), "", 0, time.Now().Add(s.poll))
}

// check asks the service how the recording's job stands, and files the
// transcript when it is done.
func (s *Service) check(ctx context.Context, actor domain.Actor, row sqlcgen.Recording) error {
	job, err := s.transcriber.Job(ctx, *row.JobID)
	if transcribe.IsStatus(err, http.StatusNotFound) {
		// The service lost it. Sent again under the same key, it is the same
		// attempt: a service that still has it answers with it.
		s.log.Warn("transcription job lost; sending again", "recording_id", row.ID, "job_id", *row.JobID)
		return s.leave(ctx, row, StatusQueued, nil, nil, "", 0, time.Now())
	}
	if err != nil {
		return s.trouble(ctx, actor, row, err)
	}

	switch job.Status {
	case transcribe.StatusDone:
		if job.Result == nil {
			return s.fail(ctx, actor, row, "the transcription service finished without a transcript")
		}
		res := *job.Result
		if row.Source == SourceMeeting {
			// A meeting partly transcribed while the call was on: this job
			// held the rest, and the parts' transcripts go with it.
			if sf := s.partsSoFar(ctx, row.ID); sf.parts > 0 {
				res = joinResults(sf.result, res)
			}
		}
		if err := s.transcribed(ctx, actor, row, res, "Transcribed by "+orService(res.Engine)); err != nil {
			return err
		}
		s.release(ctx, *row.JobID)
		return nil

	case transcribe.StatusFailed:
		reason := job.Error
		if reason == "" {
			reason = "the transcription service gave no reason"
		}
		return s.fail(ctx, actor, row, reason)

	default:
		if row.SubmittedAt != nil && time.Since(*row.SubmittedAt) > s.maxWait {
			return s.fail(ctx, actor, row, fmt.Sprintf("the transcription service did not finish within %d hours", int(s.maxWait.Hours())))
		}
		return s.leave(ctx, row, StatusTranscribing, row.JobID, progressOf(job), "", 0, time.Now().Add(s.pollAfter(row)))
	}
}

// transcribed files a recording's transcript as its page's next version, and
// finishes it.
func (s *Service) transcribed(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, res transcribe.Result, summary string) error {
	// A speaker whose voice whoever added the recording has named before
	// carries that name from the transcript's first version (voices.go).
	res, voiceprints, recognised := s.recognise(ctx, row, res)
	s.keepVoiceprints(ctx, row, voiceprints)
	p := transcriptPage(row, res)
	if len(recognised) > 0 {
		p.meta[metaRecognised] = recognised
	}
	if err := s.write(ctx, actor, row, p, summary); err != nil {
		return err
	}
	if err := s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{
		ID: *row.IngestionID, DocumentID: row.DocumentID,
	}); err != nil {
		return fmt.Errorf("finish ingestion: %w", err)
	}
	if err := s.leave(ctx, row, StatusDone, row.JobID, nil, "", 0, time.Now()); err != nil {
		return err
	}
	if row.Source == SourceMeeting {
		// The tracks were for the transcript; the mix stays as the original.
		if err := s.dropTracks(ctx, row.ID); err != nil {
			s.log.Warn("could not drop a meeting's tracks", "recording_id", row.ID, "error", err)
		}
	}
	s.log.Info("recording transcribed", "recording_id", row.ID, "engine", res.Engine,
		"language", res.Language, "seconds", int(res.Duration),
		"segments", len(res.Segments), "retained", res.Retained)
	return nil
}

// pollAfter asks often while a transcript may be close, and less once it
// has been a while: a long meeting takes as long as it takes.
func (s *Service) pollAfter(row sqlcgen.Recording) time.Duration {
	if row.SubmittedAt == nil {
		return s.poll
	}
	switch age := time.Since(*row.SubmittedAt); {
	case age < time.Minute:
		return s.poll
	case age < 10*time.Minute:
		return 3 * s.poll
	}
	return 6 * s.poll
}

// trouble handles a call to the service that did not work. One that may pass
// is tried again later, backing off for about an hour; anything else is the
// service's answer about this recording, and ends it.
func (s *Service) trouble(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if transcribe.IsStatus(err, http.StatusUnauthorized) || transcribe.IsStatus(err, http.StatusForbidden) {
		return s.fail(ctx, actor, row, "the transcription service refused this CoDNA's token. "+
			"Whoever runs this CoDNA needs to check CODNA_TRANSCRIBE_TOKEN")
	}
	if !transcribe.IsTemporary(err) {
		var e *transcribe.Error
		if errors.As(err, &e) && e.Message != "" {
			return s.fail(ctx, actor, row, e.Message)
		}
		return s.fail(ctx, actor, row, fmt.Sprintf("the transcription service would not take it (%v)", err))
	}
	failures := row.Failures + 1
	if failures > s.maxFailures {
		return s.fail(ctx, actor, row, "the transcription service could not be reached for an hour")
	}
	var e *transcribe.Error
	var retryAfter time.Duration
	if errors.As(err, &e) {
		retryAfter = e.RetryAfter
	}
	wait := s.waitAfter(failures, retryAfter)
	s.log.Warn("transcription service trouble; trying again later", "recording_id", row.ID,
		"error", err, "failures", failures, "wait", wait)
	status := row.Status
	if status != StatusTranscribing {
		status = StatusQueued
	}
	return s.leave(ctx, row, status, row.JobID, row.Progress, "", failures, time.Now().Add(wait))
}

// waitAfter is how long to leave a service alone after failures in a row:
// from the first backoff, doubling to ten minutes, or longer when the service
// asks, up to an hour a time.
func (s *Service) waitAfter(failures int32, retryAfter time.Duration) time.Duration {
	wait := s.backoff << min(failures-1, 16)
	if wait > 10*time.Minute {
		wait = 10 * time.Minute
	}
	if retryAfter > wait {
		wait = min(retryAfter, time.Hour)
	}
	return wait
}

// fail ends a recording without a transcript: its page gains a version that
// says why, and whoever made it can ask for it to be transcribed again.
func (s *Service) fail(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, reason string) error {
	if row.DocumentID != nil {
		if err := s.write(ctx, actor, row, failedPage(row, reason), "Not transcribed"); err != nil {
			return err
		}
	}
	if row.IngestionID != nil {
		if err := s.store.MarkIngestionFailed(ctx, sqlcgen.MarkIngestionFailedParams{
			ID: *row.IngestionID, Error: &reason,
		}); err != nil {
			return fmt.Errorf("record the failure: %w", err)
		}
	}
	if err := s.leave(ctx, row, StatusFailed, row.JobID, nil, reason, 0, time.Now()); err != nil {
		return err
	}
	s.log.Warn("recording not transcribed", "recording_id", row.ID, "reason", reason)
	if row.JobID != nil {
		s.release(ctx, *row.JobID)
	}
	return nil
}

// write files a version of the recording's page. A page deleted meanwhile is
// left deleted; one that already says this is left as it is, since a step
// taken twice must not add a second version.
func (s *Service) write(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, p page, summary string) error {
	doc, err := s.store.GetDocument(ctx, *row.DocumentID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the page: %w", err)
	}
	if doc.DeletedAt != nil || doc.Content == p.content {
		return nil
	}
	if row.Source == SourceMeeting {
		for k, v := range s.meetingMeta(ctx, row.ID) {
			p.meta[k] = v
		}
	}
	_, err = s.ingest.ConvertedLater(ctx, actor, doc.ID, *row.IngestionID, "", p.content, p.meta, summary)
	if errors.Is(err, domain.ErrNotFound) || store.IsNotFound(err) {
		return nil
	}
	return err
}

// leave records where a step left the recording and lets go of it.
func (s *Service) leave(ctx context.Context, row sqlcgen.Recording, status string, jobID *string, progress *float32, reason string, failures int32, next time.Time) error {
	var errText *string
	if reason != "" {
		errText = &reason
	}
	n, err := s.store.StepRecording(ctx, sqlcgen.StepRecordingParams{
		ID: row.ID, WorkerID: &s.workerID, Status: status, JobID: jobID, Progress: progress,
		Error: errText, Failures: failures, CheckAt: next,
	})
	if err != nil {
		return fmt.Errorf("record step: %w", err)
	}
	if n == 0 {
		s.log.Warn("a recording's lease ran out during a step", "recording_id", row.ID)
	}
	if status == StatusQueued && next.Before(time.Now().Add(time.Second)) {
		s.poke()
	}
	return nil
}

// release lets go of a job at the service, which may then drop it. Nothing
// depends on its answer.
func (s *Service) release(ctx context.Context, jobID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.transcriber.Release(ctx, jobID); err != nil {
		s.log.Warn("could not release a transcription job", "job_id", jobID, "error", err)
	}
}

// tidy, every so often: a browser recording nobody came back to finish is
// transcribed from what arrived, and an upload left unfinished for a week is
// thrown away.
func (s *Service) tidy(ctx context.Context) {
	if time.Since(s.lastTidy) < s.tidyEvery {
		return
	}
	s.lastTidy = time.Now()
	if n, err := s.store.FinishIdleRecordings(ctx, int32(s.idleFinish/time.Second)); err != nil {
		s.log.Warn("could not finish idle recordings", "error", err)
	} else if n > 0 {
		s.log.Info("finished recordings nobody came back to", "count", n)
	}
	ids, err := s.store.AbandonedUploads(ctx, int32(s.abandonAfter/time.Second))
	if err != nil {
		s.log.Warn("could not list abandoned uploads", "error", err)
		return
	}
	for _, id := range ids {
		if err := s.remove(ctx, id); err != nil {
			s.log.Warn("could not throw away an abandoned upload", "recording_id", id, "error", err)
		}
	}
	if len(ids) > 0 {
		s.log.Info("threw away abandoned uploads", "count", len(ids))
	}
}

func progressOf(j transcribe.Job) *float32 {
	if j.Progress == nil {
		return nil
	}
	p := float32(min(max(*j.Progress, 0), 1))
	return &p
}

func orService(engine string) string {
	if engine == "" {
		return "the transcription service"
	}
	return engine
}
