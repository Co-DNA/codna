// Package mailtest is a mail server for tests: just enough SMTP for net/smtp
// -- EHLO, AUTH PLAIN, MAIL, RCPT, DATA, QUIT -- on this machine, keeping
// what it is sent. It offers no STARTTLS, which a server on this machine need
// not.
package mailtest

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
)

// Server is one test's mail server.
type Server struct {
	ln net.Listener

	mu     sync.Mutex
	sent   []Message
	reject int
}

// Message is what the server was sent once.
type Message struct {
	// Auth is the AUTH PLAIN credentials, "\x00user\x00password".
	Auth string
	From string
	To   []string
	// Data is the message as sent, headers and body.
	Data string
}

// Header is one of the message's headers, decoded.
func (m Message) Header(name string) string {
	msg, err := mail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		return ""
	}
	v, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get(name))
	return v
}

// Body is the message's body, decoded.
func (m Message) Body() string {
	msg, err := mail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		return ""
	}
	raw, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// Start serves until the test ends.
func Start(t testing.TB) *Server {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// URL is CODNA_SMTP_URL for this server, with a username and password.
func (s *Server) URL() string {
	return fmt.Sprintf("smtp://user:password@127.0.0.1:%d", s.ln.Addr().(*net.TCPAddr).Port)
}

// Reject answers every RCPT with code, or accepts them again with 0.
func (s *Server) Reject(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reject = code
}

// Close stops the server, so sending finds nobody there.
func (s *Server) Close() { s.ln.Close() }

// Messages is everything sent so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.sent...)
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	say := func(line string) { fmt.Fprintf(conn, "%s\r\n", line) }
	say("220 mailtest ESMTP")
	var m Message
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch strings.ToUpper(strings.SplitN(line, " ", 2)[0]) {
		case "EHLO", "HELO":
			say("250-mailtest")
			say("250-AUTH PLAIN")
			say("250 8BITMIME")
		case "AUTH":
			if parts := strings.Fields(line); len(parts) == 3 {
				raw, _ := base64.StdEncoding.DecodeString(parts[2])
				m.Auth = string(raw)
			}
			say("235 2.7.0 accepted")
		case "MAIL":
			m.From = line
			say("250 ok")
		case "RCPT":
			s.mu.Lock()
			reject := s.reject
			s.mu.Unlock()
			if reject != 0 {
				say(fmt.Sprintf("%d not now", reject))
				continue
			}
			m.To = append(m.To, line)
			say("250 ok")
		case "DATA":
			say("354 go ahead")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			m.Data = data.String()
			s.mu.Lock()
			s.sent = append(s.sent, m)
			s.mu.Unlock()
			m = Message{}
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}
