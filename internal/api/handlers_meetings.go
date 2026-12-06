package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/sharing"
)

// Meetings: online calls held through a meetings service and recorded into
// raw (docs/meetings.md). A meeting's raw page is its home: whoever can read
// the page can join the call, and whoever started it can end it for everyone.

func (s *Server) meetingsOff(w http.ResponseWriter, r *http.Request) bool {
	if s.recordings == nil || !s.recordings.Meets() {
		s.fail(w, r, domain.Invalid("this CoDNA has no meetings service"))
		return true
	}
	return false
}

// handleStartMeeting starts a meeting, files its page, and answers with a
// link that opens the call for the one who started it. A link that could not
// be had leaves them to join from the page.
func (s *Server) handleStartMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	var req struct {
		Title string `json:"title"`
		// StartsAt plans the meeting for a time instead of starting it now;
		// TimeZone is the planner's, which the page says the time in.
		StartsAt *time.Time `json:"starts_at"`
		TimeZone string     `json:"time_zone"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	if req.StartsAt != nil {
		zone, err := time.LoadLocation(req.TimeZone)
		if err != nil || len(req.TimeZone) > 100 {
			s.fail(w, r, domain.Invalid("time_zone is an IANA time zone, such as Asia/Tbilisi"))
			return
		}
		rec, err := s.recordings.ScheduleMeeting(r.Context(), actor, req.Title, recording.Plan{StartsAt: *req.StartsAt, Zone: zone})
		if err != nil {
			s.meetingFail(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"recording": viewRecording(rec)})
		return
	}
	rec, err := s.recordings.StartMeeting(r.Context(), actor, req.Title)
	if err != nil {
		s.meetingFail(w, r, err)
		return
	}
	out := map[string]any{"recording": viewRecording(rec)}
	if rec.Document != nil {
		if t, err := s.recordings.JoinMeeting(r.Context(), actor, *rec.Document); err == nil {
			out["join_url"] = t.URL
		} else {
			s.log.Warn("could not open a meeting's call for whoever started it", "recording_id", rec.ID, "error", err)
		}
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleJoinMeeting is a link, good once and for a few minutes, that opens the
// call of the meeting a page holds under the asker's name.
func (s *Server) handleJoinMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.recordings.JoinMeeting(r.Context(), actor, doc.ID)
	if err != nil {
		s.meetingFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": t.URL, "expires_at": t.ExpiresAt})
}

// handleEndMeeting ends the call for everyone in it.
func (s *Server) handleEndMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.recordings.EndMeeting(r.Context(), actor, doc.ID); err != nil {
		s.meetingFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleMoveMeeting gives a planned meeting another time, before its call
// opens: whoever planned it, with the time and their own time zone, which the
// page says the time in. The guest link stays the same.
func (s *Server) handleMoveMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	var req struct {
		StartsAt *time.Time `json:"starts_at"`
		TimeZone string     `json:"time_zone"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.StartsAt == nil {
		s.fail(w, r, domain.Invalid("starts_at is the meeting's new time"))
		return
	}
	zone, err := time.LoadLocation(req.TimeZone)
	if err != nil || len(req.TimeZone) > 100 {
		s.fail(w, r, domain.Invalid("time_zone is an IANA time zone, such as Asia/Tbilisi"))
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.recordings.MoveMeeting(r.Context(), actor, doc.ID, recording.Plan{StartsAt: *req.StartsAt, Zone: zone})
	if err != nil {
		s.meetingFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": viewRecording(rec)})
}

// handleTranscribeMeeting has what has been said so far in the meeting a page
// holds transcribed now, while the call goes on, for whoever can read the
// page: the meetings service cuts the recording there, and the page shows the
// transcript of it within a minute or two.
func (s *Server) handleTranscribeMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.recordings.AskTranscript(r.Context(), actor, doc.ID)
	if err != nil {
		s.meetingFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, viewPart(p))
}

// handleMeetingPage finds a meeting's page by the meeting's id, for whoever
// can read it: the link the meetings service shows in the call, which lasts
// however the page is moved.
func (s *Server) handleMeetingPage(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("meeting"))
		return
	}
	docID, err := s.recordings.MeetingDocument(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doc, err := s.documents.Get(r.Context(), ActorFrom(r.Context()), docID.String())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document_id": doc.ID, "address": doc.Address.String(), "title": doc.Title})
}

