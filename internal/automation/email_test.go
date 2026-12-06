package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/mail/mailtest"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// emailing sets up what an email needs: a mail server on this machine, the
// instance's mail settings, email switched on or not, and a runner that
// emails through them.
func emailing(t *testing.T, switchedOn bool) (*automation.Runner, *connection.Service, *mailtest.Server) {
	t.Helper()
	srv := mailtest.Start(t)
	settings, err := mail.Parse(srv.URL(), "no-reply@codna.test")
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, nil, connection.WithMail(settings))
	if switchedOn {
		mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
		if _, err := conns.SetCapability(ctx(), mgmt, connection.CapEmail, true); err != nil {
			t.Fatal(err)
		}
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithConnections(conns))
	return r, conns, srv
}

// sendAll sends every email waiting in the outbox.
func sendAll(t *testing.T, conns *connection.Service, srv *mailtest.Server) {
	t.Helper()
	settings, _ := mail.Parse(srv.URL(), "no-reply@codna.test")
	w := outbox.New(st, []outbox.Consumer{
		connection.NewEmailDeliverer(st, conns, mail.New(*settings), "Acme", "https://acme.codna.test"),
	}, outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}
}

// group makes a group of these people.
func group(t *testing.T, slug string, members ...domain.Actor) {
	t.Helper()
	g, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: slug, Name: slug})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{GroupID: g.ID, UserID: m.ID}); err != nil {
			t.Fatal(err)
		}
	}
}

func scheduled() automation.Trigger {
	return automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()}
}

