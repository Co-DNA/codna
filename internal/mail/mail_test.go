package mail_test

import (
	"context"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/mail/mailtest"
)

func TestSettingsAreReadFromAURLAndAnAddress(t *testing.T) {
	for _, c := range []struct {
		url, from string
		want      string // host:port tls user, or the error's start
	}{
		{"", "", "none"},
		{"smtp://resend:re_key@smtp.resend.com:587", "no-reply@codna.me", "smtp.resend.com:587 false resend"},
		{"smtps://u:p@mail.example.com", "CoDNA <no-reply@example.com>", "mail.example.com:465 true u"},
		{"smtp://mail.example.com", "a@example.com", "mail.example.com:587 false "},
		{"smtp://u:p@mail.example.com", "", "CODNA_SMTP_URL needs CODNA_MAIL_FROM"},
		{"", "a@example.com", "CODNA_MAIL_FROM needs CODNA_SMTP_URL"},
		{"https://u:secret@mail.example.com", "a@example.com", "CODNA_SMTP_URL must be"},
		{"smtp://u:p@mail.example.com:99999", "a@example.com", "CODNA_SMTP_URL's port"},
		{"smtp://u:p@mail.example.com", "not an address", "CODNA_MAIL_FROM must be"},
	} {
		s, err := mail.Parse(c.url, c.from)
		var got string
		switch {
		case err != nil:
			got = err.Error()
			if strings.Contains(got, "secret") || strings.Contains(got, ":p@") {
				t.Errorf("%q: the error holds the password: %s", c.url, got)
			}
		case s == nil:
			got = "none"
		default:
			got = fmt.Sprintf("%s:%d %v %s", s.Host, s.Port, s.ImplicitTLS, s.Username)
		}
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("Parse(%q, %q) = %q, want %q", c.url, c.from, got, c.want)
		}
	}
}

// A message goes to one person, from the instance's address under the name
// it is given, with Reply-To, a subject and body in UTF-8, and a header that
// keeps out-of-office replies away.
func TestAMessageIsSentAsWritten(t *testing.T) {
	srv := mailtest.Start(t)
	s, err := mail.Parse(srv.URL(), "no-reply@codna.me")
	if err != nil {
		t.Fatal(err)
	}
	err = mail.New(*s).Send(context.Background(), mail.Message{
		FromName: "Medspace via CoDNA",
		To:       netmail.Address{Name: "Dana Doe", Address: "dana@medspace.ge"},
		ReplyTo:  &netmail.Address{Name: "Olive Owner", Address: "olive@medspace.ge"},
		Subject:  "Runbooks to review\r\nBcc: everyone@example.com",
		Body:     "Two runbooks changed — please look.\nhttps://medspace.codna.me/automations/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := srv.Messages()
	if len(got) != 1 {
		t.Fatalf("sent %d messages, want 1", len(got))
	}
	m := got[0]
	if m.Auth != "\x00user\x00password" || !strings.Contains(m.From, "<no-reply@codna.me>") ||
		len(m.To) != 1 || !strings.Contains(m.To[0], "<dana@medspace.ge>") {
		t.Errorf("envelope = %+v", m)
	}
	msg, err := netmail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		t.Fatal(err)
	}
	from, _ := netmail.ParseAddress(msg.Header.Get("From"))
	reply, _ := netmail.ParseAddress(msg.Header.Get("Reply-To"))
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if from == nil || from.Name != "Medspace via CoDNA" || from.Address != "no-reply@codna.me" ||
		reply == nil || reply.Address != "olive@medspace.ge" ||
		msg.Header.Get("Auto-Submitted") != "auto-generated" || msg.Header.Get("Bcc") != "" ||
		subject != "Runbooks to review Bcc: everyone@example.com" {
		t.Errorf("headers = %v (subject %q)", msg.Header, subject)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if !strings.Contains(string(body), "Two runbooks changed — please look.\r\nhttps://") {
		t.Errorf("body = %q", body)
	}
}

// A 5xx is the server's final word; a 4xx, or no server at all, may pass.
// Neither says the password.
func TestARefusalSaysWhetherTryingAgainCouldHelp(t *testing.T) {
	srv := mailtest.Start(t)
	s, _ := mail.Parse(strings.Replace(srv.URL(), ":password@", ":hunter2@", 1), "no-reply@codna.me")
	send := func() error {
		return mail.New(*s).Send(context.Background(), mail.Message{To: netmail.Address{Address: "dana@medspace.ge"}, Subject: "x", Body: "x"})
	}
	srv.Reject(550)
	if err := send(); err == nil || !mail.Permanent(err) || !strings.Contains(err.Error(), "550") {
		t.Errorf("a 550 = %v, want a permanent refusal", err)
	}
	srv.Reject(451)
	if err := send(); err == nil || mail.Permanent(err) {
		t.Errorf("a 451 = %v, want one to try again", err)
	}
	srv.Close()
	err := send()
	if err == nil || mail.Permanent(err) || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("no server = %v, want one to try again, without the password", err)
	}
}
