package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/version"
)

// Capabilities are what this core can do that an older one could not, so a
// tool speaking to several CoDNA instances of different ages shows each only what it
// will answer, rather than guessing from a version string.
//
//	management  no administrators: a management principal, manage tokens,
//	            Everyone, the management audit (docs/adr/0013)
//	transfer    a deactivated person's documents and automations move to
//	            someone who stays: GET /api/users/{id}, POST .../transfer
//	break_glass documents found by metadata, unshared, quarantined and
//	            released, without reading them: /api/manage/documents
//	mcp_connect this instance says how to connect an agent: an "mcp" object
//	            here whenever the MCP endpoint is on, so its absence from a
//	            core that lists this means the endpoint is off
//	usage       how the instance is used, by week and by person, in counts:
//	            GET /api/manage/usage
//	auto_provision_domains
//	            CODNA_OIDC_AUTO_PROVISION_DOMAINS and CODNA_SESSION_TTL are
//	            read: whoever runs the instance can let a first sign-in create
//	            people at some domains only, and shorten web sessions. A
//	            setting an older core does not know it ignores, so this is how
//	            to tell before relying on one.
//	meetings    this core holds meetings through a meetings service: a
//	            "meetings" field here, true whenever CODNA_MEET_URL is set
//	agents      agents are members in their own right (docs/adr/0021):
//	            users of kind agent, made and ended through
//	            /api/manage/agents, its /responsible, and DELETE with
//	            transfer_to
//	connections automations post to connections management makes, each
//	            capability switched on per instance (docs/adr/0023):
//	            /api/manage/connections, /api/manage/automations/capabilities
//	connection_test
//	            POST /api/manage/connections/{ref}/test sends one post now
//	connection_health
//	            each connection management reads carries "deliveries": counts
//	            over the last week, the last post that landed and the last
//	            that failed, never what was posted
//	connection_uses
//	            GET /api/manage/connections/{ref}/uses: how many automations
//	            name a connection or posted to it this week, and whose
//	automation_email
//	            automations may email members once management switches email
//	            on, which needs mail settings: "email_ready" on the
//	            automation capabilities says whether there are any
//	connection_claude_routine
//	            a connection may be of kind claude-routine, which starts a run
//	            of a Claude routine; a test post to one says the run's "link"
//	connection_owners
//	            people make their own connections when management lets them
//	            (docs/adr/0025): GET and PATCH /api/manage/connection-policy
//	            ({members, hosts}); each connection management reads carries
//	            "ref" (owner/name for a person's), "owner" and "shared"; a
//	            person's may only be switched on or off, or removed
//	models      automations ask a model (docs/adr/0026): GET and PATCH
//	            /api/manage/model ({allowed, default, budget_cents,
//	            prices}), PUT and DELETE /api/manage/model/keys/{provider}
//	            ({key}, never shown again), GET /api/manage/model/usage; the
//	            model capability goes on only once there is a key
//	reads_policy
//	            pages say which AI tools read them (docs/adr/0033): GET and
//	            PATCH /api/manage/reads-policy ({names}) says whether a page's
//	            reads name who each tool read it for; off by default
//	chat        each person has a chat (docs/adr/0050): GET and PATCH
//	            /api/manage/chat ({default_budget_cents}) is everyone's monthly
//	            chat budget, the people with one of their own and what each
//	            spent; PUT /api/manage/chat/budgets/{person} ({budget_cents},
//	            null for the default) sets one person's, by id or email
//	chat_groups groups have a chat model and budget (docs/adr/0050, step 2):
//	            GET /api/manage/chat also answers models, groups (each with
//	            its model, budget_cents and spending) and uses (by person and
//	            model); PUT /api/manage/chat/groups/{group} ({model,
//	            budget_cents}, null for none) sets one, by id or slug
//	chat_memory each person's chat learns into a memory page each night
//	            (docs/adr/0052): GET /api/manage/chat answers memory {on,
//	            hour, model}; PATCH it with memory_on, memory_hour (UTC) and
//	            memory_model ("" for the chat's default)
//	improve     an agent's instructions, or a page an automation's asks
//	            are given, can be tried against a change on past work
//	            (docs/adr/0053): GET /api/manage/chat answers review {model,
//	            using}; PATCH it with review_model ("" for the default, the
//	            most capable of the chat's models)
//	agent_asking an agent account can be asked (docs/adr/0051): GET
//	            /api/manage/agents/{id}/asking is whether it can be run, who
//	            may ask it and its month; PUT /api/manage/agents/{id}/cap
//	            ({cap_cents}, null for none) caps what asking it may cost
//	agent_answers where the answers to an agent account's questions are
//	            posted (docs/adr/0045): GET /api/manage/agents/{id}/answers is
//	            the connection, who set it, why posts stopped, and the
//	            instance's connections that take answers; PUT ({connection},
//	            null for none) sets one of them
//	speech      pages and chat answers are read aloud through the
//	            transcription service (docs/adr/0054): a "speech" field here,
//	            true while the service says it reads aloud for this instance;
//	            GET /api/documents/{id}/speech and .../speech/{n}, and the same
//	            under /api/chat/messages/{id}
//	keeper      a person's keeper proposes wiki changes from their new raw
//	            pages each night (docs/adr/0063): GET /api/manage/chat answers
//	            keeper_on; PATCH it with keeper_on to switch keepers off or on
//	            for everyone. Each person switches their own, and management
//	            sees no proposal
//	search_meaning
//	            search finds pages by what they mean as well as by their words
//	            (docs/adr/0064), where management switches it on: GET
//	            /api/manage/search answers {on, model, within, pages, embedded,
//	            failed, last_error, cannot, uses}; PATCH it with meaning_on,
//	            meaning_model ("" for the default) and meaning_within. Switched
//	            on, every page's text is sent to the embedding model's provider
//	skill_writers
//	            a skill reaches other people's AI tools only when a skill
//	            writer saved it last (docs/adr/0022): GET /api/manage/skill-writers
//	            answers {writers}; PUT it with {writers: [email or id]}, the
//	            whole list. Until someone is named, each person's skills are
//	            listed for them alone
//	watch_tokens
//	            POST /api/tokens takes scope "watch" beside "manage": a token
//	            that reads GET /api/admin/status, /api/manage/usage and
//	            /api/manage/model/usage and is refused everywhere else, for a
//	            monitor. A watch token issues none
var Capabilities = []string{"management", "transfer", "break_glass", "mcp_connect", "usage", "auto_provision_domains", "meetings", "agents", "connections", "connection_test", "connection_health", "connection_uses", "automation_email", "connection_claude_routine", "connection_owners", "models", "oauth_apps", "reads_policy", "chat", "chat_groups", "agent_asking", "agent_answers", "chat_memory", "improve", "speech", "keeper", "search_meaning", "skill_writers", "watch_tokens"}

