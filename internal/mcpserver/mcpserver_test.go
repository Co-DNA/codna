package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/attachment"
	codnaauth "github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/ratelimit"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/testidp"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
	"github.com/Co-DNA/codna/internal/usage"
)

// These drive the real MCP protocol with the SDK's own client, over HTTP,
// against a real Postgres and Typesense. A handwritten JSON-RPC harness would
// prove the handlers run; it would not prove a client can talk to them.

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "mcpserver")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping mcp tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

type harness struct {
	t        *testing.T
	server   *httptest.Server
	idp      *testidp.IdP
	auth     *codnaauth.Service
	docs     *document.Service
	sharing  *sharing.Service
	worker   *outbox.Worker
	logs     *syncBuffer
	mcp      *mcpserver.Server
	endpoint string
	files    *attachment.Service
	conns    *connection.Service
	models   *model.Service
	// recordings turns uploads into transcripts through scribe, a fake
	// transcription service that answers at the first look.
	recordings *recording.Service
	scribe     *transcribetest.Service
}

// syncBuffer collects the server's log, which handlers write from their own
// goroutines while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// drain runs the outbox until it is empty, so the index and the link graph
// have caught up with what the tools wrote.
func (h *harness) drain(t *testing.T) {
	t.Helper()
	for range 50 {
		n, err := h.worker.DrainOnce(context.Background())
		if err != nil {
			t.Fatalf("drain: %v", err)
		}
		if n == 0 {
			return
		}
	}
}

// costlyLimit is the limit on uploads and model-backed tools the next setup
// gives its server; nil, as almost every test leaves it, limits nothing.
var costlyLimit *ratelimit.Limiter

