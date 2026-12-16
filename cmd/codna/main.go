// Command codna is the single binary that runs every part of CoDNA: the HTTP
// API, the MCP endpoint, the outbox worker, the scheduler, and the embedded web
// UI. Subcommands cover the operational tasks — migrating, reindexing,
// exporting — so a deployment needs no other tooling.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"

	// Embed the IANA timezone database in the binary. Scheduled automations
	// carry a timezone ('0 9 * * 1' in Asia/Tbilisi), and a scratch or
	// distroless base image may ship no zoneinfo at all. Embedding costs a few
	// hundred KB and removes a class of "works locally, wrong hour in prod".
	_ "time/tzdata"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/version"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, errUsage) {
			usage()
			os.Exit(2)
		}
		// A refusal from the rules reads as its message, without the
		// sentinel ("invalid", "conflict") the API maps to a status code.
		fmt.Fprintf(os.Stderr, "codna: %s\n", domain.Message(err))
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

func run() error {
	if len(os.Args) < 2 {
		return errUsage
	}

	// Signals are wired here rather than in each subcommand so a long-running
	// migration or reindex is interruptible in the same way `serve` is.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	name, args := os.Args[1], os.Args[2:]
	if name == ingest.PDFChildArg {
		// The server reading one PDF in a process of its own.
		return ingest.ServePDFChild(os.Stdin, os.Stdout)
	}
	switch name {
	case "version", "--version", "-v":
		fmt.Println(version.String())
		return nil
	case "help", "--help", "-h":
		usage()
		return nil
	}
	for _, c := range commands {
		if c.name != name {
			continue
		}
		// A subcommand not in the list is refused here, so the list cannot
		// leave out one the command handles.
		if len(c.subs) > 0 && len(args) > 0 && !slices.Contains(c.subs, args[0]) {
			return errUsage
		}
		return c.run(ctx, args)
	}
	return fmt.Errorf("unknown command %q (try: codna help)", name)
}

// commands is every command, and the subcommands of those that have them.
// run dispatches through it, and docs/reference/cli.md lists the flags of
// each one in it.
var commands = []struct {
	name string
	subs []string
	run  func(context.Context, []string) error
}{
	{"serve", nil, serve},
	{"migrate", []string{"up", "down", "status", "version"}, migrate},
	{"bootstrap", nil, bootstrap},
	{"reindex", nil, reindex},
	{"ingest", nil, ingestDir},
	{"import", nil, importTree},
	{"export", nil, exportTree},
	{"people", []string{"list", "create", "deactivate", "activate", "transfer", "set-password", "sign-out"}, peopleCmd},
	{"groups", []string{"list", "create", "rename", "delete", "members", "add", "remove"}, groupsCmd},
	{"tokens", []string{"list", "create", "revoke"}, tokensCmd},
	{"agents", []string{"list", "create", "responsible", "deactivate", "activate", "delete", "cap", "answers"}, agentsCmd},
	{"connections", []string{"list", "add", "change", "test", "remove", "policy"}, connectionsCmd},
	{"oauth", []string{"list", "add", "change", "remove"}, oauthCmd},
	{"automations", []string{"capabilities", "switch"}, automationsCmd},
	{"reads", []string{"policy"}, readsCmd},
	{"skills", []string{"writers"}, skillsCmd},
	{"model", []string{"show", "set", "key", "unkey", "usage"}, modelCmd},
	{"chat", []string{"show", "budget", "person", "group", "usage", "memory", "review"}, chatCmd},
	{"documents", []string{"find", "unshare", "quarantine", "release"}, documentsCmd},
	{"status", nil, statusCmd},
	{"usage", nil, usageCmd},
	{"events", []string{"dead", "retry"}, eventsCmd},
	{"teams", []string{"status", "list", "assign", "retry", "discard", "share"}, teamsCmd},
}

func usage() { fmt.Fprint(os.Stderr, usageText) }

