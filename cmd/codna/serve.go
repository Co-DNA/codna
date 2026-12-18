package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/importer"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/live"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/maintenance"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/meaning"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/plugin"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/ratelimit"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/speech"
	"github.com/Co-DNA/codna/internal/status"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/teams"
	"github.com/Co-DNA/codna/internal/transcribe"
	usagecount "github.com/Co-DNA/codna/internal/usage"
	"github.com/Co-DNA/codna/internal/version"
	"github.com/Co-DNA/codna/web"
)

// serve runs the HTTP server. The API, MCP endpoint, workers, scheduler, and
// embedded UI all attach here as they are built (M3-M6). Today it serves health
// probes and reports honestly that the rest is not implemented — which is
// enough to validate a Compose, Kubernetes, or systemd deployment end to end
// before there is an application to deploy.
func serve(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	if err := parseAll(flags, args); err != nil || flags.NArg() != 0 {
		return errUsage
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.RequireServeSecrets(); err != nil {
		return err
	}

	log := newLogger(cfg)
	log.Info("starting", "version", version.String(), "addr", cfg.Addr, "env", cfg.Env)
	if dev := cfg.DevelopmentSecrets(); len(dev) > 0 && cfg.Env != "development" {
		// compose.yaml's values, taken somewhere that is not a developer's
		// machine. Said on every start until they are changed.
		log.Warn("this instance runs outside development with a password that CoDNA's repository publishes: change it",
			"settings", strings.Join(dev, ", "))
	}

	if cfg.Env == "development" && !cfg.Local() {
		// Development is the default, so this is also an instance on a server
		// that was never told it is one. Said on every start.
		log.Warn("CODNA_ENV is development, which is for a developer's own machine, but CODNA_PUBLIC_URL is not this machine: set CODNA_ENV=production",
			"public_url", cfg.PublicURL, "secure_cookies", cfg.SecureCookies())
	}

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer st.Close()
	log.Info("database connected")
	if err := checkBuiltins(ctx, st); err != nil {
		return err
	}

	searchClient := search.New(search.Config{
		URL: cfg.TypesenseURL, APIKey: cfg.TypesenseAPIKey, Alias: cfg.SearchCollection,
	})
	// Creating the collection on boot rather than on first write, so a
	// misconfigured Typesense fails at startup instead of on somebody's first
	// search.
	if err := searchClient.Ensure(ctx); err != nil {
		return fmt.Errorf("prepare search index: %w", err)
	}
	log.Info("search index ready")

	// Services. Each owns its rules; the API layer below is transport only.
	var oidcOpts []auth.Option
	if cfg.OIDCIssuer != "" {
		oidcOpts = append(oidcOpts, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
			Issuer:               cfg.OIDCIssuer,
			Audience:             cfg.OIDCAudience,
			AutoProvision:        cfg.OIDCAutoProvision,
			AutoProvisionDomains: cfg.OIDCAutoProvisionDomains,
			TrustUnverifiedEmail: cfg.OIDCTrustUnverifiedEmail,
			WebSignIn:            cfg.OIDCWebClientID != "",
			EmailClaim:           cfg.OIDCEmailClaim,
			NameClaim:            cfg.OIDCNameClaim,
		})))
		log.Info("identity provider configured", "issuer", cfg.OIDCIssuer)
		if cfg.OIDCAutoProvision && cfg.OIDCWebClientID == "" {
			// People are made at the web sign-in and nowhere else, and this
			// instance has none through the provider.
			log.Warn("CODNA_OIDC_AUTO_PROVISION is on, but nobody signs in to the web app through the identity provider, " +
				"and a token to the API or /mcp makes no one: set CODNA_OIDC_WEB_CLIENT_ID, or add people yourself")
		}
	} else {
		// Worth saying out loud: without an issuer the MCP endpoint cannot
		// authenticate anybody, and the failure would otherwise only show up
		// as a confusing 503 on a client's first call.
		log.Warn("no identity provider configured; token authentication is unavailable",
			"hint", "set CODNA_OIDC_ISSUER, or run `podman compose --profile dev up -d` for a local one")
	}

	// With single sign-on on the web, a manage token never sets a password:
	// one it chose would be a way to sign in as somebody.
	oidcOpts = append(oidcOpts, auth.WithWebSSO(cfg.SSOEnabled()), auth.WithSessionTTL(cfg.SessionTTL))
	authService := auth.New(st, oidcOpts...)
	documentService := document.New(st, document.WithPurgeAfter(cfg.PurgeAfter))
	// Every search the API and MCP serve is confirmed against Postgres by the
	// same policy as opening a document; the index alone can lag behind.
	searcher := search.NewSearcher(searchClient, documentService, log)
	sharingService := sharing.New(st)
	notifyService := notify.NewService(st, documentService)

	// The instance id is written by the first migration and never changes;
	// it is read once here. An older database without it needs `migrate up`,
	// and that is a clearer failure at boot than a missing field later.
	instanceID, err := st.GetSetting(ctx, "instance_id")
	if err != nil {
		return fmt.Errorf("read instance id (run `codna migrate up`?): %w", err)
	}
	instance := api.Instance{ID: instanceID, OrgName: cfg.OrgName, PublicURL: cfg.PublicURL}
	// The same condition that serves /mcp below, so the web UI never offers
	// to connect an agent to an endpoint that is not there.
	if cfg.MCPEnabled() {
		instance.MCP = &api.MCPConnect{
			URL:                  strings.TrimRight(cfg.PublicURL, "/") + "/mcp",
			ClientID:             cfg.MCPClientID,
			ClientSecretRequired: cfg.MCPClientSecretRequired,
			CallbackPort:         cfg.MCPCallbackPort,
		}
	}
	// The plugin for Claude Code (docs/adr/0062), where agents can connect
	// and the address is https: Claude Code takes a plugin's zip from nowhere
	// else.
	var claudePlugin *plugin.Plugin
	if cfg.MCPEnabled() {
		if claudePlugin, err = plugin.New(cfg.PublicURL, cfg.OrgName); err != nil {
			return err
		}
		if claudePlugin != nil {
			instance.Plugin = &api.PluginInstall{
				Name:        claudePlugin.Name,
				Marketplace: "claude plugin marketplace add " + claudePlugin.MarketplaceURL,
				Install:     claudePlugin.InstallCommand(),
			}
		}
	}
	startedAt := time.Now().UTC()

	peopleService := people.New(st, people.WithAgentIssuer(cfg.OIDCIssuer))
	// Questions put to people (docs/adr/0045).
	questionService := question.New(st)
	// Comments beside a page (docs/adr/0048).
	commentService := comment.New(st, documentService)
	// A wiki page's check (docs/adr/0056).
	checkService := check.New(st, documentService, check.WithLogger(log))
	// What AI tools could not find (docs/adr/0058).
	gapService := gap.New(st, documentService)

	// Compiled once at startup rather than lazily, so the half-second wasm
	// compile is charged to boot instead of to whoever's script fires first.
	runtime := sandbox.NewQuickJS()
	runtime.Warm()

	automationService := automation.NewService(st, runtime).WithLimits(sandboxLimits(cfg))

	// Where automations may post (docs/adr/0023). Without CODNA_SECRETS_KEY
	// the box is nil, and management cannot make a connection.
	box, err := secrets.New(cfg.SecretsKey)
	if err != nil {
		return err
	}
	// And whom they may email: with CODNA_SMTP_URL and CODNA_MAIL_FROM,
	// management can switch email on; without, it cannot.
	mailSettings, err := mail.Parse(cfg.SMTPURL, cfg.MailFrom)
	if err != nil {
		return err
	}
	var mailer *mail.Sender
	if mailSettings != nil {
		mailer = mail.New(*mailSettings)
	}
	// The models scripts ask (docs/adr/0026), on the instance's own keys,
	// sealed in the same box.
	var modelOpts []model.Option
	if len(cfg.ModelURLs) > 0 {
		// Development only: config refuses it otherwise.
		modelOpts = append(modelOpts, model.WithBaseURLs(cfg.ModelURLs))
		log.Warn("model providers are pointed elsewhere, for tests", "urls", cfg.ModelURLs)
	}
	modelService := model.New(st, box, modelOpts...)
	automationService.WithModels(modelService)
	connectionService := connection.New(st, box, connection.WithMail(mailSettings), connection.WithSharing(sharingService),
		connection.WithPrivateSources(cfg.SourcesPrivate), connection.WithModelKeys(modelService.Ready),
		connection.WithPublicURL(cfg.PublicURL))
	automationService.WithConnections(connectionService)
	// A scope of one page is found as the automation's owner (docs/adr/0055).
	automationService.WithDocuments(documentService)
	questionService.WithConnections(connectionService, cfg.PublicURL)

	blobs, err := storage.Open(cfg.StorageDriver, cfg.StoragePath)
	if err != nil {
		return fmt.Errorf("open blob storage: %w", err)
	}
	ingestService := ingest.New(st, blobs, ingest.WithMaxBytes(cfg.MaxUploadBytes))
	readPDFsApart(log)
	// Pages' images and PDFs, under the same storage root as the originals
	// (docs/adr/0015).
	fileService := attachment.New(st, blobs, documentService)
	dashboardService := dashboard.New(st, documentService, fileService)

	automationRunner := automation.NewRunner(st, documentService, sharingService,
		authService, runtime,
		automation.WithLimits(sandboxLimits(cfg)),
		automation.WithLogger(log),
		automation.WithConnections(connectionService),
		automation.WithModels(modelService),
		automation.WithDashboards(dashboardService),
		automation.WithChecks(checkService),
		automation.WithPublicURL(cfg.PublicURL),
	)

	// Imports read export archives in the background, beside the outbox
	// worker: a large one takes longer than a request should wait. The
	// images an export holds become its pages' own files.
	importLimits := importer.DefaultLimits
	importLimits.MaxArchiveBytes = cfg.MaxImportBytes
	importLimits.MaxEntryBytes = cfg.MaxUploadBytes
	importService := importer.New(st, ingestService, fileService,
		importer.WithLimits(importLimits),
		importer.WithTempDir(importTempDir(cfg.StoragePath, log)),
		importer.WithLogger(log),
	)

	// Recordings become raw transcripts through the transcription service,
	// when there is one, in the background: a meeting takes as long to
	// transcribe as it does. Their pieces and originals share the storage
	// root with everything else (docs/adr/0017).
	recordingOpts := []recording.Option{
		recording.WithMaxBytes(cfg.MaxRecordingBytes), recording.WithLogger(log),
	}
	// The same service reads pages and chat answers aloud, when its policy
	// says it does, and the audio it answers is kept beside the rest
	// (docs/adr/0054).
	var speechService *speech.Service
	if cfg.TranscribeURL != "" {
		transcriber, err := transcribe.New(cfg.TranscribeURL, cfg.TranscribeToken, nil)
		if err != nil {
			return err
		}
		recordingOpts = append(recordingOpts, recording.WithTranscriber(transcriber))
		speechService = speech.New(st, blobs, transcriber, speech.WithLogger(log))
		log.Info("recordings are transcribed", "service", cfg.TranscribeURL)
	}
	// Meetings are held through the meetings service, when there is one, and
	// recorded into raw as recordings are (docs/adr/0018).
	if cfg.MeetURL != "" {
		meetings, err := meet.New(cfg.MeetURL, cfg.MeetToken, nil)
		if err != nil {
			return err
		}
		recordingOpts = append(recordingOpts, recording.WithMeetings(meetings, workspaceName(cfg), cfg.PublicURL))
		log.Info("meetings are held", "service", cfg.MeetURL)
	}
	recordingService := recording.New(st, ingestService, blobs, recordingOpts...)

	// Files scripts fetch from connections, kept as recordings as their
	// owners' uploads are (docs/adr/0055), one at a time beside the outbox.
	mediaImporter := connection.NewImporter(st, connectionService,
		func(ctx context.Context, owner uuid.UUID, in connection.Filing, body io.Reader) (connection.Filed, error) {
			actor, err := authService.ActorByID(ctx, owner)
			if err != nil {
				return connection.Filed{}, domain.ErrNotFound
			}
			got, err := recordingService.Imported(ctx, actor, recording.Import{
				Filename: in.Filename, Title: in.Title, Into: in.Into, Tags: in.Tags, Connection: in.Connection,
			}, body)
			if err != nil {
				return connection.Filed{}, err
			}
			if got.Document == nil {
				return connection.Filed{}, errors.New("the recording was kept without a page")
			}
			return connection.Filed{Document: *got.Document, Address: got.Address, Bytes: got.Bytes}, nil
		}, connection.ImporterLogger(log))

	// The outbox worker runs in-process. Everything derived -- the index, the
	// link graph, automations -- converges from here; see docs/architecture.md.
	pageIndexer := indexer.New(st, searchClient)
	// Search by meaning (docs/adr/0064): off until management switches it
	// on. The searcher asks it for each query's vector, and a worker embeds
	// pages in the background.
	meaningService := meaning.New(st, modelService, searchClient, pageIndexer, log)
	searcher.SetMeaning(meaningService)
	worker := outbox.New(st,
		[]outbox.Consumer{
			pageIndexer,
			linkgraph.New(st),
			// Runs after the link resolver in the same batch, so the edges it
			// reports on have already moved to stale_text or broken.
			notify.New(st),
			// A document arriving in a folder its owner shares is shared.
			sharing.NewFolderConsumer(st, sharingService, authService),
			// Last: an automation may share or tag, and doing so emits its own
			// events rather than needing the earlier consumers to re-run.
			automation.NewConsumer(st, documentService, automationRunner, authService, log),
			// The posts runs made, carried out once those runs committed.
			connection.NewDeliverer(st, connectionService, connection.WithLogger(log)),
			// And the emails.
			connection.NewEmailDeliverer(st, connectionService, mailer, cfg.OrgName, cfg.PublicURL,
				connection.EmailLogger(log)),
			// And the asks, whose answers are pages.
			model.NewWorker(st, modelService, documentService, authService, log),
			// And the imports, which the importer makes beside the outbox.
			mediaImporter,
		},
		outbox.WithLogger(log),
	)

	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		if err := worker.Run(workerCtx); err != nil {
			log.Error("outbox worker exited", "error", err)
		}
	}()

	importsDone := make(chan struct{})
	go func() {
		defer close(importsDone)
		if err := importService.Run(workerCtx); err != nil {
			log.Error("import worker exited", "error", err)
		}
	}()

	mediaImportsDone := make(chan struct{})
	go func() {
		defer close(mediaImportsDone)
		if err := mediaImporter.Run(workerCtx); err != nil {
			log.Error("media importer exited", "error", err)
		}
	}()

	recordingsDone := make(chan struct{})
	go func() {
		defer close(recordingsDone)
		if err := recordingService.Run(workerCtx); err != nil {
			log.Error("recording worker exited", "error", err)
		}
	}()

	// Teams recordings, fetched for the people listed, when the company's
	// Entra app is given (docs/adr/0041). The advisory lock lets only one
	// replica fetch at a time.
	teamsDone := make(chan struct{})
	// Home says how fetching goes, wherever it runs.
	var teamsWatcher *teams.Watcher
	if cfg.Teams.Enabled() {
		teamsWatcher = teams.NewWatcher(st, cfg.Teams.Interval)
	}
	if cfg.Teams.Enabled() {
		graph := teams.NewGraph(cfg.Teams.TenantID, cfg.Teams.ClientID, cfg.Teams.ClientSecret)
		opts := []teams.Option{teams.WithInterval(cfg.Teams.Interval), teams.WithLogger(log),
			teams.WithSharing(sharingService, cfg.Teams.ShareInvited)}
		for _, t := range cfg.Teams.Tenants()[1:] {
			opts = append(opts, teams.WithTenant(teams.NewGraph(t.TenantID, t.ClientID, t.ClientSecret), t.Organisers))
		}
		importer := teams.New(st, graph, recordingService, cfg.Teams.Organisers, opts...)
		go func() {
			defer close(teamsDone)
			if err := importer.Run(workerCtx); err != nil {
				log.Error("teams importer exited", "error", err)
			}
		}()
	} else {
		close(teamsDone)
	}

	// Retention jobs. Safe on every replica for the same reason as the
	// scheduler: a Postgres advisory lock means only one of them runs at a time.
	maintainer := maintenance.New(st, authService, maintenance.Config{
		EventRetention: cfg.EventRetention,
	}, maintenance.WithLogger(log), maintenance.WithBlobs(blobs), maintenance.WithChecks(checkService))
	maintenanceDone := make(chan struct{})
	go func() {
		defer close(maintenanceDone)
		if err := maintainer.Run(workerCtx); err != nil {
			log.Error("maintenance exited", "error", err)
		}
	}()

	// Questions put to people expire and are reminded of here (docs/adr/0045).
	// Safe on every replica: each one is claimed before it is touched.
	sweeperDone := make(chan struct{})
	go func() {
		defer close(sweeperDone)
		if err := questionService.RunSweeper(workerCtx, 30*time.Second, log); err != nil {
			log.Error("question sweeper exited", "error", err)
		}
	}()

	// The scheduler is safe to run on every replica: due automations are
	// claimed under a row lock, so several instances share the work rather
	// than duplicating it.
	scheduler := automation.NewScheduler(st, automationRunner,
		automation.WithSchedulerLogger(log))
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		if err := scheduler.Run(workerCtx); err != nil {
			log.Error("automation scheduler exited", "error", err)
		}
	}()

	// Live updates: one connection listening for what changed, and every open
	// page's stream waiting on the hub. It stops with the signal rather than
	// after the drain below, and the streams end with it: Shutdown waits for
	// every connection to go idle, and a stream never does by itself.
	liveHub := live.New(st, live.WithLogger(log))
	liveDone := make(chan struct{})
	go func() {
		defer close(liveDone)
		liveHub.Run(ctx)
	}()

	mux := http.NewServeMux()

	// Liveness: is the process alive? Deliberately checks nothing else. A
	// database blip must not cause Kubernetes to restart every pod, which turns
	// a recoverable dependency outage into an outage of CoDNA as well.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": version.Version})
	})

	// Readiness: should this instance receive traffic? Checks the dependencies
	// a request actually needs, so a pod with a broken database is removed from
	// the Service rather than serving errors.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		checkCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		ready, checks := readyChecks(checkCtx, log, map[string]func(context.Context) error{
			"postgres":  st.Pool().Ping,
			"typesense": func(ctx context.Context) error { return pingTypesense(ctx, cfg) },
		})

		body := map[string]any{"ready": ready, "checks": checks}
		// A healthy Postgres and Typesense do not mean derived state is
		// current, so the backlog is reported alongside them. It does not fail
		// readiness: an instance with a backlog still serves reads correctly.
		if backlog, err := worker.Backlog(checkCtx); err == nil {
			body["outbox_backlog"] = backlog
		}

		status := http.StatusOK
		if !ready {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, body)
	})

	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version": version.Version, "banner": version.String(),
			// Public on purpose: the UI shows the organisation's name on the
			// login page, before anyone has signed in.
			"org_name": cfg.OrgName,
			// Whether the login page offers "Continue with SSO".
			"sso": cfg.SSOEnabled(),
		})
	})

	var sso *api.SSOConfig
	if cfg.SSOEnabled() {
		sso = &api.SSOConfig{
			ClientID: cfg.OIDCWebClientID, ClientSecret: cfg.OIDCWebClientSecret,
			PublicURL: cfg.PublicURL, Key: []byte(cfg.SessionSecret),
		}
	}

	// Who signs in, uses the web app and calls which tools: counts the API
	// and the MCP endpoint both add to, and management reads.
	usageService := usagecount.New(st, log)
	// Which AI tool read or edited a page (docs/adr/0033).
	readsService := reads.New(st, log)

	// CoDNA's MCP tools. Served at /mcp when an identity provider is set
	// (below); built either way, because each person's chat reaches the same
	// tools in this process, as them (docs/adr/0050).
	// One person's uploads and model-backed calls are counted together,
	// whether they come from the web app or their AI tool.
	costlyLimit := ratelimit.New(cfg.RateCostly)
	mcpSrv := mcpserver.New(mcpserver.Config{
		Costly: costlyLimit,
		Auth:   authService, Documents: documentService, Sharing: sharingService,
		Notify: notifyService, Search: searcher, Logger: log,
		Ingest:      ingestService,
		Recordings:  recordingService,
		Files:       fileService,
		Dashboards:  dashboardService,
		Automations: automationService,
		Runner:      automationRunner,
		Connections: connectionService,
		Models:      modelService,
		People:      peopleService,
		Suggest:     suggest.New(st, documentService),
		Questions:   questionService,
		Comments:    commentService,
		Checks:      checkService,
		Gaps:        gapService,
		Usage:       usageService,
		Reads:       readsService,
		PublicURL:   cfg.PublicURL, PublicURLAliases: cfg.PublicURLAliases, OIDCIssuer: cfg.OIDCIssuer,
		// Whose knowledge base this is: the server's title and the first
		// line of its instructions, so an agent connected to two CoDNA instances
		// can tell them apart.
		OrgName: cfg.OrgName,
	})
	// A person's chat (docs/adr/0050): on the instance's models, within a
	// budget of their own, through the MCP tools above.
	chatService := chat.New(st, modelService, mcpSrv, chat.WithOrgName(cfg.OrgName), chat.WithLogger(log), chat.WithDocuments(documentService),
		chat.WithSharing(sharingService), chat.WithSuggestions(suggest.New(st, documentService)), chat.WithAutomations(automationService))
	// The agents a person may ask (docs/adr/0051), through the same tools.
	mcpSrv.SetAsking(chatService)

	// Chat answers run on the server, not in the request that asked
	// (docs/adr/0070). They stop with the signal, like the live streams,
	// so the streams following them end and the drain below is quick; an
	// answer cut short says CoDNA restarted.
	answersDone := make(chan struct{})
	go func() {
		defer close(answersDone)
		_ = chatService.RunAnswers(ctx)
	}()

	// Each person's chat learns into their memory each night (docs/adr/0052).
	// Safe on every replica: each person's night is claimed before it runs.
	nightsDone := make(chan struct{})
	go func() {
		defer close(nightsDone)
		if err := chatService.RunNights(workerCtx, 5*time.Minute); err != nil {
			log.Error("chat memory nights exited", "error", err)
		}
	}()

	// Pages are embedded in the background where search by meaning is on
	// (docs/adr/0064).
	embeddingDone := make(chan struct{})
	go func() {
		defer close(embeddingDone)
		if err := meaningService.Run(workerCtx, 20*time.Second); err != nil {
			log.Error("embedding pages exited", "error", err)
		}
	}()

	apiServer := api.New(api.Config{
		Auth: authService, Documents: documentService, Sharing: sharingService,
		Notify: notifyService, Search: searcher, Logger: log,
		Ingest: ingestService, Imports: importService, Recordings: recordingService, Teams: teamsWatcher, Automations: automationService, Runner: automationRunner, Connections: connectionService,
		Models:     modelService,
		People:     peopleService,
		Suggest:    suggest.New(st, documentService),
		Questions:  questionService,
		Comments:   commentService,
		Checks:     checkService,
		Gaps:       gapService,
		Files:      fileService,
		Dashboards: dashboardService,
		Chat:       chatService,
		Meaning:    meaningService,
		Speech:     speechService,
		Instance:   instance,
		Status: status.New(st, status.Config{
			MaxAttempts: outbox.MaxAttempts, StartedAt: startedAt, OrgName: cfg.OrgName, InstanceID: instanceID,
			Maintenance: maintenanceReporter{maintainer},
			// Non-secret only. A console shows these; nothing here would help
			// an attacker who had them.
			Settings: map[string]any{
				"env":                         cfg.Env,
				"storage_driver":              cfg.StorageDriver,
				"max_upload_bytes":            cfg.MaxUploadBytes,
				"max_import_bytes":            cfg.MaxImportBytes,
				"purge_after":                 cfg.PurgeAfter.String(),
				"event_retention":             cfg.EventRetention.String(),
				"oidc_configured":             cfg.OIDCIssuer != "",
				"oidc_auto_provision":         cfg.OIDCAutoProvision,
				"oidc_auto_provision_domains": cfg.OIDCAutoProvisionDomains,
				"session_ttl":                 cfg.SessionTTL.String(),
				"oidc_trust_unverified_email": cfg.OIDCTrustUnverifiedEmail,
				"automation_timeout":          cfg.AutomationLimit.Timeout.String(),
				"automation_max_actions":      cfg.AutomationLimit.MaxActions,
			},
		}),
		Exporter: export.New(st, documentService, blobs),
		Audit:    audit.New(st),
		// Break-glass without reading: management finds documents by
		// metadata, and unshares or quarantines them.
		Breakglass: breakglass.New(st),
		Live:       liveHub,
		Usage:      usageService,
		Reads:      readsService,
		// Secure cookies are required over HTTPS and impossible over plain
		// HTTP, which is how local development is served.
		SecureCookies: cfg.SecureCookies(),
		Limits: api.Limits{
			SignIn:  ratelimit.New(cfg.RateSignIn),
			Open:    ratelimit.New(cfg.RateOpen),
			Costly:  costlyLimit,
			Proxies: ratelimit.NewProxies(cfg.TrustedProxies),
		},
		SSO: sso, DesktopKey: []byte(cfg.SessionSecret),
	})
	mux.Handle("/api/", apiServer.Routes())
	// Where other apps send to an incoming connection (docs/adr/0027).
	mux.Handle("/in/", apiServer.IncomingRoutes())
	// Where a media link a script sent a connection is answered
	// (docs/adr/0055).
	mux.Handle(connection.MediaPath, apiServer.MediaRoutes())
	// Where a provider sends a person back after signing a connection in
	// (docs/adr/0032), the address registered with it.
	mux.Handle("GET "+connection.CallbackPath, apiServer.OAuthRoutes())

	// The web UI's sign-in through the identity provider. Only these two
	// paths: anything else under /auth stays the single-page app's.
	if ssoRoutes := apiServer.SSORoutes(); ssoRoutes != nil {
		mux.Handle("GET /auth/sso", ssoRoutes)
		mux.Handle("GET /auth/callback", ssoRoutes)
		log.Info("web sign-in through the identity provider enabled",
			"client_id", cfg.OIDCWebClientID, "public_client", cfg.OIDCWebClientSecret == "",
			"callback", strings.TrimRight(cfg.PublicURL, "/")+"/auth/callback")
	}

	// A desktop app's sign-in through the browser (docs/adr/0069): the page
	// it opens, and the form on it.
	mux.Handle("GET /auth/desktop", apiServer.DesktopRoutes())
	mux.Handle("POST /auth/desktop", apiServer.DesktopRoutes())

	// The MCP endpoint. Authentication is the SDK's bearer middleware wrapping
	// the same verifier the REST API uses, so an agent gets precisely the
	// permissions of the person whose token it holds.
	if cfg.MCPEnabled() {
		mcpSrv.Register(mux)
		if claudePlugin != nil {
			claudePlugin.Register(mux)
		}
		go announceTools(workerCtx, mcpSrv)
		log.Info("mcp endpoint ready",
			"url", strings.TrimRight(cfg.PublicURL, "/")+"/mcp",
			"tools", mcpSrv.ToolCount(), "org", cfg.OrgName)
	} else {
		log.Warn("mcp endpoint disabled: no identity provider configured")
	}

	mux.HandleFunc("GET /robots.txt", robotsTxt)

	// Discovery addresses nothing above answers are not found, as JSON. They
	// used to fall through to the web UI, whose HTML a client asking for
	// OAuth metadata reads as a broken server rather than an absent document.
	mux.HandleFunc("/.well-known/", notPublished)

	// The web UI, if it was built into this binary. Registered last so it only
	// catches what the API and MCP routes did not.
	if ui, built := web.Handler(); built {
		mux.Handle("/", ui)
		log.Info("web ui served from the binary")
	} else {
		log.Warn("web ui not built into this binary",
			"hint", "run `make web` to build it, or `make dev-web` to develop against a Vite server")
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": map[string]any{
					"code":    "ui_not_built",
					"message": "No web UI in this binary. Run `make web` to build it. The API is under /api.",
				},
			})
		})
	}

	// The API logs its own requests, with the actor attached, so this logger
	// skips /api to avoid two lines per request. It still covers the MCP
	// endpoint and the static UI.
	handler := noIndex(requestLogger(log, mux))
	if cfg.HTTPS() {
		handler = httpsOnly(handler)
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	// Drain in-flight requests before exiting. Kubernetes sends SIGTERM and
	// waits; using that window is the difference between a rolling update that
	// is invisible and one that drops requests.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	// Stop the worker only after HTTP has drained: an in-flight request may
	// still be writing events, and they should be picked up rather than left
	// for the next boot.
	stopWorker()
	for name, done := range map[string]chan struct{}{
		"outbox worker": workerDone, "automation scheduler": schedulerDone,
		"maintenance": maintenanceDone, "live updates": liveDone, "import worker": importsDone, "media importer": mediaImportsDone, "recording worker": recordingsDone, "teams importer": teamsDone, "question sweeper": sweeperDone, "chat memory nights": nightsDone, "chat answers": answersDone, "page embedding": embeddingDone,
	} {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			log.Warn("did not stop in time", "component", name)
		}
	}

	log.Info("stopped")
	return nil
}

