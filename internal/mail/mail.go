// Package mail sends the email automations propose (docs/adr/0023): plain
// text, one recipient a message, through the mail server CODNA_SMTP_URL names.
// The core sends no other email; people's set-password and sign-in mail is the
// identity provider's.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Settings are where mail goes out and whom it is from.
type Settings struct {
	Host string
	Port int
	// ImplicitTLS is smtps: TLS from the first byte, usually on 465. Without
	// it the server must offer STARTTLS, unless it is on this machine.
	ImplicitTLS bool
	Username    string
	Password    string
	// From is the address mail comes from. Its name, if it has one, is
	// replaced by each message's.
	From *mail.Address
}

// Parse reads CODNA_SMTP_URL and CODNA_MAIL_FROM. Neither set is no mail,
// and nil settings; one without the other is a mistake.
func Parse(rawURL, from string) (*Settings, error) {
	rawURL, from = strings.TrimSpace(rawURL), strings.TrimSpace(from)
	if rawURL == "" && from == "" {
		return nil, nil
	}
	if rawURL == "" {
		return nil, errors.New("CODNA_MAIL_FROM needs CODNA_SMTP_URL: the server mail goes out through")
	}
	if from == "" {
		return nil, errors.New("CODNA_SMTP_URL needs CODNA_MAIL_FROM: the address mail comes from")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "smtp" && u.Scheme != "smtps") {
		// Never the value: it holds a password.
		return nil, errors.New("CODNA_SMTP_URL must be smtp://user:password@host:587 or smtps://user:password@host:465")
	}
	s := &Settings{Host: u.Hostname(), ImplicitTLS: u.Scheme == "smtps", Port: 587}
	if s.ImplicitTLS {
		s.Port = 465
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("CODNA_SMTP_URL's port must be 1 to 65535")
		}
		s.Port = n
	}
	if u.User != nil {
		s.Username = u.User.Username()
		s.Password, _ = u.User.Password()
	}
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return nil, errors.New("CODNA_MAIL_FROM must be an address, such as no-reply@example.com")
	}
	s.From = addr
	return s, nil
}

// Message is one email to one person.
type Message struct {
	// FromName is shown with Settings.From: "Medspace via CoDNA".
	FromName string
	To       mail.Address
	ReplyTo  *mail.Address
	Subject  string
	Body     string
}

// Error is why a message was not sent, in words that never hold the
// password, and whether trying again could help.
type Error struct {
	Msg       string
	Permanent bool
}

func (e *Error) Error() string { return e.Msg }

// Permanent says the server gave its final word: trying again cannot help.
func Permanent(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Permanent
}

// Sender sends through one server.
type Sender struct {
	s Settings
	// tlsConfig is for tests, whose servers have their own certificates.
	tlsConfig *tls.Config
	now       func() time.Time
}

// Option configures a Sender.
type Option func(*Sender)

// WithTLSConfig trusts what a test's server presents.
func WithTLSConfig(c *tls.Config) Option { return func(s *Sender) { s.tlsConfig = c } }

// New makes a sender for settings Parse gave.
func New(s Settings, opts ...Option) *Sender {
	out := &Sender{s: s, now: time.Now}
	for _, o := range opts {
		o(out)
	}
	return out
}

// Timeout bounds one message, from connecting to the server's answer.
const Timeout = 30 * time.Second

// Send sends one message.
func (s *Sender) Send(ctx context.Context, m Message) error {
	msg := s.compose(m)

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	addr := net.JoinHostPort(s.s.Host, strconv.Itoa(s.s.Port))
	dialer := &net.Dialer{Deadline: deadline}
	var conn net.Conn
	var err error
	if s.s.ImplicitTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: s.tls()}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return &Error{Msg: "could not reach the mail server " + s.s.Host + ": " + lastPart(err)}
	}
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, s.s.Host)
	if err != nil {
		conn.Close()
		return smtpError("greeting", err)
	}
	defer c.Close()

	if err := c.Hello(helloName(s.s.From.Address)); err != nil {
		return smtpError("EHLO", err)
	}
	if !s.s.ImplicitTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(s.tls()); err != nil {
				return smtpError("STARTTLS", err)
			}
		} else if !loopback(s.s.Host) {
			return &Error{Msg: "the mail server " + s.s.Host + " does not offer STARTTLS; use smtps:// or another server", Permanent: true}
		}
	}
	if s.s.Username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return &Error{Msg: "the mail server " + s.s.Host + " does not offer AUTH", Permanent: true}
		}
		// PlainAuth itself refuses to send the password over a connection
		// that is neither TLS nor to this machine.
		if err := c.Auth(smtp.PlainAuth("", s.s.Username, s.s.Password, s.s.Host)); err != nil {
			return smtpError("AUTH", err)
		}
	}
	if err := c.Mail(s.s.From.Address); err != nil {
		return smtpError("MAIL FROM", err)
	}
	if err := c.Rcpt(m.To.Address); err != nil {
		return smtpError("RCPT TO", err)
	}
	w, err := c.Data()
	if err != nil {
		return smtpError("DATA", err)
	}
	if _, err := w.Write(msg); err != nil {
		return smtpError("DATA", err)
	}
	if err := w.Close(); err != nil {
		return smtpError("DATA", err)
	}
	_ = c.Quit()
	return nil
}

func (s *Sender) tls() *tls.Config {
	if s.tlsConfig != nil {
		return s.tlsConfig
	}
	return &tls.Config{ServerName: s.s.Host, MinVersion: tls.VersionTLS12}
}

// compose writes the whole message: headers, then the body as UTF-8 in
// quoted-printable, which every client reads.
func (s *Sender) compose(m Message) []byte {
	from := mail.Address{Name: m.FromName, Address: s.s.From.Address}
	var b bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	header("From", from.String())
	header("To", m.To.String())
	if m.ReplyTo != nil {
		header("Reply-To", m.ReplyTo.String())
	}
	header("Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject)))
	header("Date", s.now().Format(time.RFC1123Z))
	header("Message-ID", messageID(s.s.From.Address))
	// Sent by a program: an out-of-office reply should not answer it.
	header("Auto-Submitted", "auto-generated")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	body := strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(body))
	_ = qp.Close()
	return b.Bytes()
}

// oneLine keeps a header on one line, whatever it was given.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func messageID(from string) string {
	var r [12]byte
	_, _ = rand.Read(r[:])
	return "<codna." + hex.EncodeToString(r[:]) + "@" + helloName(from) + ">"
}

// helloName is the domain mail comes from, which names this client to the
// server.
func helloName(from string) string {
	if _, d, ok := strings.Cut(from, "@"); ok && d != "" {
		return d
	}
	return "localhost"
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// smtpError says which step failed and whether trying again could help: a
// 5xx is the server's final word, a 4xx or a dropped connection is not.
func smtpError(step string, err error) error {
	var tp *textproto.Error
	if errors.As(err, &tp) {
		return &Error{Msg: fmt.Sprintf("the mail server refused %s: %d %s", step, tp.Code, tp.Msg), Permanent: tp.Code >= 500}
	}
	return &Error{Msg: step + ": " + lastPart(err)}
}

// lastPart is the end of an error, which says what went wrong without the
// operation and address Go puts first.
func lastPart(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	return msg
}
