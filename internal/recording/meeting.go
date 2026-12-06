package recording

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// Meetings: online calls held through a meetings service (docs/meetings.md,
// docs/adr/0018) and recorded into raw. A meeting is a recording whose page is
// filed as it starts. While the call is on, the worker follows it at the
// service, every half minute. Once the service has put the recording together,
// the worker keeps the mix as the page's original and each person's track
// beside it, and lets go of the meeting at the service, which deletes its copy.
// From there it is a recording like any other, except that its tracks are sent
// to the transcription service together, so the transcript names real people.

// Meeting is the meeting a recording comes from, as its page shows it.
type Meeting struct {
	// Status is the service's: scheduled, waiting, live, ended, ready or
	// failed.
	Status string
	// StartsAt is the time a planned meeting is for, and OpensAt when its
	// call opens, shortly before; nil for a meeting started at once.
	StartsAt *time.Time
	OpensAt  *time.Time
	// GuestURL is the link a guest joins by, while the call is on.
	GuestURL     string
	Participants []meet.Participant
	StartedAt    *time.Time
	EndedAt      *time.Time
	// On says the call can still be joined; CanEnd that the one asking may end
	// it for everyone; CanTranscribe that what was said so far may be sent to
	// be transcribed now.
	On            bool
	CanEnd        bool
	CanTranscribe bool
	// Parts are what was asked to be transcribed while the call was on.
	Parts []Part
}

// Unavailable is a meetings service that cannot be asked right now, or that
// refused this CoDNA: something to try again later, or for whoever runs it.
type Unavailable struct {
	Message    string
	RetryAfter time.Duration
}

func (e *Unavailable) Error() string { return e.Message }

// Meets says whether a meetings service is configured.
func (s *Service) Meets() bool { return s.meetings != nil }

func (s *Service) meetingView(m sqlcgen.Meeting, r sqlcgen.Recording, parts []sqlcgen.MeetingPart, mine bool) *Meeting {
	v := &Meeting{Status: m.Status, StartedAt: m.StartedAt, EndedAt: m.EndedAt, StartsAt: m.StartsAt, OpensAt: m.OpensAt}
	_ = json.Unmarshal(m.Participants, &v.Participants)
	if v.Participants == nil {
		v.Participants = []meet.Participant{}
	}
	v.On = r.Status == StatusMeeting && (m.Status == meet.StatusWaiting || m.Status == meet.StatusLive)
	// A planned meeting's guest link is handed out before its call opens,
	// and whoever planned it may call it off.
	planned := r.Status == StatusMeeting && m.Status == meet.StatusScheduled
	if v.On || planned {
		v.GuestURL = m.GuestUrl
	}
	v.CanEnd = (v.On || planned) && mine && s.meetings != nil
	v.CanTranscribe = v.On && s.meetings != nil && s.transcriber != nil
	v.Parts = partsView(parts)
	return v
}

// StartMeeting starts a meeting at the meetings service and files its page in
// the starter's raw space at once, saying it is in progress. The call is then
// joined with JoinMeeting, by the starter and by anyone who can read the page.
func (s *Service) StartMeeting(ctx context.Context, actor domain.Actor, title string) (Recording, error) {
	return s.startMeeting(ctx, actor, title, nil)
}

// Plan is when a meeting is planned for, and the time zone of whoever plans
// it, which its page says the time in.
type Plan struct {
	StartsAt time.Time
	Zone     *time.Location
}

// planAhead is how far ahead a meeting may be planned.
const planAhead = 90 * 24 * time.Hour

// ScheduleMeeting plans a meeting for a time. Its page is filed at once,
// saying when, with the guest link to hand out and people to invite; its call
// opens shortly before that time, when the page gains Join and the people
// invited see the banner.
func (s *Service) ScheduleMeeting(ctx context.Context, actor domain.Actor, title string, plan Plan) (Recording, error) {
	now := time.Now()
	switch {
	case plan.StartsAt.Before(now.Add(-5 * time.Minute)):
		return Recording{}, domain.Invalid("a meeting cannot be planned for a time that has passed")
	case plan.StartsAt.After(now.Add(planAhead)):
		return Recording{}, domain.Invalid("a meeting can be planned up to 90 days ahead")
	}
	if plan.Zone == nil {
		plan.Zone = time.UTC
	}
	plan.StartsAt = plan.StartsAt.UTC().Truncate(time.Second)
	return s.startMeeting(ctx, actor, title, &plan)
}

