package api

import (
	"log/slog"
	"net/http"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/importer"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/live"
	"github.com/Co-DNA/codna/internal/meaning"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/speech"
	"github.com/Co-DNA/codna/internal/status"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/teams"
	"github.com/Co-DNA/codna/internal/usage"
)

// Server holds the services the handlers call. It owns no business rules.
type Server struct {
	auth      *auth.Service
	documents *document.Service
	sharing   *sharing.Service
	notify    *notify.Service
	search    *search.Searcher
	ingest    *ingest.Service
	imports   *importer.Service
	// recordings become raw transcripts; nil refuses them.
	recordings *recording.Service
	// teams says how fetching Teams recordings goes (docs/adr/0041); nil
	// where none are fetched.
	teams       *teams.Watcher
	automations *automation.Service
	runner      *automation.Runner
	connections *connection.Service
	models      *model.Service
	people      *people.Service
	suggest     *suggest.Service
	questions   *question.Service
	// comments are threads beside a page (docs/adr/0048); nil refuses them.
	comments *comment.Service
	checks   *check.Service
	gaps     *gap.Service
	// files are pages' images and PDFs; nil refuses uploads.
	files *attachment.Service
	// dashboards publish and serve pages that are dashboards (docs/adr/0036).
	dashboards *dashboard.Service
	// chat is each person's chat (docs/adr/0050); nil refuses it.
	chat *chat.Service
	// speech reads pages and chat answers aloud (docs/adr/0054); nil when
	// there is no transcription service to ask.
	speech *speech.Service
	// meaning is search by meaning (docs/adr/0064): management's switch
	// and how far embedding has got; nil where there is none.
	meaning *meaning.Service
	log     *slog.Logger

	instance   Instance
	status     *status.Service
	exporter   *export.Exporter
	audit      *audit.Log
	breakglass *breakglass.Service
	// live wakes a person's open pages when what they see changes. Nil
	// refuses the stream, and pages then look again only when shown again.
	live *live.Hub
	// usage counts sign-ins and web use, and reports them with the rest.
	// Nil counts nothing, and the report says it is not available.
	usage *usage.Service
	reads *reads.Service

	// secureCookies sets the Secure flag on the session cookie. Off only for
	// plain-HTTP local development, where the browser would otherwise discard it.
	secureCookies bool

	// limits are the rate limits; a nil limiter limits nothing.
	limits Limits

	// sso is the web sign-in through the identity provider; nil when off.
	sso *SSOConfig
	// desktopKey signs desktop sign-in codes; empty refuses them.
	desktopKey []byte
}

type Config struct {
	Auth        *auth.Service
	Documents   *document.Service
	Sharing     *sharing.Service
	Notify      *notify.Service
	Search      *search.Searcher
	Ingest      *ingest.Service
	Imports     *importer.Service
	Recordings  *recording.Service
	Teams       *teams.Watcher // how fetching Teams recordings goes; nil where none are
	Automations *automation.Service
	Runner      *automation.Runner
	// Connections are where automations may post (docs/adr/0023).
	Connections *connection.Service
	// Models are what automations ask (docs/adr/0026).
	Models  *model.Service
	People  *people.Service
	Suggest *suggest.Service
	// Questions put to people (adr/0045).
	Questions  *question.Service
	Comments   *comment.Service
	Checks     *check.Service
	Gaps       *gap.Service
	Files      *attachment.Service
	Dashboards *dashboard.Service
	Chat       *chat.Service
	// Meaning is search by meaning (docs/adr/0064). Nil leaves management
	// nothing to switch.
	Meaning *meaning.Service
	// Speech reads pages and chat answers aloud (docs/adr/0054).
	Speech        *speech.Service
	Logger        *slog.Logger
	SecureCookies bool
	// Limits are the rate limits (docs/reference/settings.md). The zero
	// value limits nothing.
	Limits     Limits
	Instance   Instance
	Status     *status.Service
	Exporter   *export.Exporter
	Audit      *audit.Log
	Breakglass *breakglass.Service
	Live       *live.Hub
	Usage      *usage.Service
	// Reads shows which AI tools read a page, and sets whether colleagues
	// are named (docs/adr/0033).
	Reads *reads.Service
	// SSO turns on "Continue with SSO" for the web UI. Nil leaves only the
	// password sign-in.
	SSO *SSOConfig
	// DesktopKey signs the one-minute codes a desktop app trades for a
	// session (docs/adr/0069): CODNA_SESSION_SECRET.
	DesktopKey []byte
}

