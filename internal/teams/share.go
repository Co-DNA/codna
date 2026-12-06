package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A filed recording is shared, to read, with the people invited to the
// meeting who have an account here (docs/adr/0066). The page stays its
// owner's: the share is made in their name, says why, and they are told with
// whom, so they can take any of it back. Filing never waits for this: a
// recording is shared on the run it is filed in, or, when Microsoft does not
// give the invitation, on a later one.

const (
	// ReasonInvited is the reason such a grant carries.
	ReasonInvited = "meeting_invite"
	// NotifyShared tells a recording's owner whom it was shared with.
	NotifyShared = "teams.recording_shared"
	// maxInvited bounds how many people one recording is shared with. An
	// invitation longer than this is a company meeting, and its organiser
	// shares it with Everyone if that is what they want.
	maxInvited = 200
)

// errNothingToShare says a recording has nothing left to share: its page is
// gone, or its owner is.
var errNothingToShare = errors.New("teams: nothing to share")

// shareDue shares the filed recordings that are due with the people invited
// to their meetings.
func (s *Service) shareDue(ctx context.Context) (int, error) {
	if s.sharing == nil {
		return 0, nil
	}
	rows, err := s.store.DueTeamsShares(ctx, batch)
	if err != nil {
		return 0, fmt.Errorf("list recordings to share: %w", err)
	}
	shared := 0
	for _, row := range rows {
		if ctx.Err() != nil {
			return shared, ctx.Err()
		}
		r := fetched(sqlcgen.TeamsRecording{GraphID: row.GraphID, MsUserID: row.MsUserID, MeetingID: row.MeetingID,
			ContentUrl: row.ContentUrl, Subject: row.Subject, RecordedAt: row.RecordedAt, EndedAt: row.EndedAt,
			Status: row.Status, UserID: row.UserID, RecordingID: row.RecordingID, Attempts: row.Attempts,
			LastError: row.LastError, NextTryAt: row.NextTryAt, ShareStatus: row.ShareStatus,
			ShareAttempts: row.ShareAttempts, ShareError: row.ShareError, SharedWith: row.SharedWith}, row.OrganiserEmail)
		t, ok := s.tenant(row.TenantID)
		if !ok {
			// Its tenant is no longer set up here: it waits, as a download does.
			continue
		}
		switch n, err := s.share(ctx, t.graph, r, row.DocumentID); {
		case errors.Is(err, errNothingToShare):
			_ = s.store.TeamsShareDropped(ctx, r.GraphID)
		case err != nil:
			s.log.Warn("teams recording not shared", "id", ShortID(r.GraphID), "error", err)
			msg := trim(err.Error())
			_ = s.store.TeamsShareTrouble(ctx, sqlcgen.TeamsShareTroubleParams{
				GraphID: r.GraphID, ShareError: &msg, ShareNextAt: ptr(s.now().Add(backoff(r.shareAttempts))),
				MaxAttempts: maxAttempts})
		default:
			shared++
			s.log.Info("teams recording shared", "id", ShortID(r.GraphID), "people", n)
		}
	}
	return shared, nil
}

// share gives the people invited to one recording's meeting the page to
// read, and tells its owner. It says how many people can now read it.
func (s *Service) share(ctx context.Context, g *Graph, r Fetched, documentID *uuid.UUID) (int, error) {
	if documentID == nil || r.MeetingID == "" {
		return 0, errNothingToShare
	}
	doc, err := s.store.GetDocument(ctx, *documentID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && doc.DeletedAt != nil) {
		return 0, errNothingToShare
	}
	if err != nil {
		return 0, err
	}
	owner, err := s.store.GetUser(ctx, doc.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!owner.IsActive || owner.Kind != "person")) {
		return 0, errNothingToShare
	}
	if err != nil {
		return 0, err
	}
	invited, err := g.Invited(ctx, r.msUserID, r.MeetingID)
	if err != nil {
		return 0, fmt.Errorf("read the invitation: %w", err)
	}
	var addresses, ids []string
	for _, in := range invited {
		if in.Address != "" {
			addresses = append(addresses, in.Address)
		}
		if in.MsUserID != "" {
			ids = append(ids, in.MsUserID)
		}
	}
	// Never nil: an empty invitation matches nobody, not everybody.
	if addresses == nil {
		addresses = []string{}
	}
	if ids == nil {
		ids = []string{}
	}
	accounts, err := s.store.TeamsInvitedAccounts(ctx, sqlcgen.TeamsInvitedAccountsParams{Addresses: addresses, MsUserIds: ids})
	if err != nil {
		return 0, fmt.Errorf("find the people invited: %w", err)
	}
	if len(accounts) > maxInvited+1 {
		return 0, fmt.Errorf("%d people were invited, more than the %d a recording is shared with", len(accounts), maxInvited)
	}
	actor := domain.Actor{ID: owner.ID, Email: owner.Email, Name: owner.Name}
	type person struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	people := []person{}
	for _, u := range accounts {
		if u.ID == owner.ID {
			continue
		}
		res, err := s.sharing.Share(ctx, actor, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: u.ID.String(),
			Permission: domain.PermissionRead, Reason: ReasonInvited})
		if err != nil {
			return 0, fmt.Errorf("share with %s: %w", u.Email, err)
		}
		for _, sk := range res.Skipped {
			// Someone who already holds it by a grant of their own is as
			// well off; anything else is tried again.
			if sk.Reason != sharing.ReasonAlreadyHasAccess {
				return 0, fmt.Errorf("share with %s: %s", u.Email, sk.Reason)
			}
		}
		people = append(people, person{Name: u.Name, Email: u.Email})
	}
	addr := domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}
	payload, err := json.Marshal(map[string]any{
		"document": map[string]any{"id": doc.ID, "title": doc.Title, "address": addr.String()},
		"people":   people, "count": len(people),
	})
	if err != nil {
		return 0, err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.TeamsRecordingShared(ctx, sqlcgen.TeamsRecordingSharedParams{
			GraphID: r.GraphID, SharedWith: int32(len(people))}); err != nil {
			return err
		}
		if len(people) == 0 {
			// Nobody invited has an account: nothing happened that the
			// owner needs telling.
			return nil
		}
		_, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: owner.ID, Type: NotifyShared,
			SubjectType: "document", SubjectID: &doc.ID, Payload: payload})
		return err
	})
	return len(people), err
}

func ptr[T any](v T) *T { return &v }