func (s *Service) startMeeting(ctx context.Context, actor domain.Actor, title string, plan *Plan) (Recording, error) {
	if err := person(actor); err != nil {
		return Recording{}, err
	}
	if s.meetings == nil {
		return Recording{}, domain.Invalid("this CoDNA has no meetings service")
	}
	title = cleanTitle(title, "Meeting")
	id := domain.NewID()
	// Everyone joining is told what happens to the recording while the
	// transcription service keeps a copy.
	notice := ""
	if p := s.Policy(ctx); p.Retained {
		notice = p.Notice
	}
	start := meet.Start{
		Key: id.String(), Title: title, Workspace: s.workspace,
		Host: meet.Person{ID: actor.ID.String(), Name: nameOf(actor)}, Notice: notice, Guests: true,
		PageURL: s.pageURL(id),
	}
	if plan != nil {
		start.StartsAt = &plan.StartsAt
	}
	m, err := s.meetings.Start(ctx, start)
	if err != nil {
		if plan != nil {
			return Recording{}, refusal(err, "plan the meeting")
		}
		return Recording{}, refusal(err, "start the meeting")
	}
	// A planned meeting is for the time the service took, which is the one
	// asked for; its call opens when the service says.
	var startsAt, opensAt *time.Time
	if plan != nil {
		startsAt, opensAt = &plan.StartsAt, m.OpensAt
		if m.StartsAt != nil {
			startsAt = m.StartsAt
		}
	}

	filename := domain.Slugify(title)
	if filename == "" {
		filename = "meeting"
	}
	ingestionID, err := s.ingest.Expect(ctx, actor, filename)
	if err != nil {
		s.letGo(ctx, id, m.ID)
		return Recording{}, err
	}
	p := s.meetingPage()
	if plan != nil && m.Status == meet.StatusScheduled {
		p = s.meetingPlannedPage(*startsAt, opensAt, plan.Zone)
	}
	filed, err := s.ingest.FileOriginal(ctx, actor, ingestionID, title, p.content, p.meta)
	if err != nil {
		_ = s.ingest.Finish(ctx, ingestionID, "could not file its page")
		s.letGo(ctx, id, m.ID)
		return Recording{}, err
	}
	status := m.Status
	if status == "" {
		status = meet.StatusWaiting
	}
	attempt := domain.NewID()
	var created sqlcgen.Recording
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		created, err = q.CreateMeetingRecording(ctx, sqlcgen.CreateMeetingRecordingParams{
			ID: id, UserID: actor.ID, Title: title, Filename: filename, IngestionID: &ingestionID,
			DocumentID: &filed.Document.ID, Attempt: &attempt, CheckAt: s.nextMeetingCheck(status, opensAt),
		})
		if err != nil {
			return err
		}
		_, err = q.CreateMeeting(ctx, sqlcgen.CreateMeetingParams{
			RecordingID: id, ServiceID: m.ID, GuestUrl: m.GuestURL, Status: status,
			StartsAt: startsAt, OpensAt: opensAt,
		})
		return err
	})
	if err != nil {
		_ = s.ingest.Finish(ctx, ingestionID, "could not record the meeting")
		s.letGo(ctx, id, m.ID)
		return Recording{}, fmt.Errorf("record meeting: %w", err)
	}
	if plan != nil {
		s.log.Info("meeting planned", "recording_id", id, "meeting_id", m.ID, "address", filed.Address.String(),
			"starts_at", startsAt, "status", status)
	} else {
		s.log.Info("meeting started", "recording_id", id, "meeting_id", m.ID, "address", filed.Address.String())
	}
	return s.view(ctx, actor, created), nil
}

// nextMeetingCheck is when the worker next asks after a meeting: in half a
// minute, or for a planned one, just after its call opens (and at least
// hourly, should the service have lost it meanwhile).
func (s *Service) nextMeetingCheck(status string, opensAt *time.Time) time.Time {
	now := time.Now()
	if status != meet.StatusScheduled || opensAt == nil {
		return now.Add(s.meetPoll)
	}
	at := opensAt.Add(10 * time.Second)
	if at.Before(now.Add(s.meetPoll)) {
		return now.Add(s.meetPoll)
	}
	if at.After(now.Add(time.Hour)) {
		return now.Add(time.Hour)
	}
	return at
}

// pageURL is a link to a meeting's page that lasts as long as the page does,
// however it is moved: /meetings/{id} in the web UI finds the page's address
// for whoever can read it. It opens the picker for inviting people.
func (s *Service) pageURL(id uuid.UUID) string {
	if s.publicURL == "" {
		return ""
	}
	return s.publicURL + "/meetings/" + id.String() + "?invite"
}

// MeetingDocument is the page of the meeting a recording id names; the caller
// checks the person asking can read it.
func (s *Service) MeetingDocument(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	row, err := s.store.GetRecording(ctx, id)
	if err != nil || row.Source != SourceMeeting || row.DocumentID == nil {
		return uuid.Nil, domain.DeniedRead("meeting")
	}
	return *row.DocumentID, nil
}

// RenameMeeting gives a meeting a new name: its page's title, as a version of
// the page that changes nothing else. A meeting is named by whoever holds it,
// often after it has started, so this is the source's own name changing, not
// an edit of raw. Only whoever started it may.
func (s *Service) RenameMeeting(ctx context.Context, actor domain.Actor, docID uuid.UUID, title string) (Recording, error) {
	row, _, err := s.meetingFor(ctx, docID)
	if err != nil {
		return Recording{}, err
	}
	if row.UserID != actor.ID {
		return Recording{}, domain.Denied("rename this meeting", domain.Decision{Reason: "only whoever started it can rename it"})
	}
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return Recording{}, domain.Invalid("a meeting needs a name")
	}
	title = cleanTitle(title, "Meeting")
	doc, err := s.store.GetDocument(ctx, docID)
	if err != nil || doc.DeletedAt != nil {
		return Recording{}, domain.DeniedRead("meeting")
	}
	if doc.Title != title {
		meta := map[string]any{}
		_ = json.Unmarshal(doc.FrontmatterExtra, &meta)
		delete(meta, "ingested_at")
		if _, err := s.ingest.RevisePage(ctx, actor, doc.ID, doc.Version, ingest.Page{
			IngestionID: *row.IngestionID, Title: title, Content: doc.Content, Meta: meta,
		}, "Renamed"); err != nil {
			return Recording{}, err
		}
	}
	if err := s.store.SetRecordingTitle(ctx, sqlcgen.SetRecordingTitleParams{ID: row.ID, Title: title}); err != nil {
		return Recording{}, fmt.Errorf("rename meeting: %w", err)
	}
	row.Title = title
	return s.view(ctx, actor, row), nil
}

