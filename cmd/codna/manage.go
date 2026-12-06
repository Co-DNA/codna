package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/status"
	"github.com/Co-DNA/codna/internal/store"
	usagecount "github.com/Co-DNA/codna/internal/usage"
)

// The management commands run the instance from the host: people, groups,
// tokens, and what the outbox gave up on. They act as management, through the
// same services and rules the API applies to a manage token, and each change
// is recorded in the management audit as done "via cli".
//
// The command line is where a self-hoster without a console manages, and
// where anyone recovers: it can set a password the API would refuse to,
// because whoever runs it already holds the database.

// management is what a management command needs.
type management struct {
	cfg    *config.Config
	st     *store.Store
	auth   *auth.Service
	people *people.Service
	actor  domain.Actor
}

func openManagement(ctx context.Context) (*management, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := checkBuiltins(ctx, st); err != nil {
		st.Close()
		return nil, err
	}
	return &management{
		cfg: cfg, st: st,
		auth:   auth.New(st, auth.WithWebSSO(cfg.SSOEnabled())),
		people: people.New(st, people.WithAgentIssuer(cfg.OIDCIssuer)),
		actor:  cliManagement,
	}, nil
}

// ready connects m once a command's flags have parsed and its arguments are
// what it takes (ok), so -h, or a command mistyped, answers without a
// database.
func (m *management) ready(ctx context.Context, ok bool) error {
	if !ok {
		return errUsage
	}
	opened, err := openManagement(ctx)
	if err != nil {
		return err
	}
	*m = *opened
	return nil
}

func (m *management) close() {
	if m.st != nil {
		m.st.Close()
	}
}

// checkBuiltins makes sure the rows migration 00002 makes are there: the
// management principal every token belongs to, and the Everyone group.
// Without them nothing that runs the instance can work, so say so plainly.
func checkBuiltins(ctx context.Context, st *store.Store) error {
	management, err := st.ManagementPrincipalExists(ctx, domain.ManagementID)
	if err != nil {
		return fmt.Errorf("check the database: %w", err)
	}
	everyone, err := st.EveryoneGroupExists(ctx, domain.EveryoneGroupID)
	if err != nil {
		return fmt.Errorf("check the database: %w", err)
	}
	if !management || !everyone {
		return errors.New("the database has no management principal or no Everyone group; " +
			"run `codna migrate up`")
	}
	return nil
}

func peopleCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("people "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		all := flags.Bool("all", false, "include deactivated people")
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		var list []people.User
		for offset := int32(0); ; offset += 500 {
			page, err := m.people.ListUsers(ctx, m.actor, 500, offset)
			if err != nil {
				return err
			}
			for _, u := range page {
				if u.Active || *all {
					list = append(list, u)
				}
			}
			if len(page) < 500 {
				break
			}
		}
		if *asJSON {
			return printJSON(list)
		}
		tw := table()
		fmt.Fprintln(tw, "EMAIL\tNAME\tSTATUS\tSIGNS IN WITH\tGROUPS")
		for _, u := range list {
			state, signIn := "active", "password"
			if !u.Active {
				state = "deactivated"
			}
			if u.SSOOnly {
				signIn = "identity provider"
			}
			var groups []string
			for _, g := range u.Groups {
				if !g.BuiltIn() {
					groups = append(groups, g.Slug)
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Email, u.Name, state, signIn, strings.Join(groups, ", "))
		}
		return tw.Flush()

	case "create":
		name := flags.String("name", "", "the person's name (default: their email)")
		ssoOnly := flags.Bool("sso-only", false, "no password; they sign in through the identity provider")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		var password string
		var err error
		if !*ssoOnly {
			if password, err = readPassword("CODNA_PERSON_PASSWORD"); err != nil {
				return err
			}
		}
		u, err := m.auth.CreatePerson(ctx, m.actor, flags.Arg(0), *name, password)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"id": u.ID, "email": u.Email, "name": u.Name})
		}
		fmt.Printf("Created %s (%s).\n", u.Email, u.ID)
		return nil

	case "deactivate", "activate":
		transferTo := ""
		if sub == "deactivate" {
			flags.StringVar(&transferTo, "transfer-to", "", "then hand their documents and automations to this person")
		}
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		person, err := m.personID(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		u, err := m.people.SetActive(ctx, m.actor, person, sub == "activate")
		if err != nil {
			return err
		}
		if !*asJSON {
			if u.Active {
				fmt.Printf("%s can sign in again.\n", u.Email)
			} else {
				fmt.Printf("%s is deactivated: signed out everywhere, and their automations wait.\n", u.Email)
			}
		}
		if transferTo == "" {
			if *asJSON {
				return printJSON(u)
			}
			return nil
		}
		t, err := m.people.Transfer(ctx, m.actor, person, transferTo, people.TransferOptions{Documents: true, Automations: true})
		if err != nil {
			return fmt.Errorf("%s is deactivated, but the transfer failed: %w", u.Email, err)
		}
		return printTransfer(t, *asJSON)

	case "transfer":
		to := flags.String("to", "", "who receives them (required)")
		documents := flags.Bool("documents", true, "move their documents, trashed ones included")
		automations := flags.Bool("automations", true, "move their automations; they arrive switched off")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1 && *to != ""); err != nil {
			return err
		}
		person, err := m.personID(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		t, err := m.people.Transfer(ctx, m.actor, person, *to, people.TransferOptions{
			Documents: *documents, Automations: *automations,
		})
		if err != nil {
			return err
		}
		return printTransfer(t, *asJSON)

	case "set-password":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		person, err := m.personID(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		password, err := readPassword("CODNA_PERSON_PASSWORD")
		if err != nil {
			return err
		}
		if err := m.auth.SetPersonPassword(ctx, m.actor, person, password); err != nil {
			return err
		}
		fmt.Println("Password set. They are signed out everywhere, and told.")
		return nil

	case "sign-out":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		person, err := m.personID(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		ended, err := m.auth.SignOutEverywhere(ctx, m.actor, person)
		if err != nil {
			return err
		}
		fmt.Printf("Ended %d sessions.\n", ended)
		return nil
	}
	return errUsage
}

func printTransfer(t people.Transfer, asJSON bool) error {
	if asJSON {
		return printJSON(t)
	}
	fmt.Printf("%s now owns %d document(s) and %d automation(s) that were %s's.\n",
		t.To.Email, t.Documents, t.Automations, t.From.Email)
	if t.Automations > 0 {
		fmt.Println("The automations are switched off until they read them and switch them on.")
	}
	return nil
}

// personID resolves an email or an id to a person.
func (m *management) personID(ctx context.Context, who string) (uuid.UUID, error) {
	if id, err := uuid.Parse(who); err == nil {
		return id, nil
	}
	u, err := m.st.GetUserByEmail(ctx, who)
	if err != nil {
		if store.IsNotFound(err) {
			return uuid.Nil, fmt.Errorf("no person has the email %s", who)
		}
		return uuid.Nil, err
	}
	return u.ID, nil
}

func groupsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("groups "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		groups, err := m.people.ListGroups(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(groups)
		}
		tw := table()
		fmt.Fprintln(tw, "SLUG\tNAME\tPEOPLE\t")
		for _, g := range groups {
			note := ""
			if g.BuiltIn() {
				note = "built in: every person"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", g.Slug, g.Name, g.MemberCount, note)
		}
		return tw.Flush()

	case "create":
		slug := flags.String("slug", "", "the group's slug (default: from its name)")
		description := flags.String("description", "", "what the group is")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		g, err := m.people.CreateGroup(ctx, m.actor, flags.Arg(0), *slug, *description)
		if err != nil {
			return err
		}
		fmt.Printf("Created group:%s.\n", g.Slug)
		return nil

	case "rename":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 2); err != nil {
			return err
		}
		g, err := m.group(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		desc := ""
		if g.Description != nil {
			desc = *g.Description
		}
		if _, err := m.people.UpdateGroup(ctx, m.actor, g.ID, flags.Arg(1), desc); err != nil {
			return err
		}
		fmt.Printf("Renamed group:%s.\n", g.Slug)
		return nil

	case "delete":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		g, err := m.group(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		if err := m.people.DeleteGroup(ctx, m.actor, g.ID); err != nil {
			return err
		}
		fmt.Printf("Deleted group:%s and every grant made to it.\n", g.Slug)
		return nil

	case "members":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		g, err := m.group(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		members, err := m.people.Members(ctx, m.actor, g.ID)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(members)
		}
		tw := table()
		fmt.Fprintln(tw, "EMAIL\tNAME\tADDED")
		for _, p := range members {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Email, p.Name, p.AddedAt.Format(time.DateOnly))
		}
		return tw.Flush()

	case "add", "remove":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() >= 2); err != nil {
			return err
		}
		g, err := m.group(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		for _, who := range flags.Args()[1:] {
			if sub == "add" {
				_, err = m.people.AddMember(ctx, m.actor, g.ID, who)
			} else {
				err = m.people.RemoveMember(ctx, m.actor, g.ID, who)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", who, err)
			}
		}
		verb := "Added to"
		if sub == "remove" {
			verb = "Removed from"
		}
		fmt.Printf("%s group:%s: %s.\n", verb, g.Slug, strings.Join(flags.Args()[1:], ", "))
		return nil
	}
	return errUsage
}

type groupRow struct {
	ID          uuid.UUID
	Slug        string
	Description *string
}

func (m *management) group(ctx context.Context, slug string) (groupRow, error) {
	slug = strings.TrimPrefix(slug, "group:")
	g, err := m.st.GetGroupBySlug(ctx, slug)
	if err != nil {
		if store.IsNotFound(err) {
			return groupRow{}, fmt.Errorf("no group %q", slug)
		}
		return groupRow{}, err
	}
	return groupRow{ID: g.ID, Slug: g.Slug, Description: g.Description}, nil
}

func tokensCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("tokens "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		tokens, err := m.auth.ListTokens(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(tokens)
		}
		tw := table()
		fmt.Fprintln(tw, "NAME\tPREFIX\tSCOPE\tCREATED\tLAST USED\tEXPIRES")
		for _, t := range tokens {
			fmt.Fprintf(tw, "%s\t%s…\t%s\t%s\t%s\t%s\n", t.Name, t.Prefix, t.Scope,
				t.CreatedAt.Format(time.DateOnly), dateOr(t.LastUsedAt, "never"), dateOr(t.ExpiresAt, "never"))
		}
		return tw.Flush()

	case "create":
		days := flags.Int("expires-in-days", 0, "days until it expires (default: never)")
		scope := flags.String("scope", auth.TokenScopeManage,
			"manage runs the instance; watch only reads its status and usage, for a monitor")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1 && *days >= 0); err != nil {
			return err
		}
		token, secret, err := m.auth.IssueToken(ctx, m.actor, flags.Arg(0), *scope,
			time.Duration(*days)*24*time.Hour)
		if err != nil {
			return err
		}
		// stdout is the token and nothing else, as with bootstrap.
		kind := "Management"
		if token.Scope == auth.TokenScopeWatch {
			kind = "Watch"
		}
		fmt.Fprintf(os.Stderr, "%s token %q. Shown once; store it now.\n", kind, token.Name)
		fmt.Println(secret)
		return nil

	case "revoke":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		tokens, err := m.auth.ListTokens(ctx, m.actor)
		if err != nil {
			return err
		}
		ref := flags.Arg(0)
		var match []auth.ServiceToken
		for _, t := range tokens {
			if t.ID.String() == ref || t.Prefix == ref || strings.HasPrefix(t.Prefix, ref) && len(ref) >= len(auth.ServiceTokenPrefix)+3 {
				match = append(match, t)
			}
		}
		switch len(match) {
		case 0:
			return fmt.Errorf("no live token matches %q", ref)
		case 1:
		default:
			return fmt.Errorf("%q matches %d tokens; give its id", ref, len(match))
		}
		if err := m.auth.RevokeToken(ctx, m.actor, match[0].ID); err != nil {
			return err
		}
		fmt.Printf("Revoked %q (%s…).\n", match[0].Name, match[0].Prefix)
		return nil
	}
	return errUsage
}

