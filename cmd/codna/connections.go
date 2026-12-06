package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/secrets"
)

// connectionsCmd makes, changes and removes the connections automations post
// to (docs/adr/0023), from the host: what the console does for a hosted
// instance. A URL and a header's value are secrets, so they come from a
// prompt, or a line each on standard input -- never from a flag, which the
// shell's history and every process listing would keep.
func connectionsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("connections "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		list, err := svc.List(ctx, m.actor)
		if err != nil {
			return err
		}
		health, err := svc.Health(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			type withHealth struct {
				connection.Connection
				Deliveries connection.Health
			}
			out := make([]withHealth, 0, len(list))
			for _, c := range list {
				out = append(out, withHealth{c, health[c.ID]})
			}
			return printJSON(out)
		}
		tw := table()
		fmt.Fprintln(tw, "NAME\tKIND\tPOSTS TO\tHEADER\tON\tSHARED WITH\tLAST 7 DAYS\tLAST FAILURE\tDESCRIPTION\t")
		for _, c := range list {
			h := health[c.ID]
			header := dash(c.HeaderName)
			if c.Signature != "" {
				header = "checks " + c.Signature
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", c.Ref, c.Kind, c.Host, header, onWord(c),
				sharedWith(c), counted(h), lastFailure(h), c.Description)
		}
		return tw.Flush()

	case "add":
		kind := flags.String("kind", connection.KindWebhook, "webhook, slack, teams (a Teams workflow's URL), or claude-routine, whose token is asked for, to post to; http or postgres, a source scripts read; jira, a Jira site, whose email and API token are asked for; incoming, an address other apps send to")
		header := flags.String("header", "", "a header to send with each post; its value is asked for")
		description := flags.String("description", "", "what it is for, and what it expects, for the people and agents who use it")
		example := flags.String("example", "", "a payload it takes, as JSON")
		disabled := flags.Bool("disabled", false, "make it switched off")
		signature := flags.String("signature", "", "incoming: check requests' signatures, github, stripe, standard-webhooks or hmac-sha256; the app's secret is asked for")
		signatureHeader := flags.String("signature-header", "", "incoming, with hmac-sha256: the header the signature comes in")
		methods := flags.String("methods", "", "http or jira: the methods scripts may send it with actions.call, such as POST,PATCH; none by default, so it is only read")
		plain := plainHeaderFlag(flags)
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		in := newSecretReader()
		prompt := "URL to post to"
		switch *kind {
		case connection.KindHTTP:
			prompt = "URL to read from"
		case connection.KindPostgres:
			prompt = "connection URL (postgres://user:password@host:5432/db)"
		case connection.KindJira:
			prompt = "Jira site (your-team.atlassian.net)"
		}
		var url string
		if *kind != connection.KindIncoming {
			// An incoming connection's address is made by CoDNA (adr/0027).
			if url, err = in.read(prompt); err != nil {
				return err
			}
		}
		var value, signingSecret string
		if *signature != "" {
			if signingSecret, err = in.read("the app's signing secret"); err != nil {
				return err
			}
		}
		var email, token string
		switch {
		case *kind == connection.KindJira:
			if email, err = in.read("Atlassian account's email"); err != nil {
				return err
			}
			if token, err = in.read("its API token"); err != nil {
				return err
			}
		case *kind == connection.KindClaudeRoutine:
			if value, err = in.read("routine's token"); err != nil {
				return err
			}
		case *header != "":
			if value, err = in.read(*header + " header's value"); err != nil {
				return err
			}
		}
		enabled := !*disabled
		c, err := svc.Create(ctx, m.actor, connection.Input{
			Name: flags.Arg(0), Kind: *kind, URL: url, HeaderName: *header, HeaderValue: value,
			Description: *description, Example: *example, Enabled: &enabled,
			Signature: *signature, SignatureHeader: *signatureHeader, SignatureSecret: signingSecret,
			Methods: splitComma(*methods), PlainHeaders: plain.headers, Email: email, Token: token,
		})
		if err != nil {
			return err
		}
		switch {
		case c.Kind == connection.KindIncoming:
			fmt.Printf("Made %s. Other apps send to %s\nAn automation listens to it with %s\n", c.Name, c.Address, c.Call())
		case connection.IsSource(c.Kind):
			fmt.Printf("Made %s, reading from %s. Scripts read it as %s\n", c.Name, c.Host, c.Call())
		default:
			fmt.Printf("Made %s, posting to %s. Scripts call it as %s\n", c.Name, c.Host, c.Call())
		}
		return nil

	case "change":
		newURL := flags.Bool("url", false, "give it a new URL, which is asked for")
		header := flags.String("header", "", "send this header, whose value is asked for")
		noHeader := flags.Bool("no-header", false, "send no header")
		token := flags.Bool("token", false, "give a Claude routine its new token, which is asked for")
		address := flags.Bool("address", false, "give an incoming connection a new address; the old one stops at once")
		signature := flags.String("signature", "", "incoming: check this signature instead, github, stripe, standard-webhooks or hmac-sha256; the app's secret is asked for")
		signatureHeader := flags.String("signature-header", "", "incoming, with hmac-sha256: the header the signature comes in")
		signingSecret := flags.Bool("signing-secret", false, "incoming: give the signature it checks a new secret, which is asked for")
		noSignature := flags.Bool("no-signature", false, "incoming: check no signature; the address alone is the credential")
		methods := flags.String("methods", "", "http: the methods scripts may send it instead, such as POST,PATCH, or none")
		plain := plainHeaderFlag(flags)
		noPlain := flags.Bool("no-plain-headers", false, "http: send no plain headers")
		description := flags.String("description", "", "a new description")
		example := flags.String("example", "", "a new example payload, as JSON")
		enable := flags.Bool("enable", false, "switch it on")
		disable := flags.Bool("disable", false, "switch it off")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1 && !(*enable && *disable)); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		if *address {
			c, err := svc.NewAddress(ctx, m.actor, flags.Arg(0))
			if err != nil {
				return err
			}
			fmt.Printf("%s has a new address; the old one stops now. Other apps send to %s\n", c.Name, c.Address)
			return nil
		}
		ch := connection.Change{NoHeader: *noHeader}
		in := newSecretReader()
		if *newURL {
			url, err := in.read("new URL to post to")
			if err != nil {
				return err
			}
			ch.URL = &url
		}
		if *header != "" {
			value, err := in.read(*header + " header's value")
			if err != nil {
				return err
			}
			ch.HeaderName, ch.HeaderValue = header, &value
		}
		if *token {
			value, err := in.read("routine's new token")
			if err != nil {
				return err
			}
			ch.HeaderValue = &value
		}
		switch {
		case *noSignature:
			none := ""
			ch.Signature = &none
		case *signature != "" || *signingSecret:
			if *signature != "" {
				ch.Signature = signature
			}
			value, err := in.read("the app's signing secret")
			if err != nil {
				return err
			}
			ch.SignatureSecret = &value
		}
		if *signatureHeader != "" {
			ch.SignatureHeader = signatureHeader
		}
		if *methods != "" {
			list := splitComma(*methods)
			if strings.EqualFold(*methods, "none") {
				list = []string{}
			}
			ch.Methods = &list
		}
		switch {
		case *noPlain:
			none := map[string]string{}
			ch.PlainHeaders = &none
		case plain.headers != nil:
			ch.PlainHeaders = &plain.headers
		}
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "description":
				ch.Description = description
			case "example":
				ch.Example = example
			}
		})
		if *enable || *disable {
			on := *enable
			ch.Enabled = &on
		}
		c, err := svc.Update(ctx, m.actor, flags.Arg(0), ch)
		if err != nil {
			return err
		}
		state := "on"
		if !c.Enabled {
			state = "off"
		}
		if c.Kind == connection.KindIncoming {
			checks := "checks no signature"
			if c.Signature != "" {
				checks = "checks " + c.Signature + "'s signature"
			}
			fmt.Printf("Changed %s: %s, switched %s.\n", c.Name, checks, state)
			return nil
		}
		fmt.Printf("Changed %s: posts to %s, switched %s.\n", c.Name, c.Host, state)
		return nil

	case "test":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		res, err := svc.Test(ctx, m.actor, flags.Arg(0))
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(res)
		}
		if res.Sent == nil {
			// A source: the test read it once.
			if !res.Delivered {
				return fmt.Errorf("a test read of %s found nothing usable: %s", flags.Arg(0), res.Reason)
			}
			fmt.Printf("A test read of %s reached it, and it took the header it was given.\n", flags.Arg(0))
			return nil
		}
		if !res.Delivered {
			return fmt.Errorf("the test post to %s did not land: %s", flags.Arg(0), res.Reason)
		}
		fmt.Printf("The test post to %s landed. It sent %s\n", flags.Arg(0), res.Sent)
		if res.Link != "" {
			fmt.Printf("It started %s\n", res.Link)
		}
		return nil

	case "remove":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		uses, err := svc.Uses(ctx, m.actor, flags.Arg(0))
		if err != nil {
			return err
		}
		if err := svc.Delete(ctx, m.actor, flags.Arg(0)); err != nil {
			return err
		}
		fmt.Printf("Removed %s. Posts to it not yet sent will fail, saying so.\n", flags.Arg(0))
		if uses.Automations > 0 {
			fmt.Printf("%s used it, and their posts to it are refused from now on:\n", automationsWord(uses.Automations, uses.Enabled))
			for _, o := range uses.Owners {
				fmt.Printf("  %s <%s>: %s\n", o.Name, o.Email, automationsWord(o.Automations, o.Enabled))
			}
		}
		return nil

	case "policy":
		// Whether members make their own connections, and the hosts theirs
		// may point at (docs/adr/0025).
		members := flags.String("members", "", "on: people make and share their own connections; off: only management makes them")
		hosts := flags.String("hosts", "", "the hosts people's connections may point at, comma-separated; \"none\" lets them use any public host")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0 &&
			(*members == "" || *members == "on" || *members == "off")); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		var ch connection.PolicyChange
		if *members != "" {
			on := *members == "on"
			ch.Members = &on
		}
		if *hosts != "" {
			list := []string{}
			if *hosts != "none" {
				list = strings.Split(*hosts, ",")
			}
			ch.Hosts = &list
		}
		var p connection.Policy
		if ch.Members == nil && ch.Hosts == nil {
			p, err = svc.Policy(ctx)
		} else {
			p, err = svc.SetPolicy(ctx, m.actor, ch)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(p)
		}
		who := "management only"
		if p.Members {
			who = "every member, each their own"
		}
		where := "any public host"
		if len(p.Hosts) > 0 {
			where = strings.Join(p.Hosts, ", ") + " (and their subdomains)"
		}
		fmt.Printf("who makes connections  %s\npeople's may point at  %s\n", who, where)
		return nil
	}
	return errUsage
}

