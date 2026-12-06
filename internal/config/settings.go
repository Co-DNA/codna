package config

import (
	"fmt"
	"strings"
)

// A Setting is one environment variable CoDNA reads. Sections holds every
// one, and is where each is described: docs/reference/settings.md is written
// from it, and Load takes its defaults from it, so the page cannot say one
// default while the code applies another.
type Setting struct {
	Name     string
	Kind     Kind
	Default  string // what applies when it is unset, written as an operator would write it
	Required Need
	// Former names are still read when this one is unset, so a deployment
	// configured before a rename keeps working.
	Former []string
	About  string
}

// Kind is what a setting holds, which says how its value is read.
type Kind string

const (
	Text     Kind = "text"
	Secret   Kind = "secret"
	Bool     Kind = "true or false"
	Number   Kind = "a number"
	Duration Kind = "a duration"
	Size     Kind = "a size"
)

// Need says when a setting must be set.
type Need int

const (
	Optional Need = iota
	// Always: no command starts without it.
	Always
	// ToServe: `codna serve` refuses to start without it; the other commands
	// do not read it.
	ToServe
)

// A Section is settings that belong together, in the order a reader meets
// them.
type Section struct {
	Title    string
	About    string
	Settings []Setting
}

var Sections = []Section{
	{
		Title: "Server",
		Settings: []Setting{
			{Name: "CODNA_ENV", Kind: Text, Default: "development",
				About: "`development` logs text for a terminal and sets cookies without the Secure flag, " +
					"for plain http on localhost. Anything else logs JSON and sets Secure cookies: use " +
					"`production` wherever the instance is reached over https. Development is for a " +
					"developer's own machine: where `CODNA_PUBLIC_URL` is not this machine the server says so " +
					"on every start and refuses the session secret `.env.example` shows, and where it is " +
					"https, cookies are Secure whatever this says."},
			{Name: "CODNA_LOG_LEVEL", Kind: Text, Default: "info",
				About: "`debug`, `info`, `warn` or `error`. Anything else logs at `info`."},
			{Name: "CODNA_ADDR", Kind: Text, Default: ":8080",
				About: "Where the server listens. One listener serves the web UI, the REST API and the MCP endpoint."},
			{Name: "CODNA_PUBLIC_URL", Kind: Text, Default: "http://localhost:8080",
				About: "The address people and agents reach the instance at. Links handed to agents are built " +
					"from it, agents are told the MCP endpoint is at `<CODNA_PUBLIC_URL>/mcp`, and the identity " +
					"provider sends a browser back to `<CODNA_PUBLIC_URL>/auth/callback`. Where it is " +
					"`https`, every response tells the browser to come back over https only " +
					"(`Strict-Transport-Security`, a year, for this host alone)."},
			{Name: "CODNA_PUBLIC_URL_ALIASES", Kind: Text,
				About: "Other addresses AI agents reach the same instance at, comma-separated, such as " +
					"`https://old.example.com`: one it had before it moved. An agent that reaches `/mcp` at one " +
					"of them is told that address is the resource, as it was when the agent was set up, so its " +
					"connection keeps working without being added again. Everything else, and the web sign-in, " +
					"is at `CODNA_PUBLIC_URL`."},
			{Name: "CODNA_ORG_NAME", Kind: Text,
				About: "Who the instance serves. Shown in the web UI, and told to agents, so one connected to " +
					"two CoDNA instances can tell them apart."},
		},
	},
	{
		Title: "Database",
		Settings: []Setting{
			{Name: "DATABASE_URL", Kind: Secret, Required: Always,
				About: "The Postgres connection string. Postgres is the source of truth: documents, their " +
					"history, shares and the audit trail all live there."},
		},
	},
	{
		Title: "Search",
		About: "The index in Typesense is derived from Postgres. `codna reindex` rebuilds it.",
		Settings: []Setting{
			{Name: "TYPESENSE_URL", Kind: Text, Default: "http://localhost:8108",
				About: "The Typesense server."},
			{Name: "TYPESENSE_API_KEY", Kind: Secret, Required: Always,
				About: "Typesense's API key."},
			{Name: "CODNA_SEARCH_COLLECTION", Kind: Text,
				About: "The name of this instance's collection alias, `codna_documents` when unset. Give each " +
					"instance its own to share one Typesense between several, without any of them seeing " +
					"another's documents."},
		},
	},
	{
		Title: "Identity",
		About: "CoDNA validates tokens from an identity provider and issues none of its own. " +
			"See [Authentication](../mcp.md#authentication).",
		Settings: []Setting{
			{Name: "CODNA_SESSION_SECRET", Kind: Secret, Required: ToServe,
				About: "Signs the short-lived cookie that carries a sign-in through the identity provider. " +
					"At least 32 characters; generate one with `openssl rand -hex 32`."},
			{Name: "CODNA_SESSION_TTL", Kind: Duration, Default: "336h",
				About: "How long a sign-in to the web UI lasts, by password or through the identity " +
					"provider; at least `5m`. A session outlives the provider's say: someone it stops " +
					"letting in keeps theirs until it runs out, so where people leave by losing their " +
					"account at the provider, shorten this (`12h`, say). It counts from when a session " +
					"was made, so a shorter value also ends the sessions made under a longer one; a " +
					"longer value does not lengthen any. Agents' tokens come from the provider, and " +
					"are not affected."},
			{Name: "CODNA_OIDC_ISSUER", Kind: Text,
				About: "The identity provider's issuer URL; CoDNA discovers the rest from it. Without one there " +
					"is no MCP endpoint, because nothing could verify an agent's token."},
			{Name: "CODNA_OIDC_AUDIENCE", Kind: Text, Default: "codna-mcp",
				About: "The audience a token must carry to be accepted at `/mcp`. With Dex it is the id of " +
					"the client agents sign in as; with a provider that issues tokens for a resource, " +
					"usually the public URL."},
			{Name: "CODNA_OIDC_AUTO_PROVISION", Kind: Bool, Default: "false",
				About: "Create a person the first time someone the provider knows signs in to the web app, " +
					"instead of requiring them to exist already. Leave it off if anyone outside your " +
					"organisation has an account at the provider: every one of them could then sign in " +
					"here, unless `CODNA_OIDC_AUTO_PROVISION_DOMAINS` narrows it. It works at the web " +
					"sign-in only, so it needs `CODNA_OIDC_WEB_CLIENT_ID`: a token an AI tool or a script " +
					"presents never creates anyone."},
			{Name: "CODNA_OIDC_AUTO_PROVISION_DOMAINS", Kind: Text,
				About: "Email domains, comma-separated (`example.com,example.org`), that " +
					"`CODNA_OIDC_AUTO_PROVISION` creates people for: someone whose verified address is at " +
					"another domain gets in only if they have an account already. Each domain matches " +
					"itself, not its subdomains. Unset, auto-provisioning creates anyone the provider " +
					"signs in. Needs `CODNA_OIDC_AUTO_PROVISION=true`."},
			{Name: "CODNA_OIDC_TRUST_UNVERIFIED_EMAIL", Kind: Bool, Default: "false",
				About: "A first sign-in is matched to a person only by an address the provider marks " +
					"`email_verified`. Turn this on only for a provider that never sends the claim " +
					"(Microsoft Entra, for one) and whose addresses are all yours to give out."},
			{Name: "CODNA_OIDC_EMAIL_CLAIM", Kind: Text, Default: "email",
				About: "The claim a person's email is read from."},
			{Name: "CODNA_OIDC_NAME_CLAIM", Kind: Text, Default: "name",
				About: "The claim a person's name is read from."},
			{Name: "CODNA_OIDC_WEB_CLIENT_ID", Kind: Text,
				About: "Offers **Continue with SSO** on the login page, signing people in as this client. " +
					"Register it with the redirect URI `<CODNA_PUBLIC_URL>/auth/callback`, as a public " +
					"client: CoDNA uses PKCE. Keep it a different client from the one agents use."},
			{Name: "CODNA_OIDC_WEB_CLIENT_SECRET", Kind: Secret,
				About: "Only for a provider that refuses public clients: the web client's secret."},
		},
	},
	{
		Title: "Connecting an agent",
		About: "For an identity provider that cannot register clients by itself (it has no Dynamic " +
			"Client Registration, as with Dex or Google). The web UI's **Connect an AI agent** shows " +
			"people a command built from these; nothing else reads them.",
		Settings: []Setting{
			{Name: "CODNA_MCP_CLIENT_ID", Kind: Text,
				About: "The client set up at the provider for agents."},
			{Name: "CODNA_MCP_CLIENT_SECRET_REQUIRED", Kind: Bool, Default: "false",
				About: "Whether that client needs a secret. CoDNA never holds or shows one: people get it " +
					"from whoever runs the provider."},
			{Name: "CODNA_MCP_CALLBACK_PORT", Kind: Number,
				About: "The loopback port the client's redirect URIs allow, 1 to 65535."},
		},
	},
	{
		Title: "Storage",
		About: "Ingested files are converted to markdown, which lives in Postgres; the originals are kept here.",
		Settings: []Setting{
			{Name: "CODNA_STORAGE_DRIVER", Kind: Text, Default: "local",
				About: "`local`, the only driver: files on disk under `CODNA_STORAGE_PATH`."},
			{Name: "CODNA_STORAGE_PATH", Kind: Text, Default: "./storage",
				About: "The directory originals are kept in."},
			{Name: "CODNA_MAX_UPLOAD", Kind: Size, Default: "64MiB",
				About: "The largest file that can be ingested. Originals are held in memory while they are " +
					"converted, so this bounds what one request can take."},
			{Name: "CODNA_MAX_IMPORT", Kind: Size, Default: "512MiB",
				About: "The largest export archive that can be imported (a zip from Notion, Confluence, a " +
					"markdown folder or Google Drive). It is read from disk, not memory, and each page in it " +
					"is held to `CODNA_MAX_UPLOAD`. A proxy in front of CoDNA must accept a request this large " +
					"on `/api/imports`."},
			{Name: "CODNA_MAX_RECORDING", Kind: Size, Default: "4GiB",
				About: "The largest recording (audio or video) that can be uploaded or recorded. A recording " +
					"arrives in pieces of at most 32 MiB, so a proxy in front of CoDNA needs to accept no more " +
					"than that on `/api/recordings`; it is put together on disk, never in memory."},
		},
	},
	{
		Title: "Transcription",
		About: "Recordings become raw transcripts through a transcription service, which CoDNA calls and " +
			"which does the transcribing: see [Transcription](../transcription.md) for the contract it " +
			"follows. Without one, recordings are kept and their pages say they were not transcribed. " +
			"The same service reads pages and chat answers aloud when its policy says it does: see " +
			"[Speech](../speech.md).",
		Settings: []Setting{
			{Name: "CODNA_TRANSCRIBE_URL", Kind: Text,
				About: "The transcription service's base URL, such as `https://scribe.example.com`. CoDNA " +
					"appends `/v1/…` to it. Unset, nothing is transcribed."},
			{Name: "CODNA_TRANSCRIBE_TOKEN", Kind: Secret,
				About: "The bearer token CoDNA sends the service, which tells it which instance is calling."},
		},
	},
	{
		Title: "Meetings",
		About: "People hold online meetings through a meetings service, which runs the calls and records " +
			"each person's audio; CoDNA files each meeting in raw and has it transcribed with who said what. " +
			"See [Meetings](../meetings.md) for the contract it follows. Without one, there is no Meeting button.",
		Settings: []Setting{
			{Name: "CODNA_MEET_URL", Kind: Text,
				About: "The meetings service's base URL, such as `https://meet.example.com`. CoDNA appends " +
					"`/v1/…` to it. Unset, no meetings are held."},
			{Name: "CODNA_MEET_TOKEN", Kind: Secret,
				About: "The bearer token CoDNA sends the service, which tells it which instance is calling."},
		},
	},
	{
		Title: "Microsoft Teams",
		About: "Recordings of Teams meetings fetched into raw for the people who organised them, and " +
			"transcribed as an upload is (docs/adr/0041). It needs an app registered in the company's own " +
			"Microsoft Entra tenant with the application permissions `OnlineMeetingRecording.Read.All` and " +
			"`User.Read.All` (and, for meeting subjects as titles, `OnlineMeetings.Read.All`), consented by " +
			"its admin, and a Teams application access policy for the app that covers the people listed " +
			"(`New-CsApplicationAccessPolicy` and `Grant-CsApplicationAccessPolicy`, in Teams PowerShell only). " +
			"Without the permissions nothing is fetched; without the policy recordings are listed but every " +
			"download is refused with 403.",
		Settings: []Setting{
			{Name: "CODNA_TEAMS_TENANT_ID", Kind: Text,
				About: "The company's Entra tenant (directory) ID."},
			{Name: "CODNA_TEAMS_CLIENT_ID", Kind: Text,
				About: "The app's application (client) ID."},
			{Name: "CODNA_TEAMS_CLIENT_SECRET", Kind: Secret,
				About: "The app's client secret. Microsoft gives each one an expiry: when it lapses, nothing " +
					"more is fetched until a new one is set."},
			{Name: "CODNA_TEAMS_ORGANISERS", Kind: Text,
				About: "The people whose meetings are fetched, comma-separated: email addresses, each one's CoDNA " +
					"address, which must be their Microsoft sign-in name or mail address too; and `@domain` entries, " +
					"each standing for every person with an active CoDNA account at that domain, checked again on " +
					"every run, so newcomers are covered from their first sign-in. Nobody else's meetings are read, " +
					"whatever the app's permission would allow. A recording waits until its organiser has a CoDNA " +
					"account; `codna teams` lists them."},
			{Name: "CODNA_TEAMS_INTERVAL", Kind: Duration, Default: "5m",
				About: "How often Microsoft is asked for new recordings; at least `1m`."},
			{Name: "CODNA_TEAMS_SHARE", Kind: Text, Default: "organiser",
				About: "Who gets a fetched recording's page. `organiser`: only the person who organised the meeting, " +
					"private to them until they share it. `invited`: the organiser owns it, and it is shared, to read, " +
					"with the people invited to the meeting who have an active CoDNA account, as the meeting's " +
					"invitation stands when the recording is filed (docs/adr/0066). The organiser is told whom, and " +
					"can take any of them back. It needs `OnlineMeetings.Read.All`. Recordings filed before it was " +
					"switched on are not shared; `codna teams share` shares one of them."},
			{Name: "CODNA_TEAMS_2_TENANT_ID", Kind: Text,
				About: "A second tenant, for a company whose people sit in two Microsoft tenants: its tenant " +
					"(directory) ID. Its own app, registered there with the same permissions and access policy, " +
					"fetches the people in `CODNA_TEAMS_2_ORGANISERS`. Needs the first tenant set."},
			{Name: "CODNA_TEAMS_2_CLIENT_ID", Kind: Text,
				About: "The second tenant's app's application (client) ID."},
			{Name: "CODNA_TEAMS_2_CLIENT_SECRET", Kind: Secret,
				About: "The second tenant's app's client secret."},
			{Name: "CODNA_TEAMS_2_ORGANISERS", Kind: Text,
				About: "The people fetched through the second tenant, as `CODNA_TEAMS_ORGANISERS` lists them. " +
					"A person is fetched from one tenant only: an address or @domain may not be on both lists."},
		},
	},
	{
		Title: "Rate limits",
		About: "How often one caller may come through a door, counted a minute at a time. Over a limit " +
			"the answer is 429 with `Retry-After`. Each is a brake on a loop or a guesser, not an account " +
			"of use, and `0` switches one off. A caller's address is the one the proxy in front of CoDNA " +
			"reports in `X-Forwarded-For`; when CoDNA is reached directly from a public address, it is " +
			"the connection's own. A proxy that sends no such header leaves the limits by address off: " +
			"its callers could not be told apart, and would all be held back together.",
		Settings: []Setting{
			{Name: "CODNA_RATE_SIGN_IN", Kind: Number, Default: "20",
				About: "Password sign-in attempts a minute from one address. Failed sign-ins for one " +
					"account are held back separately, whatever address they come from."},
			{Name: "CODNA_RATE_OPEN", Kind: Number, Default: "1200",
				About: "Requests a minute from one address to the doors that take no sign-in of their own: " +
					"the sign-in through the identity provider, incoming connections' addresses (`/in/…`, " +
					"each of which also has its own limit) and media links (`/media/…`)."},
			{Name: "CODNA_RATE_COSTLY", Kind: Number, Default: "60",
				About: "Uploads and calls that reach a model, a minute, for one person: files, ingests and " +
					"imports, new recordings and transcriptions, chat messages, asking an agent, running " +
					"or improving an automation, whether from the web app or their AI tool."},
			{Name: "CODNA_TRUSTED_PROXIES", Kind: Text,
				About: "The proxies in front of CoDNA, by address or range, comma-separated (`10.0.0.5, " +
					"10.0.1.0/24`). Only these are passed over when a caller's address is read from " +
					"`X-Forwarded-For`, so someone on a private network behind them is counted under their " +
					"own address, whatever they write in the header. Left empty, every address on the " +
					"machine or a private network is taken for a proxy, which suits a proxy that replaces " +
					"the header, as Caddy does. Behind one that adds to it, name the proxies here, or a " +
					"caller on a private network behind it may be counted under an address they gave."},
		},
	},
	{
		Title: "Retention",
		About: "Revision history is kept forever, and that is deliberately not configurable. Only these " +
			"are time-bounded.",
		Settings: []Setting{
			{Name: "CODNA_PURGE_AFTER", Kind: Duration, Default: "720h",
				About: "How long a deleted document can be restored before it is purged. One that a link " +
					"decision still waits on is kept until somebody makes it. See [Linking](../linking.md)."},
			{Name: "CODNA_EVENT_RETENTION", Kind: Duration, Default: "168h",
				About: "How long processed outbox events are kept."},
		},
	},
	{
		Title: "Automations",
		About: "The limits on one run of a script, and the key that keeps connections' secrets. See " +
			"[Automations](../automations.md).",
		Settings: []Setting{
			{Name: "CODNA_AUTOMATION_TIMEOUT", Kind: Duration, Default: "500ms",
				About: "How long a run may take. One that takes longer applies nothing."},
			{Name: "CODNA_AUTOMATION_MEMORY_LIMIT", Kind: Size, Default: "16MiB",
				About: "The script's heap."},
			{Name: "CODNA_AUTOMATION_MAX_ACTIONS", Kind: Number, Default: "50",
				About: "How many actions a run may propose. A run that proposes more is rejected whole."},
			{Name: "CODNA_AUTOMATION_MAX_READS", Kind: Number, Default: "20",
				About: "How many read calls a run may make."},
			{Name: "CODNA_SECRETS_KEY", Kind: Secret,
				About: "Encrypts what a connection keeps secret, its URL and its header, in the database: 32 " +
					"bytes as 64 hex characters, from `openssl rand -hex 32`. Without it, management cannot " +
					"make a connection. Keep it with the database's backups: without the same key, what " +
					"connections stored cannot be read, and each has to be given its URL again."},
			{Name: "CODNA_SOURCES_PRIVATE", Kind: Bool, Default: "false",
				About: "Lets a source, a connection scripts read before they run (docs/adr/0025), be at a " +
					"private address, such as a database on the instance's own network. Off, sources are " +
					"public addresses only, as posts always are."},
			{Name: "CODNA_SMTP_URL", Kind: Secret,
				About: "The mail server automations' email goes out through (docs/adr/0023): " +
					"`smtp://user:password@host:587`, which must offer STARTTLS unless it is on this machine, " +
					"or `smtps://user:password@host:465`. Without it, management cannot switch email on. " +
					"CoDNA sends no other mail: sign-in and password mail is the identity provider's."},
			{Name: "CODNA_MODEL_URLS", Kind: Text,
				About: "Where each model provider is called instead of its own API, for tests: " +
					"`anthropic=http://localhost:8199,gemini=http://localhost:8199`. Honoured only when " +
					"CODNA_ENV is `development`, so a chat (docs/adr/0050) or an ask can be tried against a " +
					"fake provider without a key that costs money."},
			{Name: "CODNA_MAIL_FROM", Kind: Text,
				About: "The address automations' email comes from, such as `no-reply@example.com`, which " +
					"the mail server must let it send as. Shown as \"CODNA_ORG_NAME via CoDNA\", with the " +
					"automation's owner as Reply-To. Needed with CODNA_SMTP_URL."},
		},
	},
	{
		Title: "People",
		About: "Used only by the commands that create people and set their passwords.",
		Settings: []Setting{
			{Name: "CODNA_BOOTSTRAP_EMAIL", Kind: Text, Former: []string{"CODNA_ADMIN_EMAIL"},
				About: "The first person `codna bootstrap` creates, when no email is given on the command line."},
			{Name: "CODNA_BOOTSTRAP_NAME", Kind: Text, Former: []string{"CODNA_ADMIN_NAME"},
				About: "That person's name."},
			{Name: "CODNA_BOOTSTRAP_PASSWORD", Kind: Secret, Former: []string{"CODNA_ADMIN_PASSWORD"},
				About: "That person's password, for unattended setup. Otherwise `codna bootstrap` asks for it."},
			{Name: "CODNA_PERSON_PASSWORD", Kind: Secret,
				About: "The password for `codna people create` and `codna people set-password`, for " +
					"unattended use. Otherwise they ask for it."},
		},
	},
}

var byName = func() map[string]Setting {
	m := map[string]Setting{}
	for _, sec := range Sections {
		for _, s := range sec.Settings {
			m[s.Name] = s
		}
	}
	return m
}()

// Lookup returns the setting with this name, or false for a name nothing reads.
func Lookup(name string) (Setting, bool) {
	s, ok := byName[name]
	return s, ok
}

func setting(name string) Setting {
	s, ok := byName[name]
	if !ok {
		panic(fmt.Sprintf("config: %s is not a setting; describe it in Sections", name))
	}
	return s
}

// Value is a setting as the environment gives it: under its own name, or the
// first of its former names that is set. Only a setting Sections describes
// can be read, so nothing reads one the reference leaves out.
func Value(name string, getenv func(string) string) string {
	s := setting(name)
	for _, n := range append([]string{s.Name}, s.Former...) {
		if v := getenv(n); strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
