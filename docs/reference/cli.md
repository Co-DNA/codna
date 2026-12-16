<!-- Generated from the code by `make docs`. Change the code it describes, then run that; an edit here is overwritten. -->

# Command line

Every command of `codna`, the one binary that runs CoDNA and everything around it, with each command's flags.

`codna help` prints this:

```text
codna — company knowledge, organized by AI agents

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
```

Below are each command's flags, as `-h` prints them. A flag can come before or after the arguments: `codna people create dana@acme.test --name Dana`. Every command reads its configuration from the environment; see [Settings](settings.md).

## serve

No flags.

## migrate

### migrate up

No flags.

### migrate down

No flags.

### migrate status

No flags.

### migrate version

No flags.

## bootstrap

```text
  -service-token
    	also issue a management token, printed once, for running the instance
  -sso-only
    	create the person without a password; they sign in through the identity provider
  -token-name string
    	name for the management token (default "bootstrap")
  -token-scope string
    	scope of that token: "manage", or "watch" to only read status and usage (default "manage")
```

## reindex

No flags.

## ingest

```text
  -as string
    	email of the account to file the documents under (required)
  -dry-run
    	list what would be imported and stop
  -skip-existing
    	skip files already ingested under the same name
  -user string
    	alias for --as
```

## import

```text
  -as string
    	email of the account to import as (required)
  -dry-run
    	report what would be created and updated, and write nothing
  -space string
    	space for files whose path does not name one
```

## export

```text
  -all
    	export every document, whoever can read it (a backup or a move)
  -as string
    	email of the person to export as
  -include-deleted
    	include tombstoned documents
  -out string
    	directory to write into (default codna-export-<date>)
  -space string
    	comma-separated spaces to include (default all)
  -with-history
    	include every revision
  -with-originals
    	copy ingested source files next to their conversions (default true)
```

## people

### people list

```text
  -all
    	include deactivated people
  -json
    	print JSON
```

### people create

```text
  -json
    	print JSON
  -name string
    	the person's name (default: their email)
  -sso-only
    	no password; they sign in through the identity provider
```

### people deactivate

```text
  -json
    	print JSON
  -transfer-to string
    	then hand their documents and automations to this person
```

### people activate

```text
  -json
    	print JSON
```

### people transfer

```text
  -automations
    	move their automations; they arrive switched off (default true)
  -documents
    	move their documents, trashed ones included (default true)
  -json
    	print JSON
  -to string
    	who receives them (required)
```

### people set-password

```text
  -json
    	print JSON
```

### people sign-out

```text
  -json
    	print JSON
```

## groups

### groups list

```text
  -json
    	print JSON
```

### groups create

```text
  -description string
    	what the group is
  -json
    	print JSON
  -slug string
    	the group's slug (default: from its name)
```

### groups rename

```text
  -json
    	print JSON
```

### groups delete

```text
  -json
    	print JSON
```

### groups members

```text
  -json
    	print JSON
```

### groups add

```text
  -json
    	print JSON
```

### groups remove

```text
  -json
    	print JSON
```

## tokens

### tokens list

```text
  -json
    	print JSON
```

### tokens create

```text
  -expires-in-days int
    	days until it expires (default: never)
  -json
    	print JSON
  -scope string
    	manage runs the instance; watch only reads its status and usage, for a monitor (default "manage")
```

### tokens revoke

```text
  -json
    	print JSON
```

## agents

### agents list

```text
  -json
    	print JSON
```

### agents create

```text
  -description string
    	what it is for
  -json
    	print JSON
  -name string
    	what people call it
  -responsible string
    	who answers for it: emails, comma-separated
  -subject string
    	its service account's subject at the identity provider
```

### agents responsible

```text
  -json
    	print JSON
```

### agents deactivate

```text
  -json
    	print JSON
```

### agents activate

```text
  -json
    	print JSON
```

### agents delete

```text
  -json
    	print JSON
  -transfer-to string
    	who gets the pages it wrote
```

### agents cap

```text
  -json
    	print JSON
```

### agents answers

```text
  -json
    	print JSON
```

## connections

### connections list

```text
  -json
    	print JSON
```

### connections add

```text
  -description string
    	what it is for, and what it expects, for the people and agents who use it
  -disabled
    	make it switched off
  -example string
    	a payload it takes, as JSON
  -header string
    	a header to send with each post; its value is asked for
  -json
    	print JSON
  -kind string
    	webhook, slack, teams (a Teams workflow's URL), or claude-routine, whose token is asked for, to post to; http or postgres, a source scripts read; jira, a Jira site, whose email and API token are asked for; incoming, an address other apps send to (default "webhook")
  -methods string
    	http or jira: the methods scripts may send it with actions.call, such as POST,PATCH; none by default, so it is only read
  -plain-header value
    	http: a header sent with every read and call, as "Name: value"; give it once for each
  -signature string
    	incoming: check requests' signatures, github, stripe, standard-webhooks or hmac-sha256; the app's secret is asked for
  -signature-header string
    	incoming, with hmac-sha256: the header the signature comes in
```

### connections change

