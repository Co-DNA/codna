package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/Co-DNA/codna/internal/reads"
)

// readsCmd says, and sets, whether a page's reads name who each AI tool read
// it for (docs/adr/0033): off unless the instance chooses it. Everyone who
// can read a page sees what read it by tool either way, and each person
// their own reads.
func readsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "policy" {
		return errUsage
	}
	m := &management{}
	defer m.close()
	flags := flag.NewFlagSet("reads policy", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	names := flags.String("names", "", "on: a page's reads name who each AI tool read it for; off: by tool only")
	if err := m.ready(ctx, parseAll(flags, args[1:]) == nil && flags.NArg() == 0 &&
		(*names == "" || *names == "on" || *names == "off")); err != nil {
		return err
	}
	svc := reads.New(m.st, nil)
	var p reads.Policy
	var err error
	if *names == "" {
		p, err = svc.Policy(ctx)
	} else {
		p, err = svc.SetPolicy(ctx, m.actor, *names == "on")
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(p)
	}
	shown := "by AI tool only; each person sees their own"
	if p.Names {
		shown = "by AI tool, and who each read for"
	}
	fmt.Printf("a page's reads  %s\n", shown)
	return nil
}