// MoveMeeting gives a planned meeting another time, before its call opens.
// Only whoever planned it may. The guest link stays the same; the page says
// the new time in the mover's zone, and the invitations say it too, as news
// again. Moved to a time whose call would be open by now, it opens at once,
// and its page gains Join.
func (s *Service) MoveMeeting(ctx context.Context, actor domain.Actor, docID uuid.UUID, plan Plan) (Recording, error) {
	if err := person(actor); err != nil {
		return Recording{}, err
	}
	row, m, err := s.meetingFor(ctx, docID)
	if err != nil {
		return Recording{}, err
	}
	if row.UserID != actor.ID {
		return Recording{}, domain.Denied("move this meeting", domain.Decision{Reason: "only whoever planned it can change its time"})
	}
	if row.Status != StatusMeeting || m.Status != meet.StatusScheduled {
		return Recording{}, domain.Conflict("this meeting's call has opened, or it is over: its time can no longer be changed")
	}
	if s.meetings == nil {
		return Recording{}, domain.Invalid("this CoDNA has no meetings service")
	}
	now := time.Now()
	switch {
	case plan.StartsAt.Before(now.Add(-5 * time.Minute)):
		return Recording{}, domain.Invalid("a meeting cannot be planned for a time that has passed")
	case plan.StartsAt.After(now.Add(planAhead)):
		return Recording{}, domain.Invalid("a meeting can be planned up to 90 days ahead")
	}
	if plan.Zone == nil {
		plan.Zone = time.UTC
	}
	plan.StartsAt = plan.StartsAt.UTC().Truncate(time.Second)
	got, err := s.meetings.Move(ctx, m.ServiceID, plan.StartsAt)
	if meet.IsStatus(err, http.StatusConflict) {
		s.wakeMeeting(ctx, row.ID)
		return Recording{}, domain.Conflict("this meeting's call has opened, or it is over: its time can no longer be changed")
	}
	if err != nil {
		return Recording{}, refusal(err, "move the meeting")
	}
	startsAt, opensAt := plan.StartsAt, got.OpensAt
	if got.StartsAt != nil {
		startsAt = *got.StartsAt
	}
	status := got.Status
	if status == "" {
		status = meet.StatusScheduled
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.MoveMeeting(ctx, sqlcgen.MoveMeetingParams{
			RecordingID: row.ID, StartsAt: startsAt, OpensAt: opensAt, Status: status,
		}); err != nil {
			return err
		}
		if err := q.SetMeetingCheck(ctx, sqlcgen.SetMeetingCheckParams{ID: row.ID, CheckAt: s.nextMeetingCheck(status, opensAt)}); err != nil {
			return err
		}
		_, err := q.MoveMeetingInvites(ctx, sqlcgen.MoveMeetingInvitesParams{StartsAt: startsAt, DocumentID: row.DocumentID})
		return err
	})
	if err != nil {
		return Recording{}, fmt.Errorf("move meeting: %w", err)
	}
	s.log.Info("meeting moved", "recording_id", row.ID, "meeting_id", m.ServiceID, "starts_at", startsAt, "status", status)
	if status == meet.StatusScheduled {
		if err := s.write(ctx, actor, row, s.meetingPlannedPage(startsAt, opensAt, plan.Zone), "Moved"); err != nil {
			return Recording{}, err
		}
	} else if err := s.plannedOpened(ctx, actor, row, m.ServiceID, status); err != nil {
		return Recording{}, err
	}
	return s.view(ctx, actor, row), nil
}

// plannedOpened is a planned meeting whose call has opened: its page says it
// is on, and the people invited see the banner with Join now.
func (s *Service) plannedOpened(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, serviceID, status string) error {
	if err := s.write(ctx, actor, row, s.meetingStagePage(ctx, row, status), "Opened"); err != nil {
		return err
	}
	if row.DocumentID != nil {
		if err := s.store.SignalMeetingInvites(ctx, *row.DocumentID); err != nil {
			s.log.Warn("could not tell the people invited that a meeting opened", "recording_id", row.ID, "error", err)
		}
	}
	s.log.Info("planned meeting opened", "recording_id", row.ID, "meeting_id", serviceID)
	return nil
}

// NotifyMeetingInvite is the inbox item an invitation to a meeting raises.
const NotifyMeetingInvite = "meeting.invite"