func pingTypesense(ctx context.Context, cfg *config.Config) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.TypesenseURL+"/health", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-TYPESENSE-API-KEY", cfg.TypesenseAPIKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("typesense returned %s", resp.Status)
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("decode typesense health: %w", err)
	}
	if !body.OK {
		return errors.New("typesense reports not ok")
	}
	return nil
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}

	// Text for humans at a terminal, JSON everywhere else so log aggregators
	// get structured fields without configuration.
	if cfg.Env == "development" {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}

// A company's knowledge base is never a search result, nor something a model
// is trained on. Its sign-in page names the organisation, and its API answers
// a little before anyone signs in, so robots.txt asks every crawler to stay
// out, and every response says not to index it, for crawlers that fetch
// anyway or reach an address by a link.
func robotsTxt(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "User-agent: *\nDisallow: /\n")
}

func noIndex(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		next.ServeHTTP(w, r)
	})
}

// httpsOnly tells a browser that reached the instance to come back over
// https only, for a year: without it, the first request of a later visit can
// go out in plain http, where whoever is on the network answers it. For this
// host alone, not the domains under it, which are not this instance's to
// speak for. Sent only where the instance says it is reached over https.
func httpsOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

func requestLogger(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Health probes fire every few seconds and would bury everything else.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || loggedByTheAPI(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Info("request",
			"method", r.Method, "path", r.URL.Path,
			"status", rec.status, "duration", time.Since(start))
	})
}

