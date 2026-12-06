package dashboard_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	authSvc *auth.Service
	shares  *sharing.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "dashboard")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping dashboard tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	docs = document.New(s)
	authSvc = auth.New(s)
	shares = sharing.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func setup(t *testing.T) (*dashboard.Service, *attachment.Service) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := attachment.New(st, blobs, docs)
	return dashboard.New(st, docs, files), files
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func data(pairs ...any) []markdown.DatasetChange {
	var out []markdown.DatasetChange
	for i := 0; i < len(pairs); i += 2 {
		c := markdown.DatasetChange{Name: pairs[i].(string)}
		if pairs[i+1] != nil {
			c.Value = json.RawMessage(pairs[i+1].(string))
		}
		out = append(out, c)
	}
	return out
}

const drawing = `<!doctype html><html><head><title>Campaigns</title></head><body><div id="c"></div>
<script>document.getElementById('c').textContent = JSON.stringify(codna.data('stats'))</script></body></html>`

func TestPublishingMakesAPageThatShowsItsDrawing(t *testing.T) {
	dashboards, files := setup(t)
	dana := person(t, "dana")

	for _, in := range []dashboard.PublishInput{
		{Document: "output:dashboards/campaigns", Description: "Spend.", HTML: drawing},
		{Document: "output:dashboards/campaigns", Title: "Campaigns", HTML: drawing},
		{Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend."},
		{Document: "not an address", Title: "Campaigns", Description: "Spend.", HTML: drawing},
		{Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend.", HTML: drawing, Data: data("has space", "1")},
		{Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend.", HTML: strings.Repeat("x", attachment.MaxDrawingBytes+1)},
	} {
		if _, err := dashboards.Publish(ctx(), dana, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v, want refused", in.Data, err)
		}
	}

	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend for each campaign.",
		HTML: drawing, Data: data("stats", `[{"day":"2026-11-05","spend":120.5}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Spend for each campaign.\n\n![Campaigns](campaigns.files/dashboard.html)\n\n## Data\n\n" +
		"```json stats\n[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]\n```\n"
	if !got.Created || got.Document.Content != want || got.Drawing.Name != "dashboard.html" || !got.Drawing.IsDrawing() {
		t.Fatalf("published %+v\n%s", got.Drawing, got.Document.Content)
	}
	list, _ := files.List(ctx(), dana, got.Document.ID.String())
	if len(list) != 1 || list[0].MIMEType != "text/html" {
		t.Fatalf("files = %+v", list)
	}

	served, err := dashboards.Serve(ctx(), dana, "output/dashboards/campaigns.files/dashboard.html", "dark", "")
	if err != nil {
		t.Fatal(err)
	}
	body := string(served.Body)
	if !strings.Contains(body, `"stats":[{"day":"2026-11-05","spend":120.5}]`) || !strings.Contains(body, "<title>Campaigns</title>") ||
		!strings.Contains(body, "color-scheme:dark") {
		t.Fatalf("served:\n%s", body)
	}
}

func TestPublishingAgainChangesOnlyWhatIsGiven(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	first, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend for each campaign.",
		HTML: drawing, Data: data("stats", `[]`, "target", `{"spend":100}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Someone adds a line by hand; publishing the numbers keeps it.
	edited := strings.Replace(first.Document.Content, "Spend for each campaign.", "Spend for each campaign.\n\nAsk Dana about the targets.", 1)
	if _, err := docs.Update(ctx(), dana, first.Document.ID.String(), document.UpdateInput{Content: &edited}); err != nil {
		t.Fatal(err)
	}

	second, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:dashboards/campaigns", HTML: drawing + "<!-- v2 -->",
		Data: data("stats", `[{"spend":1}]`, "target", nil, "notes", `"quiet"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Spend for each campaign.\n\nAsk Dana about the targets.\n\n![Campaigns](campaigns.files/dashboard-2.html)\n\n## Data\n\n" +
		"```json stats\n[\n{\"spend\":1}\n]\n```\n\n" +
		"```json notes\n\"quiet\"\n```\n"
	if second.Created || second.Document.Content != want || second.Drawing.Name != "dashboard-2.html" {
		t.Fatalf("published again (%s):\n%s", second.Drawing.Name, second.Document.Content)
	}

	// With a description, the page is written whole, keeping its data and
	// the drawing it shows.
	third, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: second.Document.ID.String(), Title: "Campaign spend", Description: "Spend, every morning.",
	})
	if err != nil {
		t.Fatal(err)
	}
	want = "Spend, every morning.\n\n![Campaign spend](campaigns.files/dashboard-2.html)\n\n## Data\n\n" +
		"```json stats\n[\n{\"spend\":1}\n]\n```\n\n" +
		"```json notes\n\"quiet\"\n```\n"
	if third.Document.Content != want || third.Document.Title != "Campaign spend" || third.Drawing.Name != "dashboard-2.html" {
		t.Fatalf("written whole (%s):\n%s", third.Drawing.Name, third.Document.Content)
	}

	// Only the drawing the page shows now is served: an older one is not
	// run on today's numbers.
	if _, err := dashboards.Serve(ctx(), dana, "output/dashboards/campaigns.files/dashboard.html", "light", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the first drawing: %v, want not found", err)
	}
	if _, err := dashboards.Serve(ctx(), dana, "output/dashboards/campaigns.files/dashboard-2.html", "light", ""); err != nil {
		t.Errorf("the drawing it shows: %v", err)
	}
	// Taken out of the page by hand, it is not served either.
	bare := "Spend, every morning."
	if _, err := docs.Update(ctx(), dana, third.Document.ID.String(), document.UpdateInput{Content: &bare}); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.Serve(ctx(), dana, "output/dashboards/campaigns.files/dashboard-2.html", "light", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a drawing the page no longer shows: %v, want not found", err)
	}
}

func TestOnlyReadersSeeADrawingAndOnlyEditorsPublish(t *testing.T) {
	dashboards, files := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	erin := person(t, "erin")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:sales/campaigns", Title: "Campaigns", Description: "Spend.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{got.Document.ID.String()}, Recipient: "sam@codna.test", Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}
	path := "wiki/sales/campaigns.files/dashboard.html"
	if _, err := dashboards.Serve(ctx(), sam, path, "light", ""); err != nil {
		t.Errorf("sam can read the page: %v", err)
	}
	if _, err := dashboards.Serve(ctx(), erin, path, "light", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin cannot: %v, want not found", err)
	}
	if _, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{Document: "wiki:sales/campaigns", HTML: "<p>mine</p>"}); err == nil {
		t.Error("sam, who reads it, published to it")
	}
	if _, err := dashboards.Publish(ctx(), erin, dashboard.PublishInput{
		Document: "wiki:sales/campaigns", Title: "Mine", Description: "Mine.", HTML: "<p>mine</p>",
	}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("erin, who cannot see it, made one at its address: %v", err)
	}

	// An image of the page is a file, not a drawing.
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64))
	if _, err := files.Upload(ctx(), dana, got.Document.ID.String(), "chart.png", strings.NewReader(string(png))); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.Serve(ctx(), dana, "wiki/sales/campaigns.files/chart.png", "light", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an image served as a drawing: %v", err)
	}
	// And nobody uploads HTML.
	if _, err := files.Upload(ctx(), dana, got.Document.ID.String(), "x.html", strings.NewReader(drawing)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("HTML uploaded: %v", err)
	}
}

// An exported dashboard's drawing comes back with `codna import`, under the
// name it went out with, as a drawing.
func TestAnExportedDrawingIsImportedBack(t *testing.T) {
	dashboards, files := setup(t)
	dana := person(t, "dana")
	doc, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceOutput, Path: "dashboards", Slug: "campaigns", Title: "Campaigns",
		Content: "Spend.\n\n![Campaigns](campaigns.files/dashboard-2.html)\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, outcome, err := files.Import(ctx(), dana, doc.ID, "dashboard-2.html", strings.NewReader(drawing))
	if err != nil || outcome != attachment.Added || !got.IsDrawing() {
		t.Fatalf("import: %+v %s %v", got, outcome, err)
	}
	if _, outcome, err := files.Import(ctx(), dana, doc.ID, "dashboard-2.html", strings.NewReader(drawing)); err != nil || outcome != attachment.Unchanged {
		t.Errorf("again: %s %v", outcome, err)
	}
	if _, err := dashboards.Serve(ctx(), dana, "output/dashboards/campaigns.files/dashboard-2.html", "light", ""); err != nil {
		t.Errorf("serve the imported drawing: %v", err)
	}
	if _, _, err := files.Import(ctx(), dana, doc.ID, "Not A Name.html", strings.NewReader(drawing)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a name CoDNA would not give: %v", err)
	}
}

// A description that already shows a drawing has it drawn there, not twice
// (docs/adr/0037): a report can put its dashboard after its first line.
func TestADescriptionSaysWhereItsDrawingGoes(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:dashboards/campaigns", Title: "Campaigns", HTML: drawing,
		Description: "Spend for each campaign.\n\n![Spend](dashboard.html)\n\n## By channel\n\n| SMS | 12 |\n|---|---|\n",
		Data:        data("stats", `[{"spend":1}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Spend for each campaign.\n\n![Spend](campaigns.files/dashboard.html)\n\n## By channel\n\n| SMS | 12 |\n|---|---|\n\n## Data\n\n" +
		"```json stats\n[\n{\"spend\":1}\n]\n```\n"
	if got.Document.Content != want {
		t.Fatalf("page:\n%s\nwant\n%s", got.Document.Content, want)
	}
}

// A script copies only a drawing its owner published (docs/adr/0037): a
// drawing is code handed the data of the page it is on.
func TestOnlyADrawingYouPublishedIsYoursToCopy(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	mine, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:dashboards/campaigns", Title: "Campaigns", Description: "Spend.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: "output:dashboards/sams", Title: "Sam's", Description: "Sam's.", HTML: drawing + "<!-- sam -->",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shares.Share(ctx(), sam, sharing.ShareRequest{
		DocumentRefs: []string{theirs.Document.ID.String()}, Recipient: "dana@codna.test", Permission: domain.PermissionWrite,
	}); err != nil {
		t.Fatal(err)
	}
	plain, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceOutput, Path: "dashboards", Title: "Plain", Content: "No drawing.\n"})
	if err != nil {
		t.Fatal(err)
	}

	c, err := dashboards.CopyOf(ctx(), dana, "output:dashboards/campaigns")
	if err != nil || string(c.HTML) != drawing || c.From != mine.Document.Address || c.Name != "dashboard.html" {
		t.Fatalf("dana's own: %+v (%v)", c.From, err)
	}
	if drawn := dashboards.Drawn(ctx(), dana, mine.Document, c); drawn != "campaigns.files/dashboard.html" {
		t.Errorf("the page it came from draws it at %q", drawn)
	}
	for ref, want := range map[string]string{
		theirs.Document.Address.String(): "did not publish",
		plain.Address.String():           "shows no dashboard",
		"output:dashboards/nowhere":      "no page",
	} {
		if _, err := dashboards.CopyOf(ctx(), dana, ref); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want refused saying %q", ref, err, want)
		}
	}
	// Published again as dana's own, it is hers to copy.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: theirs.Document.ID.String(), HTML: drawing + "<!-- dana's now -->",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.CopyOf(ctx(), dana, theirs.Document.ID.String()); err != nil {
		t.Errorf("once dana published it: %v", err)
	}
}