// InviteToMeeting tells people they are invited to the call of the meeting a
// page holds: an inbox item each, which every CoDNA page they have open shows
// as a banner with Join while the meeting is on. The caller has shared them
// the page, so they join under their own names. It reports how many were told.
func (s *Service) InviteToMeeting(ctx context.Context, actor domain.Actor, docID uuid.UUID, people []uuid.UUID) (int, error) {
	if err := person(actor); err != nil {
		return 0, err
	}
	row, m, err := s.meetingFor(ctx, docID)
	if err != nil {
		return 0, err
	}
	if row.Status != StatusMeeting || (m.Status != meet.StatusWaiting && m.Status != meet.StatusLive && m.Status != meet.StatusScheduled) {
		return 0, domain.Conflict("this meeting has ended")
	}
	doc, err := s.store.GetDocument(ctx, docID)
	if err != nil || doc.DeletedAt != nil {
		return 0, domain.DeniedRead("meeting")
	}
	invite := map[string]any{
		"document": map[string]any{
			"id": doc.ID, "title": doc.Title,
			"address": domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}.String(),
		},
		"invited_by":   map[string]any{"id": actor.ID, "name": nameOf(actor)},
		"recording_id": row.ID,
	}
	// An invitation to a planned meeting says when; its banner waits for the
	// call to open.
	if m.StartsAt != nil {
		invite["starts_at"] = m.StartsAt.UTC()
	}
	payload, err := json.Marshal(invite)
	if err != nil {
		return 0, err
	}
	told := 0
	seen := map[uuid.UUID]bool{actor.ID: true}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		for _, id := range people {
			if seen[id] {
				continue
			}
			seen[id] = true
			if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
				ID: domain.NewID(), RecipientID: id, Type: NotifyMeetingInvite,
				SubjectType: "document", SubjectID: &doc.ID, Payload: payload,
			}); err != nil {
				return err
			}
			told++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("invite: %w", err)
	}
	s.log.Info("people invited to a meeting", "recording_id", row.ID, "invited", told)
	return told, nil
}

// Invite is an invitation to a meeting still on, not yet answered.
type Invite struct {
	// ID is the notification's, which Join and Dismiss mark read.
	ID         uuid.UUID
	Document   uuid.UUID
	InvitedBy  string
	ReceivedAt time.Time
}

// Invites are the caller's invitations to meetings still on. The caller
// checks each page is still theirs to read.
func (s *Service) Invites(ctx context.Context, actor domain.Actor) ([]Invite, error) {
	rows, err := s.store.MeetingInvites(ctx, actor.ID)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	out := make([]Invite, 0, len(rows))
	for _, r := range rows {
		if r.DocumentID == nil {
			continue
		}
		var p struct {
			InvitedBy struct {
				Name string `json:"name"`
			} `json:"invited_by"`
		}
		_ = json.Unmarshal(r.Payload, &p)
		out = append(out, Invite{ID: r.ID, Document: *r.DocumentID, InvitedBy: p.InvitedBy.Name, ReceivedAt: r.CreatedAt})
	}
	return out, nil
}

// closeInvites answers every invitation to a meeting that is no longer on:
// the banners go, and the inbox keeps them as news.
func (s *Service) closeInvites(ctx context.Context, row sqlcgen.Recording) {
	if row.DocumentID == nil {
		return
	}
	if _, err := s.store.ResolveNotificationsForSubject(ctx, sqlcgen.ResolveNotificationsForSubjectParams{
		SubjectType: "document", SubjectID: row.DocumentID, Types: []string{NotifyMeetingInvite},
	}); err != nil {
		s.log.Warn("could not close a meeting's invitations", "recording_id", row.ID, "error", err)
	}
}

// JoinMeeting is a link that opens the call of the meeting a page holds, under
// the name of the one asking, who the caller has checked can read the page.
func (s *Service) JoinMeeting(ctx context.Context, actor domain.Actor, docID uuid.UUID) (meet.Ticket, error) {
	if err := person(actor); err != nil {
		return meet.Ticket{}, err
	}
	row, m, err := s.meetingFor(ctx, docID)
	if err != nil {
		return meet.Ticket{}, err
	}
	if s.meetings == nil {
		return meet.Ticket{}, domain.Invalid("this CoDNA has no meetings service")
	}
	if row.Status == StatusMeeting && m.Status == meet.StatusScheduled {
		return meet.Ticket{}, notOpenYet(m)
	}
	if row.Status != StatusMeeting || (m.Status != meet.StatusWaiting && m.Status != meet.StatusLive) {
		return meet.Ticket{}, domain.Conflict("this meeting has ended")
	}
	t, err := s.meetings.Join(ctx, m.ServiceID, meet.Person{ID: actor.ID.String(), Name: nameOf(actor)})
	if meet.IsStatus(err, http.StatusTooEarly) {
		return meet.Ticket{}, notOpenYet(m)
	}
	if meet.IsStatus(err, http.StatusConflict) || meet.IsStatus(err, http.StatusNotFound) {
		s.wakeMeeting(ctx, row.ID)
		return meet.Ticket{}, domain.Conflict("this meeting has ended")
	}
	if err != nil {
		return meet.Ticket{}, refusal(err, "join the meeting")
	}
	return t, nil
}

// notOpenYet is the answer to joining a planned meeting before its call opens.
func notOpenYet(m sqlcgen.Meeting) error {
	if m.OpensAt == nil {
		return domain.Conflict("this meeting's call has not opened yet")
	}
	return domain.Conflict("this meeting's call opens at %s UTC", m.OpensAt.UTC().Format("2006-01-02 15:04"))
}

