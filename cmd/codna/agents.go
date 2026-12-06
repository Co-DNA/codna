package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
)

// agentsCmd runs agents (docs/adr/0021) from the host: what the console does
// for a hosted instance, for a self-hoster without one. The service account
// is made at the identity provider first; its subject is what links it.
func agentsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("agents "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		agents, err := m.people.Agents(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(agents)
		}
		tw := table()
		fmt.Fprintln(tw, "SLUG\tNAME\tACTIVE\tRESPONSIBLE\tLAST USED\t")
		for _, a := range agents {
			who := make([]string, 0, len(a.Responsible))
			for _, p := range a.Responsible {
				who = append(who, p.Email)
			}
			last := "never"
			if a.LastUsedAt != nil {
				last = a.LastUsedAt.Format("2006-01-02 15:04")
			}
			fmt.Fprintf(tw, "%s\t%s\t%v\t%s\t%s\t\n", a.Slug, a.Name, a.Active, strings.Join(who, ", "), last)
		}
		return tw.Flush()

	case "create":
		name := flags.String("name", "", "what people call it")
		subject := flags.String("subject", "", "its service account's subject at the identity provider")
		description := flags.String("description", "", "what it is for")
		responsible := flags.String("responsible", "", "who answers for it: emails, comma-separated")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		a, err := m.people.CreateAgent(ctx, m.actor, people.AgentInput{
			Slug: flags.Arg(0), Name: *name, Description: *description, Subject: *subject,
			Responsible: splitComma(*responsible),
		})
		if err != nil {
			return err
		}
		fmt.Printf("Created agent:%s. Only its responsible people can share with it.\n", a.Slug)
		return nil

	case "responsible":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() >= 1); err != nil {
			return err
		}
		a, err := m.people.SetAgentResponsible(ctx, m.actor, flags.Arg(0), flags.Args()[1:])
		if err != nil {
			return err
		}
		who := "people"
		if len(a.Responsible) == 1 {
			who = "person"
		}
		fmt.Printf("agent:%s now answers to %d %s.\n", a.Slug, len(a.Responsible), who)
		return nil

	case "deactivate", "activate":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		active := sub == "activate"
		a, err := m.people.UpdateAgent(ctx, m.actor, flags.Arg(0), people.AgentChange{Active: &active})
		if err != nil {
			return err
		}
		if active {
			fmt.Printf("agent:%s can connect again.\n", a.Slug)
		} else {
			fmt.Printf("agent:%s is deactivated; its tokens stop working at once.\n", a.Slug)
		}
		return nil

	case "delete":
		to := flags.String("transfer-to", "", "who gets the pages it wrote")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1 && *to != ""); err != nil {
			return err
		}
		if err := m.people.DeleteAgent(ctx, m.actor, flags.Arg(0), *to); err != nil {
			return err
		}
		fmt.Printf("Deleted agent:%s; what it wrote is %s's now.\n", strings.TrimPrefix(flags.Arg(0), "agent:"), *to)
		return nil

	case "cap":
		// What asking an agent may cost a month (docs/adr/0051).
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 2); err != nil {
			return err
		}
		var cents *int64
		if flags.Arg(1) != "none" {
			c, err := centsOf(flags.Arg(1))
			if err != nil || c == nil {
				return fmt.Errorf("the cap is dollars a month, such as 50, or none")
			}
			cents = c
		}
		models, err := m.models()
		if err != nil {
			return err
		}
		a, err := chat.New(m.st, models, nil).SetAgentCap(ctx, m.actor, flags.Arg(0), cents)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(a)
		}
		capped := "no cap"
		if a.CapCents != nil {
			capped = "capped at " + monthly(*a.CapCents) + " a month"
		}
		fmt.Printf("agent:%s: %s; %d asks by %d people this month, %s\n", a.Slug, capped, a.Asks, a.AskedBy, dollars(a.SpentMicros))
		return nil

	case "answers":
		// Where the answers to an agent's questions are posted (docs/adr/0045):
		// one of the instance's webhooks or Claude routines, or none.
		if err := m.ready(ctx, parseAll(flags, args) == nil && (flags.NArg() == 1 || flags.NArg() == 2)); err != nil {
			return err
		}
		conns, err := m.connections()
		if err != nil {
			return err
		}
		svc := question.New(m.st).WithConnections(conns, m.cfg.PublicURL)
		var a question.AgentAnswers
		if flags.NArg() == 2 {
			to := flags.Arg(1)
			if to == "none" {
				to = ""
			}
			a, err = svc.SetAgentAnswers(ctx, m.actor, flags.Arg(0), to)
		} else {
			a, err = svc.AgentAnswers(ctx, m.actor, flags.Arg(0))
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(a)
		}
		if a.Connection == nil {
			fmt.Printf("agent:%s reads its answers over MCP; no connection is set.\n", a.Slug)
		} else {
			fmt.Printf("agent:%s: its answers are posted to %s (%s).\n", a.Slug, a.Connection.Label(), a.Connection.Kind)
			if a.Stopped != "" {
				fmt.Printf("They are not posted now: %s.\n", a.Stopped)
			}
		}
		if len(a.Choices) > 0 {
			names := make([]string, 0, len(a.Choices))
			for _, c := range a.Choices {
				names = append(names, c.Name)
			}
			fmt.Printf("The instance's connections that take answers: %s\n", strings.Join(names, ", "))
		}
		return nil
	}
	return errUsage
}

func splitComma(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