// documentsCmd is break-glass without reading: find documents by what
// management may know of them, take shares away, quarantine and release.
// Nothing it prints says what a document is called or what it holds.
func documentsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("documents "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "find":
		var f breakglass.Filter
		flags.StringVar(&f.Owner, "owner", "", "the owner's email")
		flags.StringVar(&f.SharedWith, "shared-with", "", `"everyone", "group:<slug>", an email, "any" or "none"`)
		space := flags.String("space", "", "raw, wiki or output")
		status := flags.String("status", "", "draft, active or archived")
		quarantined := flags.Bool("quarantined", false, "only quarantined documents")
		trashed := flags.Bool("trashed", false, "only trashed documents")
		after := flags.String("after", "", "the next page: the id the previous page ended with")
		limit := flags.Int("limit", 50, "how many, at most 200")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		bg := breakglass.New(m.st)
		f.Space, f.Status = domain.Space(*space), domain.DocumentStatus(*status)
		if *quarantined {
			f.Quarantined = quarantined
		}
		if *trashed {
			f.Deleted = trashed
		}
		if *after != "" {
			var err error
			if f.After, err = uuid.Parse(*after); err != nil {
				return fmt.Errorf("--after %q is not a document id", *after)
			}
		}
		f.Limit = int32(*limit)
		docs, next, err := bg.Find(ctx, m.actor, f)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"documents": docs, "next": next})
		}
		defer func() {
			if next != uuid.Nil {
				fmt.Printf("\nMore: add --after %s\n", next)
			}
		}()
		tw := table()
		fmt.Fprintln(tw, "ID\tOWNER\tSPACE\tSTATUS\tUPDATED\tSHARED WITH")
		for _, d := range docs {
			var with []string
			for _, g := range d.Grants {
				with = append(with, g.Label)
			}
			state := string(d.Status)
			if d.QuarantinedAt != nil {
				state += ", quarantined"
			}
			if d.DeletedAt != nil {
				state += ", trashed"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Owner.Email, d.Space, state,
				d.UpdatedAt.Format(time.DateOnly), strings.Join(with, ", "))
		}
		return tw.Flush()

	case "unshare":
		principal := flags.String("from", "", `take only this share away: "everyone", "group:<slug>" or an email`)
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		bg := breakglass.New(m.st)
		id, err := uuid.Parse(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("%q is not a document id", flags.Arg(0))
		}
		n, err := bg.Unshare(ctx, m.actor, id, *principal)
		if err != nil {
			return err
		}
		fmt.Printf("Took away %d share(s). The owner is told, and may share it again.\n", n)
		return nil

	case "quarantine":
		reason := flags.String("reason", "", "why: the owner is told (required)")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1 && *reason != ""); err != nil {
			return err
		}
		bg := breakglass.New(m.st)
		id, err := uuid.Parse(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("%q is not a document id", flags.Arg(0))
		}
		if _, err := bg.Quarantine(ctx, m.actor, id, *reason); err != nil {
			return err
		}
		fmt.Println("Quarantined: shared with nobody, and nobody can share it until it is released. The owner is told why.")
		return nil

	case "release":
		// Opt-in, as in the API: everyone a share goes back to can read the
		// whole revision history, including what was edited out meanwhile.
		restore := flags.Bool("restore-sharing", false, "give back the shares the quarantine took away")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		bg := breakglass.New(m.st)
		id, err := uuid.Parse(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("%q is not a document id", flags.Arg(0))
		}
		_, restored, skipped, err := bg.Release(ctx, m.actor, id, *restore)
		if err != nil {
			return err
		}
		if !*restore {
			fmt.Println("Released, shared with nobody: the owner shares it again if they choose.")
			return nil
		}
		fmt.Printf("Released, with %d share(s) given back.\n", restored)
		for _, sk := range skipped {
			fmt.Printf("  not given back to %s: %s\n", sk.Label, sk.Reason)
		}
		return nil
	}
	return errUsage
}

