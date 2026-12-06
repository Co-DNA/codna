package main

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/teams"
)

// teamsCmd shows how fetching Teams recordings is going (docs/adr/0041), and
// settles the recordings that are not filed: one whose organiser has no
// account here can be given to someone, tried again, or thrown away. A filed
// one can be shared with the people invited to its meeting (docs/adr/0066).
func teamsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()
	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("teams "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "status":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		if !m.cfg.Teams.Enabled() {
			fmt.Println("Teams recordings are not fetched: CODNA_TEAMS_TENANT_ID and the rest are not set.")
			return nil
		}
		var listed, ids []string
		for _, t := range m.cfg.Teams.Tenants() {
			listed = append(listed, t.Organisers...)
			ids = append(ids, t.TenantID)
		}
		people, err := teams.Organisers(ctx, m.st, listed)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(people)
		}
		fmt.Printf("Fetched every %s from tenant %s.\n\n", m.cfg.Teams.Interval, strings.Join(ids, " and "))
		tw := table()
		fmt.Fprintln(tw, "ORGANISER\tLISTED\tTENANT\tLAST ASKED\tRECORDINGS\tPROBLEM")
		for _, p := range people {
			asked := "not yet"
			if p.LastPolled != nil {
				asked = p.LastPolled.Local().Format(time.DateTime)
			}
			listed := "yes"
			switch {
			case !p.Listed:
				listed = "no longer"
			case p.Via != "":
				listed = "via @" + p.Via
			}
			tenant := p.Tenant
			if len(tenant) > 8 {
				tenant = tenant[:8] // enough to tell two tenants apart
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", p.Email, listed, tenant, asked, counts(p.Counts), p.LastError)
		}
		return tw.Flush()
	case "list":
		all := flags.Bool("all", false, "include the recordings already filed")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		list, err := teams.List(ctx, m.st, *all, 200)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(list)
		}
		tw := table()
		fmt.Fprintln(tw, "ID\tORGANISER\tRECORDED\tSTATUS\tTRIES\tSHARED\tPROBLEM")
		for _, f := range list {
			at := ""
			if f.RecordedAt != nil {
				at = f.RecordedAt.Local().Format(time.DateTime)
			}
			problem := f.LastError
			if problem == "" {
				problem = f.ShareError
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", f.ID, f.Organiser, at, f.Status, f.Attempts, invitedShare(f), problem)
		}
		return tw.Flush()
	case "assign":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 2); err != nil {
			return err
		}
		to, err := m.personID(ctx, flags.Arg(1))
		if err != nil {
			return err
		}
		f, err := teams.Assign(ctx, m.st, m.actor, flags.Arg(0), to)
		if err != nil {
			return err
		}
		return settled(f, *asJSON, "Given to "+flags.Arg(1)+": it is filed for them at the next run.")
	case "share":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		if !m.cfg.Teams.Enabled() {
			return fmt.Errorf("Teams recordings are not fetched here, so nothing would share it")
		}
		f, err := teams.Share(ctx, m.st, m.actor, flags.Arg(0))
		if err != nil {
			return err
		}
		return settled(f, *asJSON, "Shared at the next run with the people invited to the meeting who have an account here. Its owner is told with whom.")
	case "retry":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		f, err := teams.Retry(ctx, m.st, m.actor, flags.Arg(0))
		if err != nil {
			return err
		}
		return settled(f, *asJSON, "Tried again at the next run.")
	case "discard":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		f, err := teams.Discard(ctx, m.st, m.actor, flags.Arg(0))
		if err != nil {
			return err
		}
		return settled(f, *asJSON, "Thrown away: it will not be filed. It is still in Teams.")
	}
	return errUsage
}

func settled(f teams.Fetched, asJSON bool, said string) error {
	if asJSON {
		return printJSON(f)
	}
	fmt.Println(said)
	return nil
}

// invitedShare is where sharing a recording with the people invited stands
// (docs/adr/0066): blank when nobody asked for it.
func invitedShare(f teams.Fetched) string {
	switch f.Share {
	case "due":
		return "not yet"
	case "failed":
		return "gave up"
	case "shared":
		if f.SharedWith == 1 {
			return "1 person"
		}
		return fmt.Sprintf("%d people", f.SharedWith)
	}
	return ""
}

// counts is "2 filed, 1 unmatched", in a steady order.
func counts(c map[string]int) string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", c[k], k))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