// loggedByTheAPI is whether a path is served by one of the API's handlers
// (the two /auth paths when the web sign-in is on), whose own middleware
// logs it, knowing the actor and leaving an incoming connection's secret
// address out (adr/0027). Logging these here too wrote two lines for each,
// and for /in/ the second held the address in full.
func loggedByTheAPI(path string) bool {
	return strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/in/") || strings.HasPrefix(path, connection.MediaPath) ||
		path == connection.CallbackPath || path == "/auth/sso" || path == "/auth/callback"
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.NewResponseController reach the connection underneath, as
// the API's own recorder does (internal/api/middleware.go). The MCP endpoint
// streams through this one: without it every flush failed quietly, and an
// event written mid-stream -- the acknowledgement a client waits for after
// opening subscriptions/listen -- sat in a buffer until the client gave up,
// about 25 seconds later, on every connection.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// announceTools tells clients listening for changes to read the tool list
// again, a few times while they reconnect after this process started: one
// connected across a release holds the previous release's tools, and a tool
// whose input or output changed fails in it until it does.
func announceTools(ctx context.Context, srv *mcpserver.Server) {
	started := time.Now()
	for _, at := range []time.Duration{15 * time.Second, time.Minute, 5 * time.Minute} {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(started.Add(at))):
			srv.AnnounceTools()
		}
	}
}