// EndMeeting ends the call for everyone in it, or calls off a planned meeting
// before its call opens. Only whoever started (or planned) the meeting may;
// one that is over already is left as it is.
func (s *Service) EndMeeting(ctx context.Context, actor domain.Actor, docID uuid.UUID) error {
	row, m, err := s.meetingFor(ctx, docID)
	if err != nil {
		return err
	}
	if row.UserID != actor.ID {
		return domain.Denied("end this meeting", domain.Decision{Reason: "only whoever started it can end it for everyone"})
	}
	if row.Status != StatusMeeting || m.Status == meet.StatusReady || m.Status == meet.StatusFailed {
		return nil
	}
	if s.meetings == nil {
		return domain.Invalid("this CoDNA has no meetings service")
	}
	if err := s.meetings.End(ctx, m.ServiceID); err != nil && !meet.IsStatus(err, http.StatusNotFound) &&
		!meet.IsStatus(err, http.StatusConflict) {
		return refusal(err, "end the meeting")
	}
	s.log.Info("meeting ended for everyone", "recording_id", row.ID, "meeting_id", m.ServiceID)
	s.wakeMeeting(ctx, row.ID)
	return nil
}

func (s *Service) meetingFor(ctx context.Context, docID uuid.UUID) (sqlcgen.Recording, sqlcgen.Meeting, error) {
	row, err := s.store.RecordingForDocument(ctx, &docID)
	if err != nil || row.Source != SourceMeeting {
		return sqlcgen.Recording{}, sqlcgen.Meeting{}, domain.DeniedRead("meeting")
	}
	m, err := s.store.GetMeeting(ctx, row.ID)
	if err != nil {
		return sqlcgen.Recording{}, sqlcgen.Meeting{}, domain.DeniedRead("meeting")
	}
	return row, m, nil
}

// wakeMeeting has the worker look at a meeting now: it ended, and its
// recording is on its way.
func (s *Service) wakeMeeting(ctx context.Context, id uuid.UUID) {
	if err := s.store.WakeMeeting(ctx, id); err != nil {
		s.log.Warn("could not wake a meeting", "recording_id", id, "error", err)
	}
	s.poke()
}

/* -------------------------------------------------------------- worker -- */

// followMeeting asks the service how a meeting stands, and collects its
// recording once it is ready.
func (s *Service) followMeeting(ctx context.Context, actor domain.Actor, row sqlcgen.Recording) error {
	m, err := s.store.GetMeeting(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("load the meeting: %w", err)
	}
	if kept(row) && m.ReleasedAt != nil {
		// Fetched and let go of already, by a step cut short before it
		// handed the recording on.
		return s.collected(ctx, actor, row, m)
	}
	if s.meetings == nil {
		return s.meetingFailed(ctx, actor, row, m, "this CoDNA no longer has a meetings service", false)
	}
	// A planned meeting's time is where its waiting starts, not when it was
	// planned.
	since := row.CreatedAt
	if m.StartsAt != nil && m.StartsAt.After(since) {
		since = *m.StartsAt
	}
	if time.Since(since) > s.meetMaxWait && !kept(row) {
		return s.meetingFailed(ctx, actor, row, m,
			fmt.Sprintf("the meetings service had not put the recording together %d hours after the meeting started",
				int(s.meetMaxWait.Hours())), false)
	}
	got, err := s.meetings.Get(ctx, m.ServiceID)
	if meet.IsStatus(err, http.StatusNotFound) {
		if kept(row) {
			// The mix is here, and some of the tracks may not be: the
			// meeting is transcribed from the mix.
			if err := s.dropTracks(ctx, row.ID); err != nil {
				return fmt.Errorf("drop tracks: %w", err)
			}
			return s.collected(ctx, actor, row, m)
		}
		return s.meetingFailed(ctx, actor, row, m, "the meetings service no longer has this meeting", false)
	}
	if err != nil {
		return s.meetTrouble(ctx, actor, row, m, err)
	}
	participants, err := json.Marshal(nonNil(got.Participants))
	if err != nil {
		return err
	}
	if err := s.store.SeeMeeting(ctx, sqlcgen.SeeMeetingParams{
		RecordingID: row.ID, Status: got.Status, StartedAt: got.StartedAt, EndedAt: got.EndedAt,
		Participants: participants,
	}); err != nil {
		return fmt.Errorf("record the meeting: %w", err)
	}
	wasPlanned := m.Status == meet.StatusScheduled
	m.Status, m.StartedAt, m.EndedAt, m.Participants = got.Status, got.StartedAt, got.EndedAt, participants
	open := got.Status == meet.StatusWaiting || got.Status == meet.StatusLive
	if !open && got.Status != meet.StatusScheduled {
		s.closeInvites(ctx, row)
	}
	if wasPlanned && open {
		if err := s.plannedOpened(ctx, actor, row, m.ServiceID, got.Status); err != nil {
			return err
		}
	}
	// What someone asked to be transcribed while the call was on.
	busy, err := s.followParts(ctx, actor, row, m, got)
	if err != nil {
		return err
	}

	switch got.Status {
	case meet.StatusReady:
		// A part being transcribed is waited for: what it holds need not be
		// transcribed again. One not sent yet goes in with the rest.
		inFlight, err := s.partsInFlight(ctx, row)
		if err != nil {
			return err
		}
		if inFlight {
			return s.leave(ctx, row, StatusMeeting, nil, nil, "", 0, time.Now().Add(s.poll))
		}
		return s.collect(ctx, actor, row, m, got)
	case meet.StatusFailed:
		reason := got.Error
		if reason == "" {
			reason = "the meetings service gave no reason"
		}
		return s.meetingFailed(ctx, actor, row, m, reason, false)
	case meet.StatusEnded:
		// The page stops saying the meeting is in progress (write leaves a
		// page that says this already as it is). One nobody came to has no
		// recording to put together: its page says so once it is ready.
		if got.StartedAt != nil {
			if err := s.write(ctx, actor, row, s.meetingStagePage(ctx, row, got.Status), "Ended"); err != nil {
				return err
			}
		}
	case meet.StatusScheduled:
		// Nothing happens to a planned meeting until its call opens.
		return s.leave(ctx, row, StatusMeeting, nil, nil, "", 0, s.nextMeetingCheck(got.Status, m.OpensAt))
	}
	// Half a minute while people are in the call or it is being put together;
	// a meeting nobody has come to for a quarter of an hour is asked less;
	// one with a part on its way, as often as a transcript is.
	next := s.meetPoll
	if got.Status == meet.StatusWaiting && time.Since(since) > 15*time.Minute {
		next = 4 * s.meetPoll
	}
	if busy {
		next = min(next, s.poll)
	}
	return s.leave(ctx, row, StatusMeeting, nil, nil, "", 0, time.Now().Add(next))
}

