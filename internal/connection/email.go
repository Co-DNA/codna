package connection

import (
	"context"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Email to the instance's members is the second way an automation reaches
// outside CoDNA (docs/adr/0023). A script names whom -- a member's address,
// "me" or "group:slug" -- and gives a subject and a plain-text body; the run
// checks it, writes one email per recipient in its transaction, and the outbox
// sends each after it commits, through the instance's own mail settings.

// EventEmail sends one email, after the run that wrote it commits. Its subject
// is the email.
const EventEmail = "automation.email"

// Limits on what an automation emails.
const (
	// MaxEmailsPerDay is how many an automation may send over 24 hours,
	// across all its runs.
	MaxEmailsPerDay = 100
	// MaxEmailBodyBytes bounds the script's body; the footer is added to it.
	MaxEmailBodyBytes = 32 << 10
	// maxSubjectRunes keeps a subject a subject.
	maxSubjectRunes = 200
)

// WithMail gives the service the instance's mail settings (mail.Parse): with
// none, email cannot be switched on.
func WithMail(s *mail.Settings) Option { return func(svc *Service) { svc.mail = s } }

// EmailReady says whether this instance has mail settings, without which
// email cannot be switched on.
func (s *Service) EmailReady() bool { return s.mail != nil }

// EmailRefused says why a run may not email now, or "": email switched off,
// or no mail settings to send it with.
func (s *Service) EmailRefused(ctx context.Context) string {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return "could not read what this instance allows"
	}
	if !caps.Email {
		return "this instance has email switched off"
	}
	if !s.EmailReady() {
		return "this instance has no mail settings to send email with"
	}
	return ""
}

// CheckEmail says what is wrong with a subject and body, or "".
func CheckEmail(subject, body string) string {
	switch {
	case strings.TrimSpace(subject) == "":
		return "an email needs a subject"
	case utf8.RuneCountInString(subject) > maxSubjectRunes:
		return fmt.Sprintf("a subject is at most %d characters", maxSubjectRunes)
	case strings.ContainsAny(subject, "\r\n"):
		return "a subject is one line"
	case strings.TrimSpace(body) == "":
		return "an email needs a body"
	case len(body) > MaxEmailBodyBytes:
		return fmt.Sprintf("a body is at most %d KB", MaxEmailBodyBytes>>10)
	}
	return ""
}

// Recipient is one member an email goes to.
type Recipient struct {
	ID      uuid.UUID
	Name    string
	Address string
}

// SentToday is how many emails an automation's runs wrote over the last 24
// hours, which MaxEmailsPerDay bounds.
func (s *Service) SentToday(ctx context.Context, automationID uuid.UUID, now func() time.Time) (int, error) {
	n, err := s.store.AutomationEmailsSince(ctx, sqlcgen.AutomationEmailsSinceParams{
		AutomationID: automationID, Since: now().Add(-24 * time.Hour),
	})
	if err != nil {
		return 0, fmt.Errorf("count the emails it sent: %w", err)
	}
	return int(n), nil
}

// QueueEmail records one email per recipient and the events that will send
// them, in the run's transaction (q), so a run that rolls back emails nobody.
func QueueEmail(ctx context.Context, q *sqlcgen.Queries, automationID, runID uuid.UUID, index int, to []Recipient, subject, body string) error {
	for _, r := range to {
		id, recipient := domain.NewID(), r.ID
		if err := q.CreateAutomationEmail(ctx, sqlcgen.CreateAutomationEmailParams{
			ID: id, AutomationID: automationID, RunID: runID, ActionIndex: int32(index),
			RecipientID: &recipient, Address: r.Address, Subject: subject, Body: body,
		}); err != nil {
			return fmt.Errorf("queue the email: %w", err)
		}
		if _, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: EventEmail, SubjectType: "email", SubjectID: &id,
			Payload: outboxPayload(ctx),
		}); err != nil {
			return err
		}
	}
	return nil
}

// EmailDeliverer is the outbox consumer that sends automations' email. One
// the mail server may take later is tried again with the outbox's backoff;
// one refused, or still failing on the last attempt, is recorded as failed
// with why.
type EmailDeliverer struct {
	store       *store.Store
	svc         *Service
	sender      *mail.Sender
	org         string
	publicURL   string
	log         *slog.Logger
	maxAttempts int32
}

// EmailOption configures an EmailDeliverer.
type EmailOption func(*EmailDeliverer)