```text
  -address
    	give an incoming connection a new address; the old one stops at once
  -description string
    	a new description
  -disable
    	switch it off
  -enable
    	switch it on
  -example string
    	a new example payload, as JSON
  -header string
    	send this header, whose value is asked for
  -json
    	print JSON
  -methods string
    	http: the methods scripts may send it instead, such as POST,PATCH, or none
  -no-header
    	send no header
  -no-plain-headers
    	http: send no plain headers
  -no-signature
    	incoming: check no signature; the address alone is the credential
  -plain-header value
    	http: a header sent with every read and call, as "Name: value"; give it once for each
  -signature string
    	incoming: check this signature instead, github, stripe, standard-webhooks or hmac-sha256; the app's secret is asked for
  -signature-header string
    	incoming, with hmac-sha256: the header the signature comes in
  -signing-secret
    	incoming: give the signature it checks a new secret, which is asked for
  -token
    	give a Claude routine its new token, which is asked for
  -url
    	give it a new URL, which is asked for
```

### connections test

```text
  -json
    	print JSON
```

### connections remove

```text
  -json
    	print JSON
```

### connections policy

```text
  -hosts string
    	the hosts people's connections may point at, comma-separated; "none" lets them use any public host
  -json
    	print JSON
  -members string
    	on: people make and share their own connections; off: only management makes them
```

## oauth

### oauth list

```text
  -json
    	print JSON
```

### oauth add

```text
  -authorize-url string
    	oauth2: its authorize address
  -client-id string
    	the client id its provider gave it
  -json
    	print JSON
  -provider string
    	google, microsoft, or oauth2 for any other OAuth 2.0 provider
  -revoke-url string
    	oauth2: its revoke address, where it has one
  -scopes string
    	the scopes people may ask for, comma-separated
  -tenant string
    	microsoft: the tenant's id or domain
  -token-url string
    	oauth2: its token address
```

### oauth change

```text
  -client-id string
    	a new client id
  -json
    	print JSON
  -scopes string
    	the scopes people may ask for, comma-separated, replacing them
  -secret
    	a new client secret, which is asked for
  -tenant string
    	microsoft: a new tenant
```

### oauth remove

```text
  -json
    	print JSON
```

## automations

### automations capabilities

```text
  -json
    	print JSON
```

### automations switch

```text
  -json
    	print JSON
```

## reads

### reads policy

```text
  -json
    	print JSON
  -names string
    	on: a page's reads name who each AI tool read it for; off: by tool only
```

## skills

### skills writers

```text
  -add string
    	people to name as skill writers, by email, comma-separated
  -json
    	print JSON
  -none
    	no one is a skill writer: every skill is listed for whoever saved it alone
  -remove string
    	people who are skill writers no longer, by email, comma-separated
```

## model

### model show

```text
  -json
    	print JSON
```

### model set

```text
  -allowed string
    	the models automations may name, provider/model, comma-separated
  -budget string
    	the month's budget in dollars, such as 50; 0 refuses every ask
  -default string
    	the model an automation that names none asks
  -json
    	print JSON
  -own-keys string
    	on lets people chat on model keys of their own, billed to them; off stops it
  -price string
    	a model's price in dollars per million tokens: provider/model=IN/OUT[/CACHED], such as openai/gpt-5.2=1.25/10/0.125, CACHED being what a token read from the provider's cache costs; =0/0 removes a correction
```

### model key

```text
  -json
    	print JSON
```

### model unkey

```text
  -json
    	print JSON
```

### model usage

```text
  -json
    	print JSON
```

## chat

### chat show

```text
  -json
    	print JSON
```

### chat budget

```text
  -json
    	print JSON
```

### chat person

```text
  -json
    	print JSON
```

### chat group

```text
  -budget string
    	each member's monthly budget in dollars, such as 20; none for no group budget
  -json
    	print JSON
  -model string
    	the model its members chat with by default, provider/model; none for the chat's default alone
```

### chat usage

```text
  -json
    	print JSON
```

### chat memory

```text
  -hour int
    	the hour the nightly run starts, 0 to 23, UTC (default -1)
  -json
    	print JSON
  -model string
    	the model the nightly run asks, provider/model; default for the chat's
```

### chat review

```text
  -json
    	print JSON
```

## documents

### documents find

```text
  -after string
    	the next page: the id the previous page ended with
  -json
    	print JSON
  -limit int
    	how many, at most 200 (default 50)
  -owner string
    	the owner's email
  -quarantined
    	only quarantined documents
  -shared-with string
    	"everyone", "group:<slug>", an email, "any" or "none"
  -space string
    	raw, wiki or output
  -status string
    	draft, active or archived
  -trashed
    	only trashed documents
```

### documents unshare

```text
  -from string
    	take only this share away: "everyone", "group:<slug>" or an email
  -json
    	print JSON
```

### documents quarantine

```text
  -json
    	print JSON
  -reason string
    	why: the owner is told (required)
```

### documents release

```text
  -json
    	print JSON
  -restore-sharing
    	give back the shares the quarantine took away
```

## status

```text
  -json
    	print JSON
```

## usage

```text
  -json
    	print JSON
  -weeks int
    	how many weeks, this one included (at most 52) (default 8)
```

## events

### events dead

No flags.

### events retry

No flags.

## teams

### teams status

```text
  -json
    	print JSON
```

### teams list

```text
  -all
    	include the recordings already filed
  -json
    	print JSON
```

### teams assign

```text
  -json
    	print JSON
```

### teams retry

```text
  -json
    	print JSON
```

### teams discard

```text
  -json
    	print JSON
```

### teams share

```text
  -json
    	print JSON
```