// collect keeps a ready meeting's recording: the mix as the page's original,
// each track beside it until the transcript arrives. Then the service is let
// go of, and the recording goes on to be transcribed. A step cut short is taken
// again from where it stopped: what was kept already is not fetched again.
func (s *Service) collect(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting, got meet.Meeting) error {
	if got.Recording == nil || got.Recording.Mix == nil {
		switch {
		case m.OpensAt != nil && got.EndedAt != nil && got.EndedAt.Before(*m.OpensAt):
			return s.meetingFailed(ctx, actor, row, m, "it was called off before it began", true)
		case len(got.Participants) == 0:
			return s.meetingFailed(ctx, actor, row, m, "nobody joined it, so nothing was recorded", true)
		}
		return s.meetingFailed(ctx, actor, row, m, "nobody in it turned their microphone on, so nothing was recorded", true)
	}
	ing, err := s.store.GetIngestion(ctx, *row.IngestionID)
	if err != nil {
		return fmt.Errorf("load the original: %w", err)
	}
	if ing.StorageKey == nil {
		if err := s.keepMix(ctx, actor, row, m, *got.Recording.Mix); err != nil {
			return err
		}
		if ing, err = s.store.GetIngestion(ctx, *row.IngestionID); err != nil {
			return fmt.Errorf("load the original: %w", err)
		}
		if ing.StorageKey == nil {
			// keepMix ended the meeting already, saying why.
			return nil
		}
	}
	if err := s.store.SetRecordingMedia(ctx, sqlcgen.SetRecordingMediaParams{
		ID: row.ID, WorkerID: &s.workerID, Filename: ing.Filename, MimeType: ing.MimeType, ByteSize: ing.ByteSize,
	}); err != nil {
		return fmt.Errorf("record the original: %w", err)
	}
	row.Filename, row.MimeType, row.ByteSize = ing.Filename, ing.MimeType, ing.ByteSize

	// Tracks are for the transcript: without a service to send them to, the
	// mix is all that is kept, and transcribed alone if one is set up later.
	tracks := got.Recording.Tracks
	if s.transcriber == nil {
		tracks = nil
	}
	// What parts transcribed while the call was on hold is not sent again.
	done, err := s.doneParts(ctx, row.ID)
	if err != nil {
		return err
	}
	if len(done) > 0 && tracks != nil {
		rest := []meet.Track{}
		for _, t := range tracks {
			if t.Part == 0 {
				// A service that does not say: the meeting is transcribed whole.
				rest = tracks
				done = nil
				break
			}
			if !done[t.Part] {
				rest = append(rest, t)
			}
		}
		tracks = rest
	}
	if len(tracks) > transcribe.MaxTracks {
		s.log.Warn("a meeting has more tracks than one job takes; its mix is transcribed alone",
			"recording_id", row.ID, "tracks", len(tracks))
		tracks = nil
	}
	if tracks == nil || len(done) == 0 {
		// The mix, or every track, is transcribed: the parts' transcripts are
		// not needed for the whole.
		if err := s.skipAllParts(ctx, row.ID); err != nil {
			return fmt.Errorf("set parts aside: %w", err)
		}
	}
	if err := s.keepTracks(ctx, row, m, tracks); err != nil {
		var e *meet.Error
		if !errors.As(err, &e) {
			return err
		}
		if e.Temporary() && row.Failures < s.maxFailures {
			return s.meetTrouble(ctx, actor, row, m, err)
		}
		// The mix is here: a track the service will not give leaves the
		// meeting to be transcribed from it, with speakers told apart by ear.
		s.log.Warn("could not fetch a meeting's tracks; its mix is transcribed alone",
			"recording_id", row.ID, "error", err)
		if err := s.dropTracks(ctx, row.ID); err != nil {
			return fmt.Errorf("drop tracks: %w", err)
		}
		if err := s.skipAllParts(ctx, row.ID); err != nil {
			return fmt.Errorf("set parts aside: %w", err)
		}
		tracks = nil
	}

	s.letGo(ctx, row.ID, m.ServiceID)
	return s.collected(ctx, actor, row, m)
}