// Instance is what this deployment says about itself.
type Instance struct {
	// ID is generated once by the first migration and never changes. A tool
	// managing several CoDNA instances keys on it, not on the URL, which can move.
	ID        string
	OrgName   string
	PublicURL string
	// MCP is how an agent connects, or nil when the MCP endpoint is off.
	MCP *MCPConnect
	// Plugin is the plugin for Claude Code this instance serves
	// (docs/adr/0062), or nil when it serves none.
	Plugin *PluginInstall
}

// PluginInstall is the two commands that install this instance's plugin for
// Claude Code.
type PluginInstall struct {
	// Name is the plugin's name, which its skills and tools carry.
	Name string
	// Marketplace adds this instance's marketplace, and Install the plugin.
	Marketplace string
	Install     string
}

// MCPConnect is what a person needs to connect an agent: the endpoint, and --
// for identity providers that cannot register clients by themselves -- the
// client to name, whether it needs a secret (which CoDNA never holds), and
// the loopback port its redirect URIs allow.
type MCPConnect struct {
	URL                  string
	ClientID             string
	ClientSecretRequired bool
	CallbackPort         int
}

func New(cfg Config) *Server {
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		auth: cfg.Auth, documents: cfg.Documents, sharing: cfg.Sharing,
		notify: cfg.Notify, ingest: cfg.Ingest, imports: cfg.Imports, recordings: cfg.Recordings, teams: cfg.Teams, automations: cfg.Automations, runner: cfg.Runner, connections: cfg.Connections, models: cfg.Models,
		people: cfg.People, suggest: cfg.Suggest, questions: cfg.Questions, comments: cfg.Comments, checks: cfg.Checks, gaps: cfg.Gaps, files: cfg.Files, dashboards: cfg.Dashboards, chat: cfg.Chat, speech: cfg.Speech, meaning: cfg.Meaning,
		search: cfg.Search, log: log, secureCookies: cfg.SecureCookies, limits: cfg.Limits,
		instance: cfg.Instance, status: cfg.Status, exporter: cfg.Exporter,
		audit: cfg.Audit, breakglass: cfg.Breakglass, sso: cfg.SSO, desktopKey: cfg.DesktopKey, live: cfg.Live,
		usage: cfg.Usage, reads: cfg.Reads,
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	writeError(w, r, s.log, err)
}

// routeClass is who may call a route. Every route has exactly one, and the
// class -- not the handler -- turns the wrong caller away, before any handler
// runs, so no handler has to remember.
type routeClass string

const (
	// public needs no credential: signing in and out.
	public routeClass = "public"
	// authed takes any credential: a person, or management.
	authed routeClass = "authed"
	// content is the knowledge base itself, and people only. Management runs
	// the instance and may not reach what it holds -- not to read, not to
	// write.
	content routeClass = "content"
	// manage runs the instance, and is management's only: no person, the
	// first one included, manages from inside it. See docs/adr/0013.
	manage routeClass = "manage"
	// watch is management's too, and the only class a watch token reaches:
	// how the instance is doing and how much it is used, read only.
	watch routeClass = "watch"
)

type route struct {
	pattern string
	class   routeClass
	handler http.HandlerFunc
}