// usageText is what `codna help` prints, and what docs/reference/cli.md opens
// with.
const usageText = `codna — company knowledge, organized by AI agents

Usage:
  codna <command> [flags]

Commands:
  serve                 Run the API, MCP endpoint, workers, and web UI
  migrate up            Apply pending database migrations
  migrate down          Roll back the most recent migration
  migrate status        Show applied and pending migrations
  migrate version       Show the version the schema is at
  bootstrap [email]     Create the first person (--sso-only), and a management token (--service-token)
  reindex               Rebuild the search index from Postgres
  ingest <dir>          Bulk-load files into raw: PDFs, Word, HTML, a shared drive
  import <dir>          Read a markdown tree back in, preserving addresses and ids
  export                Write out what one person can read (--as), or everything (--all)
  version               Print version information
  help                  Show this message

Running the instance, as management (each change is audited):
  people list [--all] | create <email> [--name N] [--sso-only]
         | deactivate <who> [--transfer-to <who>] | activate <who>
         | transfer <who> --to <who> | set-password <who> | sign-out <who>
  groups list | create <name> [--slug s] [--description d] | rename <slug> <name>
         | delete <slug> | members <slug> | add <slug> <who>... | remove <slug> <who>...
  tokens list | create <name> [--expires-in-days N] [--scope manage|watch] | revoke <id|prefix>
  agents list | create <slug> --name N --subject S [--responsible who,...] [--description d]
         | responsible <slug> <who>... | deactivate <slug> | activate <slug>
         | delete <slug> --transfer-to <who> | cap <slug> <DOLLARS|none> | answers <slug> [<connection>|none]
                        Agents built elsewhere, connected over MCP as service accounts; cap is what
                        asking one through CoDNA may cost a month; answers, where its questions' answers are posted
  connections list | add <name> [--kind webhook|slack|teams|claude-routine|http|postgres|jira|incoming] [--header H] [--description d] [--example JSON] [--disabled]
         | change <name> [--url] [--header H | --no-header | --token] [--description d] [--example JSON] [--enable | --disable]
         | test <name> | remove <name> | policy [--members on|off] [--hosts h1,h2|none]
                        Where automations may post; a URL and a header's value or a routine's token are asked for.
                        A person's connection is named owner/name; policy says whether people make their own
  oauth list | add <name> --provider google|microsoft|oauth2 --client-id ID --scopes s1,s2 [--tenant T]
         [--authorize-url U --token-url U [--revoke-url U]] | change <name> [--client-id ID] [--secret]
         [--tenant T] [--scopes s1,s2] | remove <name>
                        The apps people sign their connections in through; the secret is asked for
  automations capabilities | switch <connections|email|model> <on|off>
                        What automations may reach outside CoDNA
  reads policy [--names on|off]
                        Whether a page's reads name who each AI tool read it for; off by default
  skills writers [--add who,...] [--remove who,...] [--none]
                        The people whose skills reach other people's AI tools; anyone else's skill
                        is listed for them alone, and no one is a skill writer until named
  model show | set [--allowed m1,m2] [--default m] [--budget DOLLARS] [--price m=IN/OUT[/CACHED]]
         | key <anthropic|gemini|openai> | unkey <provider> | usage
                        The models automations ask, as provider/model; a key is asked for, and the
                        month's budget is the instance's, which every ask draws on
  chat show | budget <DOLLARS> | person <who> <DOLLARS|default>
         | group <slug> [--model m|none] [--budget DOLLARS|none] | usage
         | memory [on|off] [--hour H] [--model m|default] | review [m|default]
                        People's chat: everyone's monthly budget, a person's own, a group's model and
                        budget for each member, what each spent by person, group and model,
                        whether each person's chat learns into a memory page each night, and the
                        model Improve proposes and compares changes with
  documents find [--owner E] [--shared-with W] [--space S] [--status S] [--quarantined] [--trashed] [--after ID]
         | unshare <id> [--from W] | quarantine <id> --reason R | release <id> [--restore-sharing]
                        Break-glass without reading: by metadata, never by content
  status                How the instance is doing
  usage [--weeks N]     How it is used: people, writing and tool calls by week, and each person
  events dead | events retry <id>
                        What the outbox gave up on, and handing it back
  teams status | list [--all] | assign <id> <who> | retry <id> | discard <id> | share <id>
                        Teams recordings fetched for their organisers, and settling those not filed
  Passwords come from a prompt, or CODNA_PERSON_PASSWORD. --json prints JSON.

Configuration is read from the environment; see .env.example.
Deployment guides are in deploy/: ./selfhost up for one machine, Kubernetes,
Helm, and systemd for a VM.
`