// collected hands on a meeting whose recording is kept: its page says it is
// being transcribed, and it goes to the transcription service, or is kept
// untranscribed without one.
func (s *Service) collected(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting) error {
	tracks, err := s.store.RecordingTracks(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("list tracks: %w", err)
	}
	if s.transcriber != nil && len(tracks) == 0 {
		// Every word is in the parts transcribed while the call was on: the
		// transcript is theirs, and nothing is sent.
		if sf := s.partsSoFar(ctx, row.ID); sf.parts > 0 {
			return s.transcribed(ctx, actor, row, sf.result, "Transcribed")
		}
	}
	if err := s.write(ctx, actor, row, s.recordedPage(ctx, row), "Recorded"); err != nil {
		return err
	}
	s.log.Info("meeting recorded", "recording_id", row.ID, "meeting_id", m.ServiceID,
		"bytes", row.ByteSize, "tracks", len(tracks))
	if s.transcriber == nil {
		if err := s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{
			ID: *row.IngestionID, DocumentID: row.DocumentID,
		}); err != nil {
			return fmt.Errorf("finish ingestion: %w", err)
		}
		return s.leave(ctx, row, StatusUntranscribed, nil, nil, "", 0, time.Now())
	}
	return s.leave(ctx, row, StatusQueued, nil, nil, "", 0, time.Now())
}

// keepMix fetches the mix into the page's original, refusing what is not
// audio.
func (s *Service) keepMix(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting, mix meet.File) error {
	dl, err := s.meetings.File(ctx, m.ServiceID, mix.Path)
	if err != nil {
		return s.meetTrouble(ctx, actor, row, m, err)
	}
	defer dl.Body.Close()
	head := make([]byte, sniffBytes)
	k, err := io.ReadFull(dl.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("fetch the recording: %w", err)
	}
	if k == 0 {
		return s.meetingFailed(ctx, actor, row, m, "the meetings service's recording of it is empty", false)
	}
	mime, err := Sniff(head[:k])
	if err != nil {
		return s.meetingFailed(ctx, actor, row, m, "the meetings service's recording of it is not audio", false)
	}
	filename := row.Filename + fileExt(mix.Path)
	body := &limit{r: io.MultiReader(bytes.NewReader(head[:k]), dl.Body), left: s.maxBytes}
	n, err := s.ingest.KeepArrived(ctx, *row.IngestionID, filename, mime, body)
	if errors.Is(err, errTooLong) {
		return s.meetingFailed(ctx, actor, row, m, fmt.Sprintf("its recording is larger than the %s this CoDNA takes", size(s.maxBytes)), false)
	}
	if err != nil {
		return fmt.Errorf("keep the recording: %w", err)
	}
	if dl.Size >= 0 && n != dl.Size {
		return fmt.Errorf("the recording came to %d of %d bytes", n, dl.Size)
	}
	return nil
}

// keepTracks fetches each person's track, beside the original until the
// transcript arrives. A track that is not audio leaves the meeting to be
// transcribed from its mix.
func (s *Service) keepTracks(ctx context.Context, row sqlcgen.Recording, m sqlcgen.Meeting, tracks []meet.Track) error {
	have, err := s.store.RecordingTracks(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("list tracks: %w", err)
	}
	for i := len(have); i < len(tracks); i++ {
		t := tracks[i]
		ok, err := s.keepTrack(ctx, row, m, i, t)
		if err != nil {
			return err
		}
		if !ok {
			s.log.Warn("a meeting's track is not audio; its mix is transcribed alone",
				"recording_id", row.ID, "track", t.Path)
			return s.dropTracks(ctx, row.ID)
		}
	}
	return nil
}

func (s *Service) keepTrack(ctx context.Context, row sqlcgen.Recording, m sqlcgen.Meeting, n int, t meet.Track) (bool, error) {
	dl, err := s.meetings.File(ctx, m.ServiceID, t.Path)
	if err != nil {
		return false, err
	}
	defer dl.Body.Close()
	head := make([]byte, sniffBytes)
	k, err := io.ReadFull(dl.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("fetch a track: %w", err)
	}
	mime, err := Sniff(head[:k])
	if k == 0 || err != nil {
		return false, nil
	}
	base := strings.TrimSuffix(row.Filename, path.Ext(row.Filename))
	filename := fmt.Sprintf("%s-t%d%s", base, n+1, fileExt(t.Path))
	counted := &counter{r: &limit{r: io.MultiReader(bytes.NewReader(head[:k]), dl.Body), left: s.maxBytes}}
	key, err := s.blobs.PutIn(ctx, storage.AreaUploads, filename, counted)
	if err != nil {
		return false, fmt.Errorf("store a track: %w", err)
	}
	if dl.Size >= 0 && counted.n != dl.Size {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		return false, fmt.Errorf("a track came to %d of %d bytes", counted.n, dl.Size)
	}
	if err := s.store.InsertRecordingTrack(ctx, sqlcgen.InsertRecordingTrackParams{
		RecordingID: row.ID, N: int32(n), Speaker: speakerName(t.Speaker, n), OffsetSeconds: max(t.Offset, 0),
		Filename: filename, MimeType: mime, ByteSize: counted.n, StorageKey: key,
	}); err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		if store.IsUniqueViolation(err) {
			return true, nil
		}
		return false, fmt.Errorf("record a track: %w", err)
	}
	return true, nil
}

func (s *Service) dropTracks(ctx context.Context, id uuid.UUID) error {
	tracks, err := s.store.RecordingTracks(ctx, id)
	if err != nil {
		return err
	}
	for _, t := range tracks {
		if err := s.blobs.Delete(context.WithoutCancel(ctx), t.StorageKey); err != nil {
			return err
		}
	}
	return s.store.DeleteRecordingTracks(ctx, id)
}

