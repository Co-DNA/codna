package main

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/secrets"
)

// modelCmd keeps the models automations ask (docs/adr/0026), from the host:
// what the console does for a hosted instance. A provider's key is a secret,
// so it comes from a prompt, or a line on standard input -- never a flag.
func modelCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("model "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "show":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		svc, err := m.models()
		if err != nil {
			return err
		}
		st, err := svc.Settings(ctx)
		if err != nil {
			return err
		}
		return showModels(st, *asJSON)

	case "set":
		allowed := flags.String("allowed", "", "the models automations may name, provider/model, comma-separated")
		def := flags.String("default", "", "the model an automation that names none asks")
		budget := flags.String("budget", "", "the month's budget in dollars, such as 50; 0 refuses every ask")
		price := flags.String("price", "", "a model's price in dollars per million tokens: provider/model=IN/OUT, such as openai/gpt-5.2=1.25/10; =0/0 removes a correction")
		ownKeys := flags.String("own-keys", "", "on lets people chat on model keys of their own, billed to them; off stops it")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		svc, err := m.models()
		if err != nil {
			return err
		}
		var ch model.Change
		if *allowed != "" {
			list := strings.Split(*allowed, ",")
			ch.Allowed = &list
		}
		if *def != "" {
			ch.Default = def
		}
		if *budget != "" {
			dollars, err := strconv.ParseFloat(*budget, 64)
			if err != nil || dollars < 0 {
				return fmt.Errorf("--budget is dollars, such as 50")
			}
			cents := int64(dollars*100 + 0.5)
			ch.BudgetCents = &cents
		}
		if *price != "" {
			ref, pair, ok := strings.Cut(*price, "=")
			in, out, ok2 := strings.Cut(pair, "/")
			pin, err1 := strconv.ParseFloat(in, 64)
			pout, err2 := strconv.ParseFloat(out, 64)
			if !ok || !ok2 || err1 != nil || err2 != nil {
				return fmt.Errorf("--price is provider/model=IN/OUT, such as openai/gpt-5.2=1.25/10")
			}
			ch.Prices = map[string]model.Price{ref: {In: pin, Out: pout}}
		}
		switch *ownKeys {
		case "":
		case "on", "off":
			on := *ownKeys == "on"
			ch.OwnKeys = &on
		default:
			return fmt.Errorf("--own-keys is on or off")
		}
		st, err := svc.Set(ctx, m.actor, ch)
		if err != nil {
			return err
		}
		return showModels(st, *asJSON)

	case "key":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.models()
		if err != nil {
			return err
		}
		key, err := newSecretReader().read(flags.Arg(0) + " key")
		if err != nil {
			return err
		}
		if err := svc.SetKey(ctx, m.actor, flags.Arg(0), key); err != nil {
			return err
		}
		fmt.Printf("Kept the %s key, sealed. It is not shown again.\n", flags.Arg(0))
		return nil

	case "unkey":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.models()
		if err != nil {
			return err
		}
		if err := svc.RemoveKey(ctx, m.actor, flags.Arg(0)); err != nil {
			return err
		}
		fmt.Printf("Removed the %s key. Asks of its models are refused from now on.\n", flags.Arg(0))
		return nil

	case "usage":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 0); err != nil {
			return err
		}
		svc, err := m.models()
		if err != nil {
			return err
		}
		uses, since, err := svc.Usage(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"since": since, "uses": uses})
		}
		fmt.Printf("Asks since %s\n\n", since.Format("2 January 2006"))
		tw := table()
		fmt.Fprintln(tw, "PERSON\tAUTOMATION\tMODEL\tASKS\tFAILED\tTOKENS IN\tTOKENS OUT\tCOST\t")
		var total int64
		for _, u := range uses {
			total += u.CostMicros
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%s\t\n", u.OwnerEmail, u.AutomationName, u.Model, u.Asks, u.Failed,
				u.TokensIn, u.TokensOut, dollars(u.CostMicros))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		fmt.Printf("\nIn all: %s\n", dollars(total))
		return nil
	}
	return errUsage
}

func showModels(st model.Settings, asJSON bool) error {
	if asJSON {
		return printJSON(st)
	}
	on := "off"
	if st.On {
		on = "on"
	}
	var keys []string
	for p, at := range st.Keys {
		keys = append(keys, fmt.Sprintf("%s (set %s)", p, at.Format("2 Jan 2006")))
	}
	sort.Strings(keys)
	budget := "none set: every ask is refused"
	if st.BudgetCents > 0 {
		budget = fmt.Sprintf("$%.2f a month; %s spent in %s", float64(st.BudgetCents)/100, dollars(st.SpentMicros), st.Month.Format("January 2006"))
	}
	own := "off"
	if st.OwnKeys {
		own = "on: people may chat on keys of their own, billed to them"
	}
	fmt.Printf("asking a model  %s (codna automations switch model on|off)\nkeys            %s\nbudget          %s\nown keys        %s\n\n",
		on, dash(strings.Join(keys, ", ")), budget, own)
	tw := table()
	fmt.Fprintln(tw, "MODEL\tDEFAULT\tIN $/M\tOUT $/M\t")
	for _, ref := range st.Allowed {
		p, ok := st.Prices[ref]
		in, out := "no price", "no price"
		if ok {
			in, out = strconv.FormatFloat(p.In, 'f', -1, 64), strconv.FormatFloat(p.Out, 'f', -1, 64)
		}
		def := ""
		if ref == st.Default {
			def = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t\n", ref, def, in, out)
	}
	return tw.Flush()
}

// dollars is millionths of a dollar, as dollars and cents.
func dollars(micros int64) string { return fmt.Sprintf("$%.2f", float64(micros)/1e6) }

func (m *management) models() (*model.Service, error) {
	box, err := secrets.New(m.cfg.SecretsKey)
	if err != nil {
		return nil, err
	}
	return model.New(m.st, box), nil
}