// notPublished answers a discovery address nothing publishes at.
func notPublished(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": map[string]any{"code": "not_found", "message": "nothing is published here"},
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// sandboxLimits turns the operator's configuration into the bounds a single
// automation run gets.
func sandboxLimits(cfg *config.Config) sandbox.Limits {
	return sandbox.Limits{
		Timeout:     cfg.AutomationLimit.Timeout,
		MemoryBytes: cfg.AutomationLimit.MemoryBytes,
		MaxActions:  cfg.AutomationLimit.MaxActions,
		MaxReads:    cfg.AutomationLimit.MaxReads,
	}
}

// maintenanceReporter adapts the runner's report to what the status service
// asks for: just when it last ran.
type maintenanceReporter struct{ r *maintenance.Runner }

func (m maintenanceReporter) LastRun() (time.Time, bool) {
	report, ok := m.r.LastRun()
	return report.At, ok
}

// importTempDir is where archives are spooled while an import reads them:
// beside the originals, on the volume sized for them, rather than in the
// container's own small filesystem. What a crash left there is cleared.
func importTempDir(storagePath string, log *slog.Logger) string {
	dir := filepath.Join(storagePath, "tmp")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		log.Warn("import spool directory unavailable; using the system's", "dir", dir, "error", err)
		return ""
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		// A day old: a file younger may be another replica's, mid-import.
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour &&
			strings.HasPrefix(e.Name(), "codna-") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return dir
}

// workspaceName is what everyone in a meeting is told it is recorded into: the
// organisation's name, or where it is served when it has none.
func workspaceName(cfg *config.Config) string {
	if name := strings.TrimSpace(cfg.OrgName); name != "" {
		return name
	}
	if u, err := url.Parse(cfg.PublicURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "CoDNA"
}

// readyChecks runs readiness's checks and answers each "ok" or
// "unavailable". The reason one failed is logged, not answered: /readyz is
// open to anyone who reaches the instance, and a database's error names
// addresses and accounts inside the hosting network.
func readyChecks(ctx context.Context, log *slog.Logger, checks map[string]func(context.Context) error) (bool, map[string]string) {
	ready, out := true, make(map[string]string, len(checks))
	for name, check := range checks {
		out[name] = "ok"
		if err := check(ctx); err != nil {
			out[name], ready = "unavailable", false
			log.Warn("not ready", "check", name, "error", err)
		}
	}
	return ready, out
}