// A script emails a group: each member, after the run commits, from the
// instance under its name, replies going to the automation's owner, with a
// footer saying which automation sent it and where to read it.
func TestAScriptEmailsAGroupAfterItsRun(t *testing.T) {
	reset(t)
	dana, erin, frank := newActor(t, "dana"), newActor(t, "erin"), newActor(t, "frank")
	group(t, "ops", dana, erin)
	r, conns, srv := emailing(t, true)
	a := register(t, dana, automation.Input{Name: "Weekly runbooks", Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) {
			actions.email('group:ops', 'Runbooks to review', 'Two runbooks changed this week.')
		}`})

	run, err := r.Run(ctx(), a, scheduled())
	if err != nil {
		t.Fatal(err)
	}
	act := run.Actions[0]
	if run.Status != automation.StatusOK || !act.Applied || act.Delivery == nil || act.Delivery.Status != "queued" {
		t.Fatalf("run = %s, action %+v", run.Status, act)
	}
	var to struct{ To []string }
	_ = json.Unmarshal(act.Payload, &to)
	if strings.Join(to.To, ",") != dana.Email+","+erin.Email && strings.Join(to.To, ",") != erin.Email+","+dana.Email {
		t.Errorf("the run says it emails %v", to.To)
	}
	if len(srv.Messages()) != 0 {
		t.Fatal("emailed before the outbox sent it")
	}

	sendAll(t, conns, srv)
	sent := srv.Messages()
	if len(sent) != 2 {
		t.Fatalf("sent %d, want one each to dana and erin", len(sent))
	}
	for _, m := range sent {
		if strings.Contains(m.To[0], frank.Email) {
			t.Error("frank, who is not in ops, was emailed")
		}
		if m.Header("From") != `"Acme via CoDNA" <no-reply@codna.test>` || !strings.Contains(m.Header("Reply-To"), dana.Email) ||
			m.Header("Subject") != "Runbooks to review" {
			t.Errorf("headers: from %q, reply-to %q, subject %q", m.Header("From"), m.Header("Reply-To"), m.Header("Subject"))
		}
		body := m.Body()
		if !strings.HasPrefix(body, "Two runbooks changed this week.") || !strings.Contains(body, `the automation "Weekly runbooks"`) ||
			!strings.Contains(body, "https://acme.codna.test/automations/"+a.ID.String()) {
			t.Errorf("body = %q", body)
		}
	}
	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != "delivered" {
		t.Errorf("the run's record says %+v, want delivered", d)
	}
}

// An email about a document goes only to those who can read it, as a
// notification does; to nobody who can, it is refused.
func TestAnEmailAboutADocumentGoesOnlyToThoseWhoCanReadIt(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	group(t, "ops", dana, erin)
	private := newDoc(t, dana, "Salary review")
	r, _, _ := emailing(t, true)
	a := register(t, dana, automation.Input{Script: `export default function ({ doc, actions }) {
		actions.email('group:ops', doc.title + ' changed', 'See ' + doc.address)
		actions.email('` + erin.Email + `', 'For you', 'See ' + doc.address)
	}`})

	run, err := r.Run(ctx(), a, automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &private, Actor: &dana})
	if err != nil {
		t.Fatal(err)
	}
	var to struct{ To []string }
	_ = json.Unmarshal(run.Actions[0].Payload, &to)
	if !run.Actions[0].Applied || len(to.To) != 1 || to.To[0] != dana.Email {
		t.Errorf("to ops about a private page: %+v (to %v), want dana only", run.Actions[0], to.To)
	}
	if run.Actions[1].Applied || !strings.Contains(run.Actions[1].Reason, "can read") {
		t.Errorf("to erin, who cannot read it: %+v", run.Actions[1])
	}

	// Shared with erin, it reaches her.
	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{private.ID.String()}, Recipient: erin.Email, Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}
	run, err = r.Run(ctx(), a, automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &private, Actor: &dana})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Actions[1].Applied {
		t.Errorf("to erin once she can read it: %+v", run.Actions[1])
	}
}

// An email to those the run shares the page with first goes to them: the
// share is made before it is sent. A dry run says so too.
func TestAnEmailAfterAShareInTheSameRunGoesToThoseGivenThePage(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	group(t, "ops", erin)
	doc := newDoc(t, dana, "Runbook")
	r, conns, srv := emailing(t, true)
	a := register(t, dana, automation.Input{Script: `export default function ({ doc, actions }) {
		actions.email('group:ops', 'Before the share', 'See ' + doc.address)
		actions.share('group:ops', 'read')
		actions.email('group:ops', 'After the share', 'See ' + doc.address)
	}`})

	res, err := r.RunNow(ctx(), a, automation.ManualRun{Document: doc.ID.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	acts := res.Outcomes[0].Actions
	if acts[0].WouldApply || !strings.Contains(acts[0].Reason, "can read") || !acts[1].WouldApply ||
		!acts[2].WouldApply || !strings.Contains(string(acts[2].Payload), erin.Email) {
		t.Errorf("dry run = %+v", acts)
	}

	run, err := r.Run(ctx(), a, automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || run.Actions[0].Applied || !run.Actions[1].Applied || !run.Actions[2].Applied {
		t.Fatalf("run = %s (%s), actions %+v", run.Status, run.Error, run.Actions)
	}
	sendAll(t, conns, srv)
	if sent := srv.Messages(); len(sent) != 1 || !strings.Contains(sent[0].To[0], erin.Email) || sent[0].Header("Subject") != "After the share" {
		t.Errorf("sent %+v, want erin emailed once, after the share", sent)
	}
}

// What cannot be sent is refused, and the run's other actions go ahead:
// email switched off, a missing subject, nobody by that address, someone who
// left, and the automation's daily limit.
func TestAnEmailIsRefusedWhatCannotGo(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	gone := newActor(t, "gone")
	if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: gone.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}

	off, _, _ := emailing(t, false)
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) { actions.email('me', 'Hello', 'Body') }`})
	run, err := off.Run(ctx(), a, scheduled())
	if err != nil {
		t.Fatal(err)
	}
	if run.Actions[0].Applied || run.Actions[0].Reason != "this instance has email switched off" {
		t.Errorf("switched off: %+v", run.Actions[0])
	}

	r, _, _ := emailing(t, true)
	b := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) {
			actions.email('me', '', 'No subject')
			actions.email('nobody@codna.test', 'Hello', 'Body')
			actions.email('` + gone.Email + `', 'Hello', 'Body')
			actions.email('me', 'Hello', 'Body')
		}`})
	run, err = r.Run(ctx(), b, scheduled())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"an email needs a subject", "nobody@codna.test", "is not an active member", ""}
	for i, w := range want {
		act := run.Actions[i]
		if w == "" {
			if !act.Applied {
				t.Errorf("action %d: %+v, want it sent", i, act)
			}
			continue
		}
		if act.Applied || !strings.Contains(act.Reason, w) {
			t.Errorf("action %d: %+v, want refused with %q", i, act, w)
		}
	}

	// The daily limit counts what its runs sent over 24 hours, and this
	// run's earlier emails.
	group(t, "pair", dana, erin)
	c := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) {
			actions.email('me', 'One', 'Body')
			actions.email('group:pair', 'Two', 'Body')
		}`})
	for i := 0; i < connection.MaxEmailsPerDay-2; i++ {
		recipient := dana.ID
		if err := st.CreateAutomationEmail(ctx(), sqlcgen.CreateAutomationEmailParams{
			ID: domain.NewID(), AutomationID: c.ID, RunID: domain.NewID(), RecipientID: &recipient,
			Address: dana.Email, Subject: "x", Body: "x",
		}); err != nil {
			t.Fatal(err)
		}
	}
	run, err = r.Run(ctx(), c, scheduled())
	if err != nil {
		t.Fatal(err)
	}
	if !run.Actions[0].Applied || run.Actions[1].Applied || !strings.Contains(run.Actions[1].Reason, "at most 100 emails a day") {
		t.Errorf("at the limit: %+v", run.Actions)
	}
}

// A dry run says whom it would email, and emails nobody.
func TestADryRunSaysWhomItWouldEmail(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r, conns, srv := emailing(t, true)
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) { actions.email('me', 'Hello', 'Body') }`})
	res, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 || len(res.Outcomes[0].Actions) != 1 {
		t.Fatalf("dry run = %+v", res)
	}
	if act := res.Outcomes[0].Actions[0]; !act.WouldApply || !strings.Contains(string(act.Payload), dana.Email) {
		t.Fatalf("dry run = %+v", act)
	}
	sendAll(t, conns, srv)
	if len(srv.Messages()) != 0 {
		t.Error("a dry run emailed")
	}
}

// One the mail server refuses for good is failed with its words; the run's
// record says so.
func TestAnEmailTheServerRefusesIsRecordedAsFailed(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r, conns, srv := emailing(t, true)
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) { actions.email('me', 'Hello', 'Body') }`})
	if _, err := r.Run(ctx(), a, scheduled()); err != nil {
		t.Fatal(err)
	}
	srv.Reject(550)
	sendAll(t, conns, srv)
	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != "failed" || !strings.Contains(d.Error, "550") {
		t.Errorf("the run's record says %+v, want failed with the server's 550", d)
	}
}