// statusCmd prints how the instance is doing, as GET /api/admin/status does.
func statusCmd(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	m, err := openManagement(ctx)
	if err != nil {
		return err
	}
	defer m.close()
	snap, err := status.New(m.st, status.Config{OrgName: m.cfg.OrgName}).Snapshot(ctx, m.actor)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(snap)
	}
	if m.cfg.OrgName != "" {
		fmt.Printf("%s, ", m.cfg.OrgName)
	}
	fmt.Printf("CoDNA %s\n", snap.Version)
	fmt.Printf("People: %d active, %d deactivated. Groups: %d.\n", snap.Users.On, snap.Users.Off, snap.Groups)
	fmt.Printf("Outbox: %d waiting, %d dead letters.\n", snap.Outbox.Backlog, snap.Outbox.DeadLetters)
	return nil
}

// usageCmd prints how the instance is used, as GET /api/manage/usage does:
// people, writing and tool calls by week, and each person. Counts only.
func usageCmd(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("usage", flag.ContinueOnError)
	weeks := flags.Int("weeks", 8, "how many weeks, this one included (at most 52)")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	m, err := openManagement(ctx)
	if err != nil {
		return err
	}
	defer m.close()
	report, err := usagecount.New(m.st, nil).Report(ctx, m.actor, *weeks)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(report)
	}

	written := func(p usagecount.Period) (created, edited int64) {
		for _, n := range p.Pages {
			created += n.Created
			edited += n.Edited
		}
		return created, edited
	}
	calls := func(list []usagecount.ToolCalls) (total, refused, failed int64) {
		for _, t := range list {
			total += t.Total()
			refused += t.Refused
			failed += t.Error
		}
		return total, refused, failed
	}

	tw := table()
	fmt.Fprintln(tw, "WEEK OF\tACTIVE\tWRITING\tON THE WEB\tWITH AGENTS\tSIGN-INS\tPAGES CREATED\tPAGES EDITED\tTOOL CALLS")
	for _, w := range report.Weeks {
		created, edited := written(w)
		total, _, _ := calls(w.Tools)
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", w.Start.Format(time.DateOnly),
			w.People.Active, w.People.Writing, w.People.OnWeb, w.People.WithAgents, w.SignIns, created, edited, total)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	created, edited := written(report.Recent)
	total, refused, failed := calls(report.Recent.Tools)
	fmt.Printf("\nThe last 7 days: %d people active, %d pages created and %d edited, %d tool calls (%d refused, %d failed).\n\n",
		report.Recent.People.Active, created, edited, total, refused, failed)

	tw = table()
	fmt.Fprintln(tw, "EMAIL\tLAST ACTIVE\tSIGN-INS\tDAYS ON THE WEB\tPAGES CREATED\tPAGES EDITED\tTOOL CALLS")
	for _, p := range report.People {
		last := "never"
		if p.LastActiveAt != nil {
			last = p.LastActiveAt.UTC().Format("2006-01-02 15:04")
		}
		if !p.Active {
			last += " (deactivated)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\n", p.Email, last, p.SignIns, p.WebDays, p.PagesCreated, p.PagesEdited, p.ToolTotal())
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if report.CountedSince != nil {
		fmt.Printf("\nSign-ins, web use and tool calls are counted since %s; writing, from the history.\n",
			report.CountedSince.UTC().Format("2006-01-02 15:04 UTC"))
	}
	return nil
}