// onWord says whether a connection posts, and why not when its owner has left.
func onWord(c connection.Connection) string {
	switch {
	case c.Owner != nil && !c.Owner.Active:
		return "no (owner left)"
	case c.Enabled:
		return "yes"
	}
	return "no"
}

// sharedWith names who else may use a person's connection; the instance's
// are everyone's.
func sharedWith(c connection.Connection) string {
	if c.Owner == nil {
		return "everyone"
	}
	refs := make([]string, 0, len(c.Shared))
	for _, g := range c.Shared {
		refs = append(refs, g.Ref())
	}
	return dash(strings.Join(refs, ", "))
}

// automationsCmd shows and switches what automations may reach outside
// CoDNA: connections, email and a model, each off until switched on.
func automationsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("automations "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "capabilities":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		caps, err := svc.Capabilities(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(caps)
		}
		printCapabilities(caps)
		return nil

	case "switch":
		ok := parseAll(flags, args) == nil && flags.NArg() == 2 &&
			(flags.Arg(1) == "on" || flags.Arg(1) == "off")
		if err := m.ready(ctx, ok); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		caps, err := svc.SetCapability(ctx, m.actor, flags.Arg(0), flags.Arg(1) == "on")
		if err != nil {
			return err
		}
		printCapabilities(caps)
		return nil
	}
	return errUsage
}

