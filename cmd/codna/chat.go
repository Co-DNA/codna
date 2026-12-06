package main

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/Co-DNA/codna/internal/chat"
)

// chatCmd keeps people's chat (docs/adr/0050) from the host, as the console
// does for a hosted instance: everyone's monthly budget, a person's own, a
// group's model and budget, and what each spent. Never what anyone wrote.
func chatCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("chat "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	svc := func() (*chat.Service, error) {
		models, err := m.models()
		if err != nil {
			return nil, err
		}
		return chat.New(m.st, models, nil), nil
	}

	switch sub {
	case "show", "usage":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		c, err := svc()
		if err != nil {
			return err
		}
		set, err := c.Budgets(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(set)
		}
		if sub == "usage" {
			return showChatUsage(set)
		}
		return showChat(set)

	case "budget":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		cents, err := centsOf(flags.Arg(0))
		if err != nil || cents == nil {
			return fmt.Errorf("the budget is dollars a month, such as 20; 0 switches the chat off")
		}
		c, err := svc()
		if err != nil {
			return err
		}
		if err := c.SetDefaultBudget(ctx, m.actor, *cents); err != nil {
			return err
		}
		set, err := c.Budgets(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(set)
		}
		return showChat(set)

	case "person":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 2); err != nil {
			return err
		}
		cents, err := centsOf(flags.Arg(1))
		if err != nil {
			return fmt.Errorf("a person's budget is dollars a month, such as 20, or default for theirs by group or everyone's")
		}
		c, err := svc()
		if err != nil {
			return err
		}
		p, err := c.SetBudget(ctx, m.actor, flags.Arg(0), cents)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(p)
		}
		fmt.Printf("%s: %s a month%s; %s spent this month\n", p.Email, monthly(p.EffectiveCents), from(p.BudgetCents != nil, p.Group), dollars(p.SpentMicros))
		return nil

	case "memory":
		// Each person's chat learns into a memory page each night
		// (docs/adr/0052): on or off for everyone, the hour, the model.
		hourFlag := flags.Int("hour", -1, "the hour the nightly run starts, 0 to 23, UTC")
		modelFlag := flags.String("model", "", "the model the nightly run asks, provider/model; default for the chat's")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() <= 1); err != nil {
			return err
		}
		var on *bool
		switch flags.Arg(0) {
		case "":
		case "on", "off":
			v := flags.Arg(0) == "on"
			on = &v
		default:
			return errUsage
		}
		var hour *int
		if *hourFlag >= 0 {
			hour = hourFlag
		}
		var ref *string
		if *modelFlag == "default" {
			empty := ""
			ref = &empty
		} else if *modelFlag != "" {
			ref = modelFlag
		}
		c, err := svc()
		if err != nil {
			return err
		}
		if on != nil || hour != nil || ref != nil {
			if _, err := c.SetMemorySettings(ctx, m.actor, on, hour, ref); err != nil {
				return err
			}
		}
		set, err := c.Budgets(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(set.Memory)
		}
		fmt.Println(memoryLine(set.Memory))
		return nil

	case "review":
		// The model Improve proposes and compares changes with
		// (docs/adr/0053): one of the chat's, or default for the most
		// capable of them.
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() <= 1); err != nil {
			return err
		}
		c, err := svc()
		if err != nil {
			return err
		}
		if ref := flags.Arg(0); ref != "" {
			if ref == "default" {
				ref = ""
			}
			if _, err := c.SetReviewModel(ctx, m.actor, ref); err != nil {
				return err
			}
		}
		set, err := c.Budgets(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(set.Review)
		}
		switch {
		case set.Review.Using == "":
			fmt.Println("Improve has no model to review with: the chat has none")
		case set.Review.Model == "":
			fmt.Printf("Improve reviews with %s, the most capable of the chat's models (the default)\n", set.Review.Using)
		default:
			fmt.Printf("Improve reviews with %s\n", set.Review.Using)
		}
		return nil

	case "group":
		modelFlag := flags.String("model", "", "the model its members chat with by default, provider/model; none for the chat's default alone")
		budgetFlag := flags.String("budget", "", "each member's monthly budget in dollars, such as 20; none for no group budget")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		c, err := svc()
		if err != nil {
			return err
		}
		set, err := c.Budgets(ctx, m.actor)
		if err != nil {
			return err
		}
		// What is not given stays as it is.
		var ref *string
		var cents *int64
		for _, g := range set.Groups {
			if g.Slug == flags.Arg(0) || g.ID.String() == flags.Arg(0) {
				ref, cents = g.Model, g.BudgetCents
			}
		}
		switch *modelFlag {
		case "":
		case "none":
			ref = nil
		default:
			ref = modelFlag
		}
		switch *budgetFlag {
		case "":
		case "none":
			cents = nil
		default:
			if cents, err = centsOf(*budgetFlag); err != nil || cents == nil {
				return fmt.Errorf("--budget is dollars a month, such as 20, or none")
			}
		}
		g, err := c.SetGroup(ctx, m.actor, flags.Arg(0), ref, cents)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(g)
		}
		people := "people"
		if g.Members == 1 {
			people = "person"
		}
		fmt.Printf("%s (%d %s): model %s, budget %s\n", g.Name, g.Members, people, modelOrDefault(g.Model), budgetOrNone(g.BudgetCents))
		return nil
	}
	return errUsage
}

