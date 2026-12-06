package main

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/Co-DNA/codna/internal/people"
)

// skillsCmd says, and sets, who the skill writers are (docs/adr/0022): the
// people whose skills reach other people's AI tools. A skill anyone else
// saved last is listed for that person alone. No one is a skill writer until
// named here.
func skillsCmd(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "writers" {
		return errUsage
	}
	m := &management{}
	defer m.close()
	flags := flag.NewFlagSet("skills writers", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	add := flags.String("add", "", "people to name as skill writers, by email, comma-separated")
	remove := flags.String("remove", "", "people who are skill writers no longer, by email, comma-separated")
	none := flags.Bool("none", false, "no one is a skill writer: every skill is listed for whoever saved it alone")
	if err := m.ready(ctx, parseAll(flags, args[1:]) == nil && flags.NArg() == 0 &&
		(!*none || (*add == "" && *remove == ""))); err != nil {
		return err
	}
	writers, err := m.people.SkillWriters(ctx)
	if err != nil {
		return err
	}
	if *none || *add != "" || *remove != "" {
		var named []string
		if !*none {
			gone := splitComma(strings.ToLower(*remove))
			for _, w := range writers {
				if slices.Contains(gone, strings.ToLower(w.Email)) {
					gone = slices.DeleteFunc(gone, func(g string) bool { return g == strings.ToLower(w.Email) })
					continue
				}
				named = append(named, w.ID.String())
			}
			if len(gone) > 0 {
				return fmt.Errorf("not a skill writer: %s", strings.Join(gone, ", "))
			}
			named = append(named, splitComma(*add)...)
		}
		if writers, err = m.people.SetSkillWriters(ctx, m.actor, named); err != nil {
			return err
		}
	}
	if *asJSON {
		type writer struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Email string `json:"email"`
		}
		out := make([]writer, 0, len(writers))
		for _, w := range writers {
			out = append(out, writer{ID: w.ID.String(), Name: w.Name, Email: w.Email})
		}
		return printJSON(map[string]any{"writers": out})
	}
	return printSkillWriters(writers)
}

func printSkillWriters(writers []people.Person) error {
	if len(writers) == 0 {
		fmt.Println("No skill writers: each person's skills are listed for them alone.")
		return nil
	}
	fmt.Println("Skill writers, whose skills reach the people they are shared with:")
	for _, w := range writers {
		fmt.Printf("  %s  %s\n", w.Email, w.Name)
	}
	return nil
}