// handleRenameMeeting gives a meeting a new name, for whoever started it.
func (s *Server) handleRenameMeeting(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.recordings.RenameMeeting(r.Context(), actor, doc.ID, req.Title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": viewRecording(rec)})
}

// handleInviteToMeeting shares a meeting's page with people and groups, so
// they join under their own names, and invites each person in them: an inbox
// item, and a banner with Join in any page they have open. One that cannot be
// shared with is reported, not invited.
func (s *Server) handleInviteToMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetingsOff(w, r) {
		return
	}
	var req struct {
		Recipients []string `json:"recipients"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if len(req.Recipients) == 0 || len(req.Recipients) > 50 {
		s.fail(w, r, domain.Invalid("invite 1 to 50 people or groups at a time"))
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type invited struct {
		Recipient string `json:"recipient"`
		Name      string `json:"name"`
		People    int    `json:"people"`
	}
	type refused struct {
		Recipient string `json:"recipient"`
		Reason    string `json:"reason"`
	}
	var (
		people  []uuid.UUID
		done    []invited
		skipped []refused
	)
	for _, ref := range req.Recipients {
		result, err := s.sharing.Share(r.Context(), actor, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: ref,
			Permission: domain.PermissionRead, Quiet: true,
		})
		if err != nil {
			skipped = append(skipped, refused{Recipient: ref, Reason: domain.Message(err)})
			continue
		}
		if len(result.Granted) == 0 && (len(result.Skipped) == 0 || result.Skipped[0].Reason != sharing.ReasonAlreadyHasAccess) {
			reason := "could not be shared with"
			if len(result.Skipped) > 0 {
				reason = result.Skipped[0].Reason
			}
			skipped = append(skipped, refused{Recipient: ref, Reason: reason})
			continue
		}
		users, err := s.sharing.ExpandPrincipal(r.Context(), result.Recipient)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		people = append(people, users...)
		name := result.Recipient.Name
		if name == "" {
			name = result.Recipient.Label
		}
		done = append(done, invited{Recipient: ref, Name: name, People: len(users)})
	}
	told := 0
	if len(people) > 0 {
		if told, err = s.recordings.InviteToMeeting(r.Context(), actor, doc.ID, people); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if done == nil {
		done = []invited{}
	}
	if skipped == nil {
		skipped = []refused{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invited": done, "skipped": skipped, "told": told})
}

// handleMeetingInvites are the caller's invitations to meetings still on, for
// the banner every page shows.
func (s *Server) handleMeetingInvites(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	if s.recordings == nil {
		writeJSON(w, http.StatusOK, map[string]any{"invites": out})
		return
	}
	actor := ActorFrom(r.Context())
	invites, err := s.recordings.Invites(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, in := range invites {
		doc, err := s.documents.Get(r.Context(), actor, in.Document.String())
		if err != nil {
			continue // no longer theirs to read
		}
		out = append(out, map[string]any{
			"id": in.ID, "document_id": doc.ID, "address": doc.Address.String(), "title": doc.Title,
			"invited_by": in.InvitedBy, "created_at": in.ReceivedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}

// meetingFail says a meetings service that is down or refused this CoDNA is
// unavailable, for now or until whoever runs it looks; the rest as usual.
func (s *Server) meetingFail(w http.ResponseWriter, r *http.Request, err error) {
	var down *recording.Unavailable
	if !errors.As(err, &down) {
		s.fail(w, r, err)
		return
	}
	s.log.Warn("meetings service unavailable", "path", r.URL.Path, "error", err)
	if down.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(down.RetryAfter/time.Second)+1))
	}
	var body errorBody
	body.Error.Code = "meetings_unavailable"
	body.Error.Message = down.Message
	writeJSON(w, http.StatusServiceUnavailable, body)
}