// meetTrouble handles a call to the meetings service that did not work. One
// that may pass is tried again later, for up to a day since the service last
// answered: it keeps a ready meeting for a week. Anything else ends it.
func (s *Service) meetTrouble(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if meet.IsStatus(err, http.StatusUnauthorized) || meet.IsStatus(err, http.StatusForbidden) {
		return s.meetingFailed(ctx, actor, row, m, "the meetings service refused this CoDNA's token. "+
			"Whoever runs this CoDNA needs to check CODNA_MEET_TOKEN", false)
	}
	if !meet.IsTemporary(err) {
		var e *meet.Error
		if errors.As(err, &e) && e.Message != "" {
			return s.meetingFailed(ctx, actor, row, m, e.Message, false)
		}
		return s.meetingFailed(ctx, actor, row, m, fmt.Sprintf("the meetings service would not give its recording (%v)", err), false)
	}
	if time.Since(m.SeenAt) > s.meetMaxWait {
		return s.meetingFailed(ctx, actor, row, m, "the meetings service could not be reached for a day", false)
	}
	failures := row.Failures + 1
	var e *meet.Error
	var retryAfter time.Duration
	if errors.As(err, &e) {
		retryAfter = e.RetryAfter
	}
	wait := s.waitAfter(failures, retryAfter)
	s.log.Warn("meetings service trouble; trying again later", "recording_id", row.ID,
		"error", err, "failures", failures, "wait", wait)
	return s.leave(ctx, row, row.Status, nil, nil, "", failures, time.Now().Add(wait))
}

// meetingFailed ends a meeting whose recording did not reach CoDNA: its page
// gains a version that says why, and the service is let go of.
func (s *Service) meetingFailed(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, m sqlcgen.Meeting, reason string, empty bool) error {
	p := meetingFailedPage(reason)
	if empty {
		p = emptyMeetingPage(reason)
	}
	if row.DocumentID != nil {
		if err := s.write(ctx, actor, row, p, "Not recorded"); err != nil {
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
	if err := s.leave(ctx, row, StatusFailed, nil, nil, reason, 0, time.Now()); err != nil {
		return err
	}
	s.closeInvites(ctx, row)
	s.log.Warn("meeting not recorded", "recording_id", row.ID, "meeting_id", m.ServiceID, "reason", reason)
	if m.ReleasedAt == nil && s.meetings != nil {
		s.letGo(ctx, row.ID, m.ServiceID)
	}
	return nil
}

// letGo lets go of a meeting at the service, which then deletes its
// recording. Nothing depends on the answer: a meeting not let go of is deleted
// by the service a week after it is ready.
func (s *Service) letGo(ctx context.Context, recordingID uuid.UUID, meetingID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.meetings.Release(ctx, meetingID); err != nil {
		s.log.Warn("could not let go of a meeting", "meeting_id", meetingID, "error", err)
		return
	}
	if err := s.store.ReleaseMeeting(ctx, recordingID); err != nil && !store.IsNotFound(err) {
		s.log.Warn("could not record letting go of a meeting", "meeting_id", meetingID, "error", err)
	}
}

// meetingMeta is what every version of a meeting's page says of the meeting:
// when it was held, and who was in it.
func (s *Service) meetingMeta(ctx context.Context, id uuid.UUID) map[string]any {
	m, err := s.store.GetMeeting(ctx, id)
	if err != nil {
		return nil
	}
	meta := map[string]any{}
	if m.StartedAt != nil {
		meta["meeting_started"] = m.StartedAt.UTC().Format(time.RFC3339)
	}
	if m.EndedAt != nil {
		meta["meeting_ended"] = m.EndedAt.UTC().Format(time.RFC3339)
	}
	var people []meet.Participant
	_ = json.Unmarshal(m.Participants, &people)
	names := []string{}
	seen := map[string]bool{}
	for _, p := range people {
		name := strings.Join(strings.Fields(p.Name), " ")
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if len(names) > 0 {
		meta["participants"] = names
	}
	return meta
}

// refusal is a meetings service's answer as the person asking is told it.
func refusal(err error, doing string) error {
	var e *meet.Error
	if !errors.As(err, &e) {
		return err
	}
	switch {
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden:
		return &Unavailable{Message: "The meetings service refused this CoDNA. Whoever runs it needs to check CODNA_MEET_TOKEN."}
	case e.Temporary():
		return &Unavailable{Message: fmt.Sprintf("The meetings service could not be reached to %s. Try again in a moment.", doing),
			RetryAfter: e.RetryAfter}
	case e.Message != "":
		return domain.Invalid("%s", e.Message)
	}
	return domain.Invalid("the meetings service would not %s (%d)", doing, e.Status)
}

func nameOf(actor domain.Actor) string {
	if n := strings.Join(strings.Fields(actor.Name), " "); n != "" {
		return n
	}
	if local, _, ok := strings.Cut(actor.Email, "@"); ok && local != "" {
		return local
	}
	return "Someone"
}

func speakerName(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	if s == "" {
		s = fmt.Sprintf("Speaker %d", n+1)
	}
	return s
}

// fileExt is a file's extension, when it is a plain one.
func fileExt(p string) string {
	ext := strings.ToLower(path.Ext(p))
	if len(ext) < 2 || len(ext) > 6 {
		return ""
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return ext
}

func nonNil(p []meet.Participant) []meet.Participant {
	if p == nil {
		return []meet.Participant{}
	}
	return p
}