// EmailLogger logs emails that fail.
func EmailLogger(l *slog.Logger) EmailOption { return func(d *EmailDeliverer) { d.log = l } }

// EmailMaxAttempts matches the outbox worker's, so the last attempt is known.
func EmailMaxAttempts(n int32) EmailOption { return func(d *EmailDeliverer) { d.maxAttempts = n } }

// NewEmailDeliverer sends through sender, as org ("Medspace via CoDNA"), and
// links each email's automation at publicURL. A nil sender fails every email,
// saying there are no mail settings.
func NewEmailDeliverer(st *store.Store, svc *Service, sender *mail.Sender, org, publicURL string, opts ...EmailOption) *EmailDeliverer {
	d := &EmailDeliverer{
		store: st, svc: svc, sender: sender, org: org, publicURL: strings.TrimRight(publicURL, "/"),
		log: slog.Default(), maxAttempts: outbox.MaxAttempts,
	}
	for _, o := range opts {
		o(d)
	}
	return d
}

func (d *EmailDeliverer) Name() string { return "emails" }

func (d *EmailDeliverer) Handles(eventType string) bool { return eventType == EventEmail }

// Handle sends one email. Idempotent: one already finished is left.
func (d *EmailDeliverer) Handle(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	row, err := d.store.GetAutomationEmail(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		// Its automation was deleted, and the email with it.
		return nil
	}
	if err != nil {
		return fmt.Errorf("read email: %w", err)
	}
	if row.Status != StatusQueued {
		return nil
	}
	fail := func(reason string) error {
		return d.store.FinishAutomationEmail(ctx, sqlcgen.FinishAutomationEmailParams{
			ID: row.ID, Status: StatusFailed, Attempts: ev.Attempts, LastError: &reason,
		})
	}

	caps, err := d.svc.Capabilities(ctx)
	if err != nil {
		return err
	}
	if !caps.Email {
		return fail("email was switched off before it was sent")
	}
	if d.sender == nil {
		return fail("this instance has no mail settings to send email with")
	}
	if row.RecipientID == nil {
		return fail("its recipient left before it was sent")
	}
	to, err := d.store.GetUser(ctx, *row.RecipientID)
	if err != nil {
		return fmt.Errorf("read the recipient: %w", err)
	}
	if !to.IsActive || to.Kind != string(domain.KindPerson) {
		return fail("its recipient is no longer an active member")
	}
	a, err := d.store.GetAutomation(ctx, row.AutomationID)
	if err != nil {
		return fmt.Errorf("read the automation: %w", err)
	}
	owner, err := d.store.GetUser(ctx, a.OwnerID)
	if err != nil {
		return fmt.Errorf("read the automation's owner: %w", err)
	}

	err = d.sender.Send(ctx, mail.Message{
		FromName: d.org + " via CoDNA",
		To:       netmail.Address{Name: to.Name, Address: to.Email},
		ReplyTo:  &netmail.Address{Name: owner.Name, Address: owner.Email},
		Subject:  row.Subject,
		Body:     row.Body + d.footer(a.ID, a.Name, owner),
	})
	switch {
	case err == nil:
		return d.store.FinishAutomationEmail(ctx, sqlcgen.FinishAutomationEmailParams{
			ID: row.ID, Status: StatusDelivered, Attempts: ev.Attempts,
		})
	case mail.Permanent(err) || ev.Attempts >= d.maxAttempts:
		d.log.Warn("automation email failed", "email", row.ID, "reason", err.Error())
		return fail(err.Error())
	default:
		reason := err.Error()
		if err := d.store.AutomationEmailAttemptFailed(ctx, sqlcgen.AutomationEmailAttemptFailedParams{
			ID: row.ID, Attempts: ev.Attempts, LastError: &reason,
		}); err != nil {
			return err
		}
		// The outbox tries again later.
		return fmt.Errorf("email %s: %s", row.ID, reason)
	}
}

// footer says where an email came from: which automation, whose, and where
// to read it. Replies go to its owner.
func (d *EmailDeliverer) footer(id uuid.UUID, name string, owner sqlcgen.User) string {
	who := owner.Name
	if who == "" {
		who = owner.Email
	}
	var b strings.Builder
	b.WriteString("\n\n-- \n")
	fmt.Fprintf(&b, "Sent by the automation \"%s\", which %s set up in %s's CoDNA. Replying reaches %s.\n", name, who, d.org, who)
	if d.publicURL != "" {
		fmt.Fprintf(&b, "%s/automations/%s\n", d.publicURL, id)
	}
	return b.String()
}