func setup(t *testing.T) *harness {
	t.Helper()
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}

	idp := testidp.New(t)
	// A token makes nobody: whoever a test's token is for is added first,
	// as management adds people.
	idp.OnMint = func(o testidp.TokenOpts) {
		if o.Email == "" {
			return
		}
		if err := testdb.Person(context.Background(), st, o.Email, o.Name); err != nil {
			t.Fatalf("add %s: %v", o.Email, err)
		}
	}
	authSvc := codnaauth.New(st, codnaauth.WithOIDC(codnaauth.NewOIDCVerifier(codnaauth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: true,
	})))
	docs := document.New(st)
	shares := sharing.New(st)
	notifier := notify.NewService(st, docs)

	searchClient := search.New(search.Config{
		URL:    envOr("TYPESENSE_URL", "http://127.0.0.1:8108"),
		APIKey: envOr("TYPESENSE_API_KEY", "codna_dev_typesense_key"),
		Alias:  fmt.Sprintf("codna_mcp_%d", time.Now().UnixNano()),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := searchClient.Ensure(ctx); err != nil {
		t.Skipf("typesense unavailable: %v", err)
	}
	t.Cleanup(func() { _ = searchClient.Drop(context.Background()) })

	mux := http.NewServeMux()
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}

	logs := &syncBuffer{}
	files := attachment.New(st, blobs, docs)
	runtime := sandbox.NewQuickJS()
	box, err := secrets.New("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	if err != nil {
		t.Fatal(err)
	}
	// Mail settings a dry run never uses: nothing here sends.
	mailSettings, err := mail.Parse("smtp://127.0.0.1:2525", "no-reply@acme.test")
	if err != nil {
		t.Fatal(err)
	}
	// Gemini, on this machine: every ask is answered with the same page.
	gemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"# Campaigns\n\nClicks rose."}]},"finishReason":"STOP"}],`+
			`"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":500}}`)
	}))
	t.Cleanup(gemini.Close)
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Gemini: gemini.URL}))
	conns := connection.New(st, box, connection.WithMail(mailSettings), connection.WithModelKeys(models.Ready))
	scribe := transcribetest.New()
	scribe.AutoFinish = true
	scribeURL := scribe.Start()
	t.Cleanup(scribe.Close)
	transcriber, err := transcribe.New(scribeURL, scribe.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	ingestSvc := ingest.New(st, blobs)
	recordings := recording.New(st, ingestSvc, blobs, recording.WithBackoff(0), recording.WithTranscriber(transcriber))
	srv := mcpserver.New(mcpserver.Config{
		Costly: costlyLimit,
		Auth:   authSvc, Documents: docs, Sharing: shares, Notify: notifier,
		Search:      search.NewSearcher(searchClient, docs, nil),
		Ingest:      ingestSvc,
		Recordings:  recordings,
		Files:       files,
		Dashboards:  dashboard.New(st, docs, files),
		Automations: automation.NewService(st, runtime).WithModels(models),
		Connections: conns,
		Models:      models,
		Runner: automation.NewRunner(st, docs, shares, authSvc, runtime,
			automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
			automation.WithConnections(conns), automation.WithModels(models)),
		People:    people.New(st, people.WithAgentIssuer(idp.Issuer())),
		Suggest:   suggest.New(st, docs),
		Questions: question.New(st),
		Comments:  comment.New(st, docs),
		Checks:    check.New(st, docs),
		Reads:     reads.New(st, nil),
		Gaps:      gap.New(st, docs),
		Logger:    slog.New(slog.NewTextHandler(logs, nil)),
		Usage:     usage.New(st, nil),
		PublicURL: "http://codna.test", OIDCIssuer: idp.Issuer(), OrgName: "Acme",
	})
	worker := outbox.New(st,
		[]outbox.Consumer{indexer.New(st, searchClient), linkgraph.New(st), sharing.NewFolderConsumer(st, shares, authSvc)},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	srv.Register(mux)

	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	return &harness{
		t: t, server: httpSrv, idp: idp, auth: authSvc, docs: docs, sharing: shares,
		worker: worker, logs: logs, mcp: srv, endpoint: httpSrv.URL + "/mcp", files: files,
		conns: conns, models: models, recordings: recordings, scribe: scribe,
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// bearerTransport attaches a token to every request.
type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b *bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	base := b.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

// connect opens a session as the given subject and email.
func (h *harness) connect(t *testing.T, subject, email string) *mcp.ClientSession {
	t.Helper()
	return h.connectWithToken(t, h.idp.Mint(t, testidp.TokenOpts{
		Subject: subject, Email: email, Name: email, Audience: "codna-mcp",
	}))
}

func (h *harness) connectWithToken(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	return h.connectWithOptions(t, token, nil)
}

func (h *harness) connectWithOptions(t *testing.T, token string, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, opts)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)

	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   h.endpoint,
		HTTPClient: &http.Client{Transport: &bearerTransport{token: token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// call invokes a tool and returns its text output plus whether it errored.
func call(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String(), res.IsError
}

func structured(t *testing.T, s *mcp.ClientSession, name string, args map[string]any, into any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("call %s returned an error result", name)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s output: %v", name, err)
	}
}

func TestDiscoveryAndAuthentication(t *testing.T) {
	h := setup(t)

	t.Run("protected resource metadata is at the RFC's address too", func(t *testing.T) {
		resp, err := http.Get(h.server.URL + "/.well-known/oauth-protected-resource/mcp")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var meta struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&meta) != nil ||
			len(meta.AuthorizationServers) != 1 || meta.AuthorizationServers[0] != h.idp.Issuer() {
			t.Errorf("status %d, metadata %+v", resp.StatusCode, meta)
		}
	})

	t.Run("protected resource metadata is public", func(t *testing.T) {
		resp, err := http.Get(h.server.URL + mcpserver.ResourceMetadataPath)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		var meta struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
			t.Fatal(err)
		}
		if len(meta.AuthorizationServers) != 1 || meta.AuthorizationServers[0] != h.idp.Issuer() {
			t.Errorf("authorization_servers = %v, want the configured issuer", meta.AuthorizationServers)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Error("metadata is not CORS-accessible; browser clients cannot discover it")
		}
	})

	t.Run("no token gets a 401 pointing at the metadata", func(t *testing.T) {
		resp, err := http.Post(h.endpoint, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", resp.StatusCode)
		}
		// Without this header a client cannot discover where to authenticate.
		challenge := resp.Header.Get("WWW-Authenticate")
		if !strings.Contains(challenge, mcpserver.ResourceMetadataForMCP) {
			t.Errorf("WWW-Authenticate = %q, want a resource_metadata pointer", challenge)
		}
	})

	t.Run("an expired token is refused", func(t *testing.T) {
		token := h.idp.Mint(t, testidp.TokenOpts{
			Subject: "s", Email: "a@acme.test", Audience: "codna-mcp",
			Expires: time.Now().Add(-time.Hour),
		})
		req, _ := http.NewRequest("POST", h.endpoint, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", resp.StatusCode)
		}
	})
}

func TestToolsAreAdvertised(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-1", "dana@acme.test")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	byName := map[string]*mcp.Tool{}
	for _, tool := range result.Tools {
		byName[tool.Name] = tool
	}

	for _, want := range []string{
		"whoami", "search", "get_document", "list_documents", "create_document",
		"update_document", "move_document", "delete_document", "document_history",
		"backlinks", "preview_share", "share_document", "recent_access",
		"pending_decisions", "update_link", "drop_link", "keep_link",
	} {
		tool, ok := byName[want]
		if !ok {
			t.Errorf("tool %q is missing", want)
			continue
		}
		if tool.Description == "" {
			t.Errorf("tool %q has no description; the description is its whole interface to a model", want)
		}
		if tool.InputSchema == nil {
			t.Errorf("tool %q has no input schema", want)
		}
	}

	t.Run("read-only tools are annotated as such", func(t *testing.T) {
		// Clients use this to decide what needs confirming. Marking a writing
		// tool read-only would let it run unprompted.
		for _, name := range []string{"search", "get_document", "whoami", "preview_share"} {
			if a := byName[name].Annotations; a == nil || !a.ReadOnlyHint {
				t.Errorf("%s is not marked read-only", name)
			}
		}
		for _, name := range []string{"create_document", "update_document", "delete_document", "share_document", "keep_link"} {
			if a := byName[name].Annotations; a != nil && a.ReadOnlyHint {
				t.Errorf("%s is marked read-only but it writes", name)
			}
		}
	})
}

func TestAgentActsAsItsUser(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-dana", "dana@acme.test")

	var who struct {
		Email  string `json:"email"`
		Groups int    `json:"groups"`
	}
	structured(t, session, "whoami", map[string]any{}, &who)
	if who.Email != "dana@acme.test" {
		t.Errorf("whoami = %+v", who)
	}
	// A person is in Everyone from their first request.
	if who.Groups != 1 {
		t.Errorf("groups = %d, want 1 (Everyone)", who.Groups)
	}
}

func TestDocumentToolsRoundTrip(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-author", "author@acme.test")

	var created struct {
		Address string `json:"address"`
		Version int32  `json:"version"`
	}
	structured(t, session, "create_document", map[string]any{
		"space": "wiki", "path": "engineering", "title": "Deploy Runbook",
		"content": "# Deploy Runbook\n\nRolling restart, then verify health.\n",
		"tags":    "runbook, ops",
	}, &created)

	if created.Address != "wiki:engineering/deploy-runbook" {
		t.Fatalf("address = %s", created.Address)
	}

	t.Run("read it back", func(t *testing.T) {
		out, isErr := call(t, session, "get_document", map[string]any{"document": created.Address})
		if isErr {
			t.Fatalf("get failed: %s", out)
		}
		if !strings.Contains(out, "Rolling restart") {
			t.Errorf("content missing from output: %s", out)
		}
	})

	t.Run("edit with the version it reported", func(t *testing.T) {
		var updated struct {
			Version int32 `json:"version"`
		}
		structured(t, session, "update_document", map[string]any{
			"document": created.Address, "content": "# Deploy Runbook\n\nRevised.\n",
			"change_summary": "clarify rollback", "expected_version": int(created.Version),
		}, &updated)
		if updated.Version != created.Version+1 {
			t.Errorf("version = %d, want %d", updated.Version, created.Version+1)
		}
	})

	t.Run("a stale version is refused with advice, not a protocol error", func(t *testing.T) {
		// A model should be able to recover from this inside the same turn.
		out, isErr := call(t, session, "update_document", map[string]any{
			"document": created.Address, "content": "conflicting",
			"expected_version": int(created.Version),
		})
		if !isErr {
			t.Fatal("a stale write was accepted")
		}
		if !strings.Contains(strings.ToLower(out), "read it again") {
			t.Errorf("message does not tell the model what to do: %s", out)
		}
	})

	t.Run("history records the edits", func(t *testing.T) {
		var history struct {
			Revisions []struct {
				Version int32  `json:"version"`
				Kind    string `json:"change_kind"`
				Summary string `json:"change_summary"`
			} `json:"revisions"`
		}
		structured(t, session, "document_history", map[string]any{"document": created.Address}, &history)
		if len(history.Revisions) != 2 {
			t.Fatalf("%d revisions, want 2", len(history.Revisions))
		}
		if history.Revisions[0].Summary != "clarify rollback" {
			t.Errorf("newest revision = %+v", history.Revisions[0])
		}
	})

	t.Run("raw cannot be written", func(t *testing.T) {
		out, isErr := call(t, session, "create_document", map[string]any{
			"space": "raw", "title": "Forged evidence", "content": "x",
		})
		if !isErr {
			t.Error("an agent created a raw document")
		}
		if !strings.Contains(strings.ToLower(out), "could not") {
			t.Errorf("unhelpful message: %s", out)
		}
	})
}

// The whole point of the MCP surface: an agent sees exactly what its user sees.
func TestAgentSeesOnlyWhatItsUserCanSee(t *testing.T) {
	h := setup(t)

	owner := h.connect(t, "sub-owner", "owner@acme.test")
	var secret struct {
		Address string `json:"address"`
	}
	structured(t, owner, "create_document", map[string]any{
		"space": "wiki", "path": "legal", "title": "Acquisition 2027",
		"content": "# Acquisition 2027\n\nConfidential.\n",
	}, &secret)

	outsider := h.connect(t, "sub-outsider", "outsider@acme.test")

	t.Run("it is not readable", func(t *testing.T) {
		out, isErr := call(t, outsider, "get_document", map[string]any{"document": secret.Address})
		if !isErr {
			t.Fatalf("an outsider read a private document: %s", out)
		}
		// The message must not confirm the document exists.
		if strings.Contains(out, "permission") || strings.Contains(out, "forbidden") {
			t.Errorf("message confirms the document exists: %s", out)
		}
	})

	t.Run("it is not listable", func(t *testing.T) {
		var listed struct {
			Documents []struct {
				Address string `json:"address"`
			} `json:"documents"`
		}
		structured(t, outsider, "list_documents", map[string]any{}, &listed)
		for _, d := range listed.Documents {
			if d.Address == secret.Address {
				t.Error("a private document appeared in another user's listing")
			}
		}
	})

	t.Run("it is not searchable", func(t *testing.T) {
		var found struct {
			Found int `json:"found"`
			Hits  []struct {
				Address string `json:"address"`
			} `json:"hits"`
		}
		structured(t, outsider, "search", map[string]any{"query": "acquisition confidential"}, &found)
		for _, hit := range found.Hits {
			if hit.Address == secret.Address {
				t.Error("a private document appeared in another user's search")
			}
		}
	})
}

func TestSharingIsProposeThenConfirm(t *testing.T) {
	h := setup(t)
	author := h.connect(t, "sub-author", "author@acme.test")

	// The recipient must exist before anything can be shared with them.
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	var laptop, onboarding struct {
		Address string `json:"address"`
	}
	structured(t, author, "create_document", map[string]any{
		"space": "wiki", "path": "eng", "title": "Laptop Setup", "content": "# Laptop Setup\n",
	}, &laptop)
	structured(t, author, "create_document", map[string]any{
		"space": "wiki", "path": "eng", "title": "Onboarding",
		"content": "# Onboarding\n\nStart with [laptop setup](./laptop-setup.md).\n",
	}, &onboarding)

	var preview struct {
		Document         string `json:"document"`
		Recipient        string `json:"recipient"`
		AlreadyHasAccess bool   `json:"already_has_access"`
	}
	structured(t, author, "preview_share", map[string]any{
		"document": onboarding.Address, "recipient": "dana@acme.test",
	}, &preview)

	t.Run("preview grants nothing", func(t *testing.T) {
		if preview.AlreadyHasAccess {
			t.Error("recipient already had access before any share")
		}
		if preview.Recipient != "dana@acme.test" {
			t.Errorf("recipient = %q", preview.Recipient)
		}
		// Still unreadable: previewing must not be a side-effecting operation.
		if _, isErr := call(t, dana, "get_document", map[string]any{
			"document": onboarding.Address,
		}); !isErr {
			t.Error("preview granted access")
		}
	})

	t.Run("share grants it", func(t *testing.T) {
		var result struct {
			Granted []string `json:"granted"`
		}
		structured(t, author, "share_document", map[string]any{
			"documents": onboarding.Address, "recipient": "dana@acme.test",
		}, &result)
		if len(result.Granted) != 1 {
			t.Fatalf("granted = %v", result.Granted)
		}

		out, isErr := call(t, dana, "get_document", map[string]any{"document": onboarding.Address})
		if isErr {
			t.Fatalf("recipient still cannot read it: %s", out)
		}
	})

	t.Run("a read grantee cannot re-share, and is told so", func(t *testing.T) {
		out, isErr := call(t, dana, "share_document", map[string]any{
			"documents": onboarding.Address, "recipient": "author@acme.test",
		})
		if !isErr {
			t.Fatalf("a read grantee re-shared a document: %s", out)
		}
		// Reporting success with an empty granted list would have the agent
		// tell the person it shared something when it shared nothing.
		if !strings.Contains(out, "Nothing was shared") {
			t.Errorf("message does not say nothing happened: %s", out)
		}
	})

	t.Run("recent access shows what arrived", func(t *testing.T) {
		var recent struct {
			Granted []struct {
				Address string `json:"address"`
			} `json:"granted"`
		}
		structured(t, dana, "recent_access", map[string]any{}, &recent)
		if len(recent.Granted) != 1 || recent.Granted[0].Address != onboarding.Address {
			t.Errorf("recent access = %+v", recent.Granted)
		}
	})
}

// A page shared with Everyone is open to every person already: a preview
// neither suggests it nor offers it as new, and says how they can open it.
func TestPreviewShareCountsWhatEveryoneCanOpen(t *testing.T) {
	h := setup(t)
	author := h.connect(t, "sub-author", "author@acme.test")
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	var handbook, guide struct {
		Address string `json:"address"`
	}
	structured(t, author, "create_document", map[string]any{
		"space": "wiki", "path": "eng", "title": "Handbook", "content": "# Handbook\n",
	}, &handbook)
	structured(t, author, "create_document", map[string]any{
		"space": "wiki", "path": "eng", "title": "Guide",
		"content": "# Guide\n\nRead the [handbook](./handbook.md) first.\n",
	}, &guide)
	if out, isErr := call(t, author, "share_document", map[string]any{
		"documents": handbook.Address, "recipient": "everyone",
	}); isErr {
		t.Fatalf("share with everyone: %s", out)
	}
	if out, isErr := call(t, dana, "get_document", map[string]any{"document": handbook.Address}); isErr {
		t.Fatalf("dana cannot open a page shared with Everyone: %s", out)
	}

	t.Run("a link to it is not suggested", func(t *testing.T) {
		var preview struct {
			Suggestions []struct {
				Address string `json:"address"`
			} `json:"suggestions"`
		}
		structured(t, author, "preview_share", map[string]any{
			"document": guide.Address, "recipient": "dana@acme.test",
		}, &preview)
		if len(preview.Suggestions) != 0 {
			t.Errorf("suggested %+v, which dana can already open", preview.Suggestions)
		}
		out, _ := call(t, author, "preview_share", map[string]any{
			"document": guide.Address, "recipient": "dana@acme.test",
		})
		if !strings.Contains(out, "nothing it links to needs sharing") {
			t.Errorf("text = %q", out)
		}
	})

	t.Run("it says dana can open it, through Everyone", func(t *testing.T) {
		var preview struct {
			AlreadyHasAccess bool   `json:"already_has_access"`
			Through          string `json:"through"`
		}
		args := map[string]any{"document": handbook.Address, "recipient": "dana@acme.test"}
		structured(t, author, "preview_share", args, &preview)
		if !preview.AlreadyHasAccess || preview.Through != "group:everyone" {
			t.Errorf("already %v through %q, want true through group:everyone", preview.AlreadyHasAccess, preview.Through)
		}
		if out, _ := call(t, author, "preview_share", args); !strings.Contains(out, "can already open") ||
			!strings.Contains(out, "group:everyone") {
			t.Errorf("text does not say how dana can open it: %q", out)
		}
	})
}

func TestUnknownRecipientIsReportedClearly(t *testing.T) {
	h := setup(t)
	author := h.connect(t, "sub-author", "author@acme.test")

	var doc struct {
		Address string `json:"address"`
	}
	structured(t, author, "create_document", map[string]any{
		"space": "wiki", "title": "Notes", "content": "# Notes\n",
	}, &doc)

	out, isErr := call(t, author, "share_document", map[string]any{
		"documents": doc.Address, "recipient": "nobody@acme.test",
	})
	if !isErr {
		t.Fatal("sharing with an unknown recipient succeeded")
	}
	if !strings.Contains(out, "nobody@acme.test") {
		t.Errorf("message does not name the unknown recipient: %s", out)
	}
}