// centsOf reads dollars as cents; "default" is nil.
func centsOf(s string) (*int64, error) {
	if s == "default" {
		return nil, nil
	}
	d, err := strconv.ParseFloat(strings.TrimPrefix(s, "$"), 64)
	if err != nil || d < 0 {
		return nil, fmt.Errorf("not dollars: %s", s)
	}
	c := int64(d*100 + 0.5)
	return &c, nil
}

func monthly(cents int64) string { return fmt.Sprintf("$%.2f", float64(cents)/100) }

func from(own bool, group string) string {
	switch {
	case own:
		return " of their own"
	case group != "":
		return " from " + group
	}
	return ", everyone's"
}

func modelOrDefault(m *string) string {
	if m == nil {
		return "the chat's default"
	}
	return *m
}

func budgetOrNone(c *int64) string {
	if c == nil {
		return "none"
	}
	return monthly(*c) + " a month each"
}

func showChat(set chat.Settings) error {
	budget := "none set: nobody can chat until one is"
	if set.DefaultBudgetCents > 0 {
		budget = monthly(set.DefaultBudgetCents) + " a month"
	}
	fmt.Printf("everyone's budget  %s\nmodels             %s\nmemory             %s\n\n", budget, dash(strings.Join(set.Models, ", ")), memoryLine(set.Memory))
	tw := table()
	fmt.Fprintln(tw, "GROUP\tPEOPLE\tMODEL\tBUDGET EACH\tMESSAGES\tSPENT\t")
	for _, g := range set.Groups {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%d\t%s\t\n", g.Slug, g.Members, modelOrDefault(g.Model), budgetOrNone(g.BudgetCents), g.Messages, dollars(g.SpentMicros))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Printf("\nPeople with a budget of their own, or who chatted in %s\n\n", set.Month.Format("January 2006"))
	tw = table()
	fmt.Fprintln(tw, "PERSON\tBUDGET\tFROM\tMESSAGES\tSPENT\t")
	for _, p := range set.People {
		source := "everyone's"
		switch {
		case p.BudgetCents != nil:
			source = "their own"
		case p.Group != "":
			source = p.Group
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t\n", p.Email, monthly(p.EffectiveCents), source, p.Messages, dollars(p.SpentMicros))
	}
	return tw.Flush()
}

func showChatUsage(set chat.Settings) error {
	fmt.Printf("The chat since %s, by person and model\n\n", set.Month.Format("2 January 2006"))
	tw := table()
	fmt.Fprintln(tw, "PERSON\tMODEL\tMESSAGES\tTOKENS IN\tTOKENS OUT\tCOST\t")
	var total int64
	for _, u := range set.Uses {
		total += u.CostMicros
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%s\t\n", u.Email, u.Model, u.Messages, u.TokensIn, u.TokensOut, dollars(u.CostMicros))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Printf("\nBy group (a person in two groups counts in both)\n\n")
	tw = table()
	fmt.Fprintln(tw, "GROUP\tPEOPLE\tMESSAGES\tCOST\t")
	for _, g := range set.Groups {
		if g.Messages > 0 {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t\n", g.Slug, g.Members, g.Messages, dollars(g.SpentMicros))
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Printf("\nIn all: %s\n", dollars(total))
	return nil
}

func memoryLine(m chat.MemorySettings) string {
	if !m.On {
		return "off for everyone"
	}
	ref := m.Model
	if ref == "" {
		ref = "the chat's default model"
	}
	return fmt.Sprintf("on: each night at %02d:00 UTC, on %s, for those who keep it on", m.Hour, ref)
}