// eventsCmd lists what the outbox gave up on, and retries it.
func eventsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("events "+sub, flag.ContinueOnError)
	switch sub {
	case "dead":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		events, err := status.New(m.st, status.Config{}).DeadLetters(ctx, m.actor, 500)
		if err != nil {
			return err
		}
		tw := table()
		fmt.Fprintln(tw, "ID\tTYPE\tATTEMPTS\tFAILED IN\tSINCE")
		for _, e := range events {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", e.ID, e.Type, e.Attempts, e.LastError, e.CreatedAt.Format(time.DateTime))
		}
		return tw.Flush()
	case "retry":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		id, err := uuid.Parse(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("%q is not an event id", flags.Arg(0))
		}
		if err := status.New(m.st, status.Config{}).Retry(ctx, m.actor, id); err != nil {
			return err
		}
		fmt.Println("Handed back to the worker.")
		return nil
	}
	return errUsage
}

// parseAll parses flags wherever they appear, so `people create dana@x.test
// --name Dana` reads the way people type it. The flag package alone stops at
// the first argument that is not a flag.
//
// Every command parses its flags before it does anything else, so -h is
// always safe and docs/reference/cli.md can be written by asking each command
// for its flags: while describing is set, parseAll hands it the flags in
// place of parsing them, and the command stops there.
func parseAll(flags *flag.FlagSet, args []string) error {
	if describing != nil {
		describing(flags)
		return errDescribed
	}
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return err
		}
		args = flags.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	return flags.Parse(append([]string{"--"}, positional...))
}

var (
	describing   func(*flag.FlagSet)
	errDescribed = errors.New("described, not run")
)

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0) }

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func dateOr(t *time.Time, fallback string) string {
	if t == nil {
		return fallback
	}
	return t.Format(time.DateOnly)
}