// routes is every API route and its class.
func (s *Server) routes() []route {
	return []route{
		{"POST /api/auth/login", public, s.handleLogin},
		{"POST /api/auth/logout", public, s.handleLogout},
		// A desktop app's sign-in through the browser (docs/adr/0069).
		{"POST /api/auth/desktop/token", public, s.handleDesktopToken},

		{"GET /api/auth/me", authed, s.handleMe},
		{"GET /api/instance", authed, s.handleInstance},
		{"POST /api/auth/password", content, s.handleChangePassword},
		{"POST /api/auth/name", content, s.handleSetName},

		{"GET /api/documents", content, s.handleListDocuments},
		{"POST /api/documents", content, s.handleCreateDocument},
		// Addresses contain slashes, so lookup by address is a query
		// parameter rather than a path segment. Encoding "wiki:eng/onboarding"
		// into a path works only until a proxy normalises %2F back into a
		// separator, which they routinely do.
		{"GET /api/documents/by-address", content, s.handleGetByAddress},
		// One level of folders at a time; how the sidebar walks a space.
		{"GET /api/documents/tree", content, s.handleDocumentTree},
		// Every folder of a space at once, with the tree's counts; what Move
		// and New offer, so a typo is not quietly a new folder.
		{"GET /api/folders", content, s.handleFolders},
		{"GET /api/documents/{id}", content, s.handleGetDocument},
		{"PATCH /api/documents/{id}", content, s.handleUpdateDocument},
		{"POST /api/documents/{id}/edit", content, s.handleEditDocument},
		{"POST /api/documents/{id}/revert", content, s.handleRevertDocument},
		{"DELETE /api/documents/{id}", content, s.handleDeleteDocument},
		{"POST /api/documents/{id}/restore", content, s.handleRestoreDocument},
		{"POST /api/documents/{id}/move", content, s.handleMoveDocument},
		{"GET /api/documents/{id}/history", content, s.handleHistory},
		{"GET /api/documents/{id}/revisions/{version}", content, s.handleRevision},
		{"GET /api/documents/{id}/diff", content, s.handleDiff},
		{"GET /api/documents/{id}/backlinks", content, s.handleBacklinks},
		// The links between the pages the caller can read, as a graph
		// (docs/adr/0046): all of them, or those around one page.
		{"GET /api/graph", content, s.handleGraph},
		{"GET /api/documents/{id}/as-agent", content, s.handleAsAgent},
		{"GET /api/documents/{id}/ai-written", content, s.handleAIWritten},
		// What AI tools read it (adr/0033): by tool for whoever can read it,
		// and the caller's own.
		{"GET /api/documents/{id}/reads", content, s.handleDocumentReads},
		// A page's files (docs/adr/0015): added by whoever can edit it, read
		// by whoever can read it, at the path they have in an export --
		// wiki/engineering/onboarding.files/diagram.png -- so the browser
		// resolves a page's link to one as it would on disk.
		{"POST /api/documents/{id}/files", content, s.handleUploadFile},
		{"GET /api/documents/{id}/files", content, s.handleListFiles},
		{"GET /api/files/{path...}", content, s.handleServeFile},
		// Dashboards (docs/adr/0036): published by whoever can make or edit
		// the page, and a drawing served with its page's data put in, at its
		// file's path, sandboxed. What refreshes a page is told to its
		// readers, and which automation that is to the automation's owner.
		{"POST /api/dashboards", content, s.handlePublishDashboard},
		{"GET /api/dashboards/{path...}", content, s.handleServeDrawing},
		{"GET /api/documents/{id}/refresher", content, s.handleRefresher},
		// What a dashboard keeps of what people change in it (docs/adr/0042):
		// seen by whoever can read the page, changed by whoever can edit it.
		{"GET /api/documents/{id}/state", content, s.handleDocumentState},
		{"POST /api/documents/{id}/state", content, s.handleChangeDocumentState},
		{"DELETE /api/documents/{id}/state", content, s.handleClearDocumentState},
		// The drawing a page shows, published again as the caller's own.
		{"POST /api/documents/{id}/drawing/adopt", content, s.handleAdoptDrawing},
		// A data page named for a drawing by whoever published it.
		{"POST /api/documents/{id}/drawing/sources", content, s.handleNameDrawingSource},

		{"GET /api/documents/{id}/access", content, s.handleListAccess},
		{"POST /api/documents/{id}/share/preview", content, s.handleSharePreview},
		{"DELETE /api/documents/{id}/access", content, s.handleRevokeAccess},
		{"POST /api/share", content, s.handleShare},
		{"POST /api/share/by-tag", content, s.handleShareByTag},
		{"GET /api/shared-with", content, s.handleSharedWith},
		{"GET /api/folder-shares", content, s.handleListFolderShares},
		{"POST /api/folder-shares", content, s.handleShareFolder},
		{"DELETE /api/folder-shares", content, s.handleUnshareFolder},

		{"GET /api/search", content, s.handleSearch},

		// Ingestion: everything arriving from outside lands in raw through here.
		{"POST /api/ingest/upload", content, s.handleUpload},
		{"POST /api/ingest/text", content, s.handleIngestText},
		{"GET /api/me/ingestions", content, s.handleListIngestions},
		// How fetching Teams recordings goes, for Home (docs/adr/0041).
		{"GET /api/me/teams", content, s.handleTeamsProgress},
		// Imports: an export archive, read in the background into a folder
		// of raw pages.
		{"POST /api/imports", content, s.handleStartImport},
		{"GET /api/imports", content, s.handleListImports},
		{"GET /api/imports/{id}", content, s.handleGetImport},
		// Recordings: audio and video, sent in pieces, kept as a raw page's
		// original, and transcribed into it in the background
		// (docs/transcription.md). What people are told before they record
		// comes first.
		{"GET /api/transcription", content, s.handleTranscription},
		{"POST /api/recordings", content, s.handleCreateRecording},
		{"GET /api/recordings", content, s.handleListRecordings},
		{"GET /api/recordings/{id}", content, s.handleGetRecording},
		{"PUT /api/recordings/{id}/pieces/{n}", content, s.handlePutPiece},
		{"POST /api/recordings/{id}/finish", content, s.handleFinishRecording},
		{"POST /api/recordings/{id}/transcribe", content, s.handleRetryRecording},
		{"DELETE /api/recordings/{id}", content, s.handleDiscardRecording},
		// A raw page's recording itself, to whoever can read the page.
		{"GET /api/documents/{id}/recording", content, s.handleRecordingMedia},
		// Who is speaking in its transcript, said by someone who can read
		// it (docs/adr/0067).
		{"POST /api/documents/{id}/speakers", content, s.handleNameSpeaker},
		{"GET /api/voices", content, s.handleVoices},
		{"POST /api/voices/forget", content, s.handleForgetVoice},
		// Reading aloud (docs/speech.md): how many pieces a page reads in,
		// then each piece's audio, to whoever can read the page.
		{"GET /api/documents/{id}/speech", content, s.handleDocumentSpeech},
		{"GET /api/documents/{id}/speech/{n}", content, s.handleDocumentSpeechPiece},
		// Meetings, held through the meetings service and recorded into raw
		// (docs/meetings.md). The page is the meeting's home: whoever can
		// read it may join the call.
		{"POST /api/meetings", content, s.handleStartMeeting},
		{"GET /api/meetings/{id}", content, s.handleMeetingPage},
		{"POST /api/documents/{id}/meeting/join", content, s.handleJoinMeeting},
		{"POST /api/documents/{id}/meeting/end", content, s.handleEndMeeting},
		{"POST /api/documents/{id}/meeting/move", content, s.handleMoveMeeting},
		{"POST /api/documents/{id}/meeting/transcribe", content, s.handleTranscribeMeeting},
		{"PATCH /api/documents/{id}/meeting", content, s.handleRenameMeeting},
		{"POST /api/documents/{id}/meeting/invite", content, s.handleInviteToMeeting},
		{"GET /api/me/meeting-invites", content, s.handleMeetingInvites},

		// Automations: scripts that act as their owner.
		{"GET /api/automations", content, s.handleListAutomations},
		{"POST /api/automations", content, s.handleCreateAutomation},
		{"GET /api/automations/{id}", content, s.handleGetAutomation},
		{"PATCH /api/automations/{id}", content, s.handleUpdateAutomation},
		{"DELETE /api/automations/{id}", content, s.handleDeleteAutomation},
		{"POST /api/automations/{id}/enabled", content, s.handleSetAutomationEnabled},
		{"GET /api/automations/{id}/runs", content, s.handleAutomationRuns},
		{"POST /api/automations/{id}/run", content, s.handleRunAutomation},
		// What it keeps between runs, cleared by its owner (adr/0029).
		{"DELETE /api/automations/{id}/state", content, s.handleClearAutomationState},
		// What waits to run later, and cancelling it (adr/0031).
		{"GET /api/automations/{id}/later", content, s.handleAutomationLaters},
		{"DELETE /api/automations/{id}/later", content, s.handleCancelLaters},
		// What a person's scripts may reach outside CoDNA (adr/0023): the
		// capabilities switched on and the connections they could post to.
		{"GET /api/automations/connections", content, s.handleReach},
		// A person's own connections (adr/0025): made when management lets
		// members, shared for use, never read back.
		{"GET /api/connections", content, s.handleYourConnections},
		// Which models an automation may name, and what a person's own
		// asked this month (adr/0026).
		{"GET /api/models", content, s.handleModels},
		{"GET /api/models/usage", content, s.handleOwnModelUsage},
		// A person's own model keys (adr/0072): never read back.
		{"GET /api/me/model-keys", content, s.handleOwnModelKeys},
		{"PUT /api/me/model-keys/{provider}", content, s.handleSetOwnModelKey},
		{"POST /api/me/model-keys/{provider}/check", content, s.handleCheckOwnModelKey},
		{"DELETE /api/me/model-keys/{provider}", content, s.handleRemoveOwnModelKey},
		{"POST /api/connections", content, s.handleCreateConnection},
		{"GET /api/connections/{ref}", content, s.handleGetConnection},
		{"PATCH /api/connections/{ref}", content, s.handleUpdateConnection},
		{"DELETE /api/connections/{ref}", content, s.handleDeleteConnection},
		{"POST /api/connections/{ref}/test", content, s.handleTestConnection},
		{"GET /api/connections/{ref}/uses", content, s.handleConnectionUses},
		{"POST /api/connections/{ref}/share", content, s.handleShareConnection},
		{"POST /api/connections/{ref}/unshare", content, s.handleUnshareConnection},
		// Signing in with OAuth (adr/0032): the apps a person may use, and
		// starting a connection's sign-in.
		{"GET /api/oauth-apps", content, s.handleOAuthApps},
		{"GET /api/connections/{ref}/oauth/start", content, s.handleStartSignIn},
		// An incoming connection's address and what it was sent (adr/0027).
		{"POST /api/connections/{ref}/address", content, s.handleNewAddress},
		{"GET /api/connections/{ref}/requests", content, s.handleConnectionRequests},

		// The inbox: what has happened that this person is expected to act on.
		{"GET /api/me/notifications", content, s.handleNotifications},
		{"GET /api/me/ai-week", content, s.handleAIWeek},
		{"POST /api/me/notifications/read", content, s.handleReadAllNotifications},
		{"GET /api/me/inbox-counts", content, s.handleInboxCounts},
		{"POST /api/notifications/{id}/read", content, s.handleReadNotification},
		{"POST /api/notifications/{id}/dismiss", content, s.handleDismissNotification},
		{"GET /api/me/link-decisions", content, s.handleDecisions},
		{"POST /api/links/{id}/update", content, s.handleUpdateLink},
		{"POST /api/links/{id}/drop", content, s.handleDropLink},
		{"POST /api/links/{id}/keep", content, s.handleKeepLink},
		{"GET /api/me/recent-access", content, s.handleRecentAccess},
		// When what this person can see, or what waits on them, changes: a
		// stream of server-sent events for as long as a page is open, so the
		// page asks again rather than wait for a reload.
		{"GET /api/me/live", content, s.handleLive},
		// Everything this person can read, as an archive of markdown. Theirs
		// is the only export the API makes; a complete one is
		// `codna export --all`, on the host.
		{"GET /api/me/export", content, s.handleExport},

		// Link suggestions: an agent proposes, the person who can edit
		// decides, and accepting edits the source document so the edge
		// follows from text.
		{"GET /api/documents/{id}/link-candidates", content, s.handleLinkCandidates},
		{"POST /api/documents/{id}/link-suggestions", content, s.handleProposeLink},
		{"GET /api/me/link-suggestions", content, s.handleSuggestionsAwaiting},
		{"POST /api/link-suggestions/{id}/accept", content, s.handleAcceptSuggestion},
		{"POST /api/link-suggestions/{id}/reject", content, s.handleRejectSuggestion},

		// Suggested changes (adr/0024): anyone who can read a page suggests,
		// with a reason; whoever can edit it accepts, as one revision, or
		// rejects for good.
		{"POST /api/documents/{id}/edit-suggestions", content, s.handleSuggestEdit},
		{"GET /api/documents/{id}/edit-suggestions", content, s.handleDocumentEditSuggestions},
		{"GET /api/me/edit-suggestions", content, s.handleEditSuggestionsAwaiting},
		{"POST /api/edit-suggestions/{id}/accept", content, s.handleAcceptEditSuggestion},
		{"POST /api/edit-suggestions/{id}/reject", content, s.handleRejectEditSuggestion},
		{"POST /api/edit-suggestions/{id}/withdraw", content, s.handleWithdrawEditSuggestion},
		// Questions put to people (adr/0045): answered only from the web
		// pages, by the person signed in.
		// Comments beside a page (docs/adr/0048): anyone who can read the
		// page reads and writes them.
		{"GET /api/documents/{id}/comments", content, s.handleDocumentComments},
		{"POST /api/documents/{id}/comments", content, s.handleOpenThread},
		{"POST /api/comment-threads/{id}/replies", content, s.handleReplyToThread},
		{"POST /api/comment-threads/{id}/resolve", content, s.handleResolveThread},
		{"POST /api/comment-threads/{id}/reopen", content, s.handleReopenThread},
		{"DELETE /api/comment-threads/{id}", content, s.handleDeleteThread},
		{"PATCH /api/comments/{id}", content, s.handleEditComment},
		{"DELETE /api/comments/{id}", content, s.handleDeleteComment},
		{"GET /api/me/comments", content, s.handleMyComments},
		// A wiki page's check (docs/adr/0056): its editors check it, and
		// anyone who can read it marks it outdated.
		{"GET /api/documents/{id}/check", content, s.handleDocumentCheck},
		{"POST /api/documents/{id}/check", content, s.handleMarkCheck},
		// What AI tools could not find (docs/adr/0058): for those who can
		// read a page in the gap's folder.
		{"GET /api/gaps", content, s.handleGaps},
		{"POST /api/gaps/{id}/close", content, s.handleCloseGap},
		// A person's chat (adr/0050): sending and deciding answer as
		// server-sent events.
		{"GET /api/chat", content, s.handleChatState},
		{"POST /api/chat/messages", content, s.handleChatSend},
		{"POST /api/chat/decide", content, s.handleChatDecide},
		{"POST /api/chat/start-over", content, s.handleChatStartOver},
		// The model the chat starts with (adr/0072).
		{"PUT /api/chat/model", content, s.handleChatModel},
		// The chat's memory (adr/0052): an answer marked wrong, memory on
		// or off, last night undone, its note put away.
		{"POST /api/chat/wrong", content, s.handleChatWrong},
		{"POST /api/chat/memory", content, s.handleChatMemory},
		{"POST /api/chat/memory/undo", content, s.handleChatMemoryUndo},
		{"POST /api/chat/memory/dismiss", content, s.handleChatMemoryDismiss},
		// The keeper (adr/0063): a person's own switch, what its last night
		// left, and the proposals it holds for them to send on, apply or drop.
		{"GET /api/chat/keeper", content, s.handleChatKeeper},
		{"POST /api/chat/keeper", content, s.handleSetChatKeeper},
		{"POST /api/chat/keeper/dismiss", content, s.handleChatKeeperDismiss},
		{"POST /api/chat/keeper/proposals/{id}", content, s.handleDecideProposal},
		{"GET /api/chat/conversations/{id}", content, s.handleChatConversation},
		// An answer runs on the server (adr/0070): follow it again from
		// an event, stop it, mark the conversation seen.
		{"GET /api/chat/conversations/{id}/stream", content, s.handleChatStream},
		{"POST /api/chat/conversations/{id}/stop", content, s.handleChatStop},
		// What the desktop app ran in the person's folder (adr/0071).
		{"POST /api/chat/conversations/{id}/local", content, s.handleChatLocal},
		{"POST /api/chat/conversations/{id}/seen", content, s.handleChatSeen},
		{"POST /api/chat/conversations/{id}/sessions", content, s.handleChatStartSub},
		{"POST /api/chat/conversations/{id}/fork", content, s.handleChatFork},
		{"POST /api/chat/conversations/{id}/close", content, s.handleChatClose},
		// One of the person's answers read aloud (adr/0054).
		{"GET /api/chat/messages/{id}/speech", content, s.handleAnswerSpeech},
		{"GET /api/chat/messages/{id}/speech/{n}", content, s.handleAnswerSpeechPiece},

		{"POST /api/questions", content, s.handlePutQuestion},
		{"GET /api/me/questions", content, s.handleMyQuestions},
		{"GET /api/questions/{id}", content, s.handleGetQuestion},
		{"POST /api/questions/{id}/answer", content, s.handleAnswerQuestion},
		{"POST /api/questions/{id}/withdraw", content, s.handleWithdrawQuestion},

		// Groups. Listing is open -- a person sharing a document needs to know
		// which groups exist, and management runs them -- but changing them is
		// management's.
		{"GET /api/groups", authed, s.handleListGroups},
		{"GET /api/groups/{id}/members", authed, s.handleGroupMembers},
		{"GET /api/me/groups", content, s.handleMyGroups},
		// Who a person can name when sharing: the people they could already
		// learn about, never the whole roster, which is management's.
		{"GET /api/me/people", content, s.handleMyPeople},
		// The agents a person answers for, and so may share with (adr/0021).
		{"GET /api/me/agents", content, s.handleMyAgents},
		// An agent's page, for its responsible people only: what it knows,
		// what it wrote and read, and who viewed as it.
		{"GET /api/agents/{id}", content, s.handleAgentPage},
		{"DELETE /api/agents/{id}/knowledge/{doc}", content, s.handleRemoveFromAgent},
		// Asking an agent (adr/0051): its responsible people give it
		// instructions and a model, share asking it, and read its questions.
		{"GET /api/agents/{id}/asking", content, s.handleAgentAsking},
		{"PUT /api/agents/{id}/asking", content, s.handleSetAgentAsking},
		{"POST /api/agents/{id}/askers", content, s.handleShareAsking},
		{"DELETE /api/agents/{id}/askers/{with}", content, s.handleUnshareAsking},
		{"GET /api/agents/{id}/questions", content, s.handleAgentQuestions},
		{"GET /api/agents/{id}/answers", content, s.handleAgentAnswers},
		{"PUT /api/agents/{id}/answers", content, s.handleSetAgentAnswers},
		// Improve (adr/0053): try a change to an agent's instructions, or to
		// a page an automation's asks are given, on past work, and suggest it.
		{"GET /api/agents/{id}/improve", content, s.handleImproveAgentSetup},
		{"POST /api/agents/{id}/improve", content, s.handleImproveAgent},
		{"GET /api/automations/{id}/improve", content, s.handleImproveAutomationSetup},
		{"POST /api/automations/{id}/improve", content, s.handleImproveAutomation},
		{"GET /api/improvements/{id}", content, s.handleImprovement},

		// Running the instance. The paths predate management and are kept so
		// a console speaking to an older CoDNA keeps working; what is new
		// lives under /api/manage/.
		{"POST /api/users", manage, s.handleCreateUser},
		{"GET /api/users", manage, s.handleListUsers},
		{"POST /api/users/{id}/active", manage, s.handleSetUserActive},
		{"POST /api/users/{id}/role", manage, s.handleSetUserRole},
		{"POST /api/users/{id}/password", manage, s.handleSetUserPassword},
		{"POST /api/users/{id}/sessions/revoke", manage, s.handleSignOutUser},
		// Someone and what they own; and handing it on when they have left.
		{"GET /api/users/{id}", manage, s.handleGetUser},
		{"POST /api/users/{id}/transfer", manage, s.handleTransfer},
		// Service tokens: management's credentials.
		{"POST /api/tokens", manage, s.handleCreateToken},
		{"GET /api/tokens", manage, s.handleListTokens},
		{"DELETE /api/tokens/{id}", manage, s.handleRevokeToken},
		// How the instance is doing, and what the outbox gave up on.
		{"GET /api/admin/status", watch, s.handleStatus},
		{"GET /api/admin/events/dead", manage, s.handleDeadEvents},
		{"POST /api/admin/events/{id}/retry", manage, s.handleRetryEvent},
		{"POST /api/groups", manage, s.handleCreateGroup},
		{"PATCH /api/groups/{id}", manage, s.handleUpdateGroup},
		{"DELETE /api/groups/{id}", manage, s.handleDeleteGroup},
		{"POST /api/groups/{id}/members", manage, s.handleAddGroupMember},
		{"DELETE /api/groups/{id}/members", manage, s.handleRemoveGroupMember},
		// What management has done.
		{"GET /api/manage/audit", manage, s.handleManagementAudit},
		// Break-glass without reading: documents by what management may know
		// of them, and what it may do about one.
		{"GET /api/manage/documents", manage, s.handleFindDocuments},
		{"GET /api/manage/documents/{id}", manage, s.handleDocumentMetadata},
		{"DELETE /api/manage/documents/{id}/access", manage, s.handleUnshare},
		{"POST /api/manage/documents/{id}/quarantine", manage, s.handleQuarantine},
		{"POST /api/manage/documents/{id}/release", manage, s.handleRelease},
		// How the instance is used, by week and by person: counts only.
		{"GET /api/manage/usage", watch, s.handleUsage},
		// What automations may reach outside CoDNA (adr/0023): the
		// capabilities management switches on, and the connections it makes;
		// {ref} is an id or a name.
		{"GET /api/manage/automations/capabilities", manage, s.handleAutomationCapabilities},
		{"PUT /api/manage/automations/capabilities", manage, s.handleSetAutomationCapabilities},
		{"GET /api/manage/connections", manage, s.handleListConnections},
		{"POST /api/manage/connections", manage, s.handleCreateConnection},
		{"GET /api/manage/connections/{ref}", manage, s.handleGetConnection},
		{"PATCH /api/manage/connections/{ref}", manage, s.handleUpdateConnection},
		{"DELETE /api/manage/connections/{ref}", manage, s.handleDeleteConnection},
		{"POST /api/manage/connections/{ref}/test", manage, s.handleTestConnection},
		{"GET /api/manage/connections/{ref}/uses", manage, s.handleConnectionUses},
		{"POST /api/manage/connections/{ref}/address", manage, s.handleNewAddress},
		{"GET /api/manage/oauth-apps", manage, s.handleOAuthApps},
		{"POST /api/manage/oauth-apps", manage, s.handleCreateOAuthApp},
		{"PATCH /api/manage/oauth-apps/{name}", manage, s.handleUpdateOAuthApp},
		{"DELETE /api/manage/oauth-apps/{name}", manage, s.handleDeleteOAuthApp},
		{"GET /api/manage/connections/{ref}/requests", manage, s.handleConnectionRequests},
		// Whether members make their own connections, and where theirs may
		// point (adr/0025).
		{"GET /api/manage/connection-policy", manage, s.handleConnectionPolicy},
		{"PATCH /api/manage/connection-policy", manage, s.handleSetConnectionPolicy},
		// Whether a page's reads name who each AI tool read it for (adr/0033).
		{"GET /api/manage/reads-policy", manage, s.handleReadsPolicy},
		{"PATCH /api/manage/reads-policy", manage, s.handleSetReadsPolicy},
		// The people whose skills reach others' AI tools (adr/0022).
		{"GET /api/manage/skill-writers", manage, s.handleSkillWriters},
		{"PUT /api/manage/skill-writers", manage, s.handleSetSkillWriters},
		// The models automations ask (adr/0026): the keys, which models may
		// be chosen, the month's budget and prices, and everyone's use.
		{"GET /api/manage/model", manage, s.handleManageModels},
		{"PATCH /api/manage/model", manage, s.handleSetModels},
		{"PUT /api/manage/model/keys/{provider}", manage, s.handleSetModelKey},
		{"DELETE /api/manage/model/keys/{provider}", manage, s.handleRemoveModelKey},
		{"GET /api/manage/model/usage", watch, s.handleModelUsage},
		// The chat's budgets (adr/0050): everyone's default, a person's
		// own ({person} is an id or an email), and what each spent.
		// Search by meaning (adr/0064): the switch, the embedding model, how
		// close counts, how far embedding has got and what it cost.
		{"GET /api/manage/search", manage, s.handleManageSearch},
		{"PATCH /api/manage/search", manage, s.handleSetManageSearch},
		{"GET /api/manage/chat", manage, s.handleManageChat},
		{"PATCH /api/manage/chat", manage, s.handleSetManageChat},
		{"PUT /api/manage/chat/budgets/{person}", manage, s.handleSetChatBudget},
		{"PUT /api/manage/chat/groups/{group}", manage, s.handleSetChatGroup},
		// Agents (adr/0021): made, named and ended by management; {id} is an
		// id or a slug.
		{"POST /api/manage/agents", manage, s.handleCreateAgent},
		{"GET /api/manage/agents", manage, s.handleListAgents},
		{"GET /api/manage/agents/{id}", manage, s.handleGetAgent},
		{"PATCH /api/manage/agents/{id}", manage, s.handleUpdateAgent},
		{"PUT /api/manage/agents/{id}/responsible", manage, s.handleSetAgentResponsible},
		{"DELETE /api/manage/agents/{id}", manage, s.handleDeleteAgent},
		{"GET /api/manage/agents/{id}/asking", manage, s.handleAgentAsking},
		{"PUT /api/manage/agents/{id}/cap", manage, s.handleSetAgentCap},
		{"GET /api/manage/agents/{id}/answers", manage, s.handleAgentAnswers},
		{"PUT /api/manage/agents/{id}/answers", manage, s.handleSetAgentAnswers},
	}
}