func printCapabilities(c connection.Capabilities) {
	word := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	email := word(c.Email)
	if !c.EmailReady {
		email += " (no mail settings: CODNA_SMTP_URL, CODNA_MAIL_FROM)"
	}
	fmt.Printf("connections  %s\nemail        %s\nmodel        %s\n", word(c.Connections), email, word(c.Model))
}

// connections is the connection service, sealing with the instance's key.
func (m *management) connections() (*connection.Service, error) {
	box, err := secrets.New(m.cfg.SecretsKey)
	if err != nil {
		return nil, err
	}
	settings, err := mail.Parse(m.cfg.SMTPURL, m.cfg.MailFrom)
	if err != nil {
		return nil, err
	}
	models := model.New(m.st, box)
	return connection.New(m.st, box, connection.WithMail(settings), connection.WithPrivateSources(m.cfg.SourcesPrivate),
		connection.WithModelKeys(models.Ready), connection.WithPublicURL(m.cfg.PublicURL)), nil
}

// secretReader asks for secrets one at a time: hidden at a terminal, or a
// line each from standard input when it is not one.
type secretReader struct{ lines *bufio.Reader }

func newSecretReader() *secretReader { return &secretReader{} }

func (s *secretReader) read(what string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprintf(os.Stderr, "The %s: ", what)
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read the %s: %w", what, err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	if s.lines == nil {
		s.lines = bufio.NewReader(os.Stdin)
	}
	line, err := s.lines.ReadString('\n')
	if strings.TrimSpace(line) == "" && err != nil {
		return "", errors.New("the " + what + " is read from a prompt, or a line on standard input, and there was neither")
	}
	return strings.TrimSpace(line), nil
}