// mcpConnectView is the "mcp" object. Optional parts are left out rather than
// sent empty, so a client can tell "no client to name" from an empty name.
type mcpConnectView struct {
	URL                  string `json:"url"`
	ClientID             string `json:"client_id,omitempty"`
	ClientSecretRequired bool   `json:"client_secret_required,omitempty"`
	CallbackPort         int    `json:"callback_port,omitempty"`
}

// handleInstance answers "which CoDNA is this?" -- the first question a tool
// managing several of them asks, and one an agent connected to two of them
// needs answered too.
func (s *Server) handleInstance(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"instance_id":  s.instance.ID,
		"org_name":     s.instance.OrgName,
		"public_url":   s.instance.PublicURL,
		"version":      version.Version,
		"capabilities": Capabilities,
		"meetings":     s.recordings != nil && s.recordings.Meets(),
		"speech":       s.speech.On(r.Context()),
	}
	if m := s.instance.MCP; m != nil {
		out["mcp"] = mcpConnectView{
			URL: m.URL, ClientID: m.ClientID,
			ClientSecretRequired: m.ClientSecretRequired, CallbackPort: m.CallbackPort,
		}
	}
	if p := s.instance.Plugin; p != nil {
		out["plugin"] = map[string]string{"name": p.Name, "marketplace": p.Marketplace, "install": p.Install}
	}
	writeJSON(w, http.StatusOK, out)
}