// Routes returns the API handler, mounted under /api.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		h := rt.handler
		if rt.class == content {
			if viewableAsAgent[rt.pattern] {
				h = s.viewAs(h)
			} else {
				h = s.notWhileViewing(h)
			}
		}
		if costly[rt.pattern] {
			h = s.limitPerson(h)
		}
		mux.Handle(rt.pattern, s.notLoadedInAPage(rt.pattern, s.notFromAForm(rt.pattern, s.guard(rt.class, h))))
	}
	return chain(mux,
		recoverPanic(s.log),
		requestID,
		requestLogger(s.log),
		s.sameOrigin,
		s.authenticate,
	)
}

func (s *Server) guard(c routeClass, h http.HandlerFunc) http.Handler {
	switch c {
	case public:
		return h
	case authed:
		return s.requireAuth(s.notWatching(h))
	case content:
		return s.requireAuth(s.notWatching(s.content(h)))
	case manage:
		return s.requireAuth(s.notWatching(s.requireManagement(h)))
	case watch:
		return s.requireAuth(s.requireManagement(h))
	}
	panic("api: a route with no class: " + string(c))
}

// RouteClasses is every route pattern and its class, for the tests that check
// each class holds for every route in it rather than for the ones someone
// remembered to test.
func (s *Server) RouteClasses() map[string]string {
	out := map[string]string{}
	for _, rt := range s.routes() {
		out[rt.pattern] = string(rt.class)
	}
	return out
}