// automationsWord is "3 automations, 2 switched on".
func automationsWord(n, on int) string {
	word := "automations"
	if n == 1 {
		word = "automation"
	}
	return fmt.Sprintf("%d %s, %d switched on", n, word, on)
}

// counted is a connection's posts over the last week, in a few words.
func counted(h connection.Health) string {
	if h.Received > 0 || h.Refused > 0 {
		// An incoming connection's: what other apps sent it (adr/0027).
		return fmt.Sprintf("%d taken, %d refused", h.Received, h.Refused)
	}
	out := fmt.Sprintf("%d delivered, %d failed", h.Delivered, h.Failed)
	if h.Queued > 0 {
		out += fmt.Sprintf(", %d waiting", h.Queued)
	}
	return out
}

// lastFailure is when its last post failed and why, or a dash.
func lastFailure(h connection.Health) string {
	if h.LastFailedAt == nil {
		return "-"
	}
	return h.LastFailedAt.Local().Format("2006-01-02 15:04") + " " + h.LastFailure
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// plainHeaders is a repeatable --plain-header "Name: value" (docs/adr/0028).
type plainHeaders struct{ headers map[string]string }

func plainHeaderFlag(flags *flag.FlagSet) *plainHeaders {
	p := &plainHeaders{}
	flags.Func("plain-header", `http: a header sent with every read and call, as "Name: value"; give it once for each`, func(v string) error {
		name, value, ok := strings.Cut(v, ":")
		if !ok || strings.TrimSpace(name) == "" {
			return fmt.Errorf("a plain header is \"Name: value\"")
		}
		if p.headers == nil {
			p.headers = map[string]string{}
		}
		p.headers[strings.TrimSpace(name)] = strings.TrimSpace(value)
		return nil
	})
	return p
}
