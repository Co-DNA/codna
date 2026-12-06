package markdown

import (
	"encoding/json"
	"strings"
	"testing"
)

const dashboardPage = "Spend per campaign.\n\n" +
	"![Campaigns](campaigns.files/dashboard.html)\n\n" +
	"## Data\n\n" +
	"```json stats\n[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]\n```\n\n" +
	"```json target\n{\n  \"spend\": 100\n}\n```\n"

func TestDatasetsAreTheNamedJSONBlocksAtTheTopLevel(t *testing.T) {
	body := dashboardPage +
		"\n```json\n{\"unnamed\": true}\n```\n" +
		"\n```js stats2\nnot json\n```\n" +
		"\n- a list\n\n  ```json quoted\n  {}\n  ```\n" +
		"\n```json stats\n[\"a second stats is not read\"]\n```\n"
	got := Datasets(body)
	if len(got) != 2 || got[0].Name != "stats" || got[1].Name != "target" {
		t.Fatalf("got %+v, want stats and target", got)
	}
	if got[0].Value != "[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]" {
		t.Fatalf("stats is %q", got[0].Value)
	}
	if body[got[1].from:got[1].to] != "```json target\n{\n  \"spend\": 100\n}\n```\n" {
		t.Fatalf("target's block is %q", body[got[1].from:got[1].to])
	}
}

func TestSetDatasetsReplacesInPlaceAndAddsAtTheEnd(t *testing.T) {
	got, err := SetDatasets(dashboardPage, []DatasetChange{
		{Name: "stats", Value: json.RawMessage(`[{"day":"2026-11-06","spend":98,"b":1}, {"day":"2026-11-07","spend":7}]`)},
		{Name: "notes", Value: json.RawMessage(`"quiet week"`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Spend per campaign.\n\n" +
		"![Campaigns](campaigns.files/dashboard.html)\n\n" +
		"## Data\n\n" +
		"```json stats\n[\n{\"day\":\"2026-11-06\",\"spend\":98,\"b\":1},\n{\"day\":\"2026-11-07\",\"spend\":7}\n]\n```\n\n" +
		"```json target\n{\n  \"spend\": 100\n}\n```\n\n" +
		"```json notes\n\"quiet week\"\n```\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if again, _ := SetDatasets(got, []DatasetChange{{Name: "notes", Value: json.RawMessage(`"quiet week"`)}}); again != got {
		t.Fatalf("writing what is there changed the page:\n%s", again)
	}
}

func TestSetDatasetsTakesOneOutAndHeadsTheFirst(t *testing.T) {
	got, err := SetDatasets(dashboardPage, []DatasetChange{{Name: "target"}, {Name: "absent"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSuffix(dashboardPage, "\n```json target\n{\n  \"spend\": 100\n}\n```\n"); got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
	middle, err := SetDatasets(dashboardPage, []DatasetChange{{Name: "stats"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(dashboardPage, "```json stats\n[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]\n```\n\n", "", 1); middle != want {
		t.Fatalf("got\n%q\nwant\n%q", middle, want)
	}

	plain, err := SetDatasets("A page about spend.\n", []DatasetChange{{Name: "stats", Value: json.RawMessage(`[]`)}})
	if err != nil {
		t.Fatal(err)
	}
	if plain != "A page about spend.\n\n## Data\n\n```json stats\n[]\n```\n" {
		t.Fatalf("got %q", plain)
	}
}

func TestSetDatasetsRefusesWhatItCannotWrite(t *testing.T) {
	for _, c := range [][]DatasetChange{
		{{Name: "has space", Value: json.RawMessage(`1`)}},
		{{Name: "-dash", Value: json.RawMessage(`1`)}},
		{{Name: "stats", Value: json.RawMessage(`{not json`)}},
		{{Name: "stats", Value: json.RawMessage(`1`)}, {Name: "stats", Value: json.RawMessage(`2`)}},
	} {
		if _, err := SetDatasets(dashboardPage, c); err == nil {
			t.Errorf("%+v was written", c)
		}
	}
}

func TestADatasetHoldingBackticksCannotCloseItsBlock(t *testing.T) {
	block, err := DatasetBlock("code", json.RawMessage(`{"snippet":"`+"````"+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(block, "`````json code\n") {
		t.Fatalf("block is %q", block)
	}
	got := Datasets("Intro.\n\n" + block)
	if len(got) != 1 || got[0].Value != "{\n  \"snippet\": \"````\"\n}" {
		t.Fatalf("read back %+v", got)
	}
}

func TestDrawingsAreHTMLImagesOnTheirOwn(t *testing.T) {
	body := "![Campaigns](campaigns.files/dashboard.html)\n\n" +
		"Inline ![no](campaigns.files/other.html) is not one.\n\n" +
		"![A picture](campaigns.files/chart.png)\n\n" +
		"![Elsewhere](https://example.com/x.html)\n\n" +
		"```\n![In code](campaigns.files/code.html)\n```\n"
	got := Drawings(body)
	if len(got) != 1 || got[0].Href != "campaigns.files/dashboard.html" || got[0].Alt != "Campaigns" {
		t.Fatalf("got %+v", got)
	}
}

func TestSetDrawingPointsTheFirstAtTheNewFile(t *testing.T) {
	got := SetDrawing(dashboardPage, "Campaigns", "campaigns.files/dashboard-2.html")
	if got != strings.Replace(dashboardPage, "dashboard.html", "dashboard-2.html", 1) {
		t.Fatalf("got\n%s", got)
	}

	added := SetDrawing("Spend.\n\n## Data\n\n```json stats\n[]\n```\n", "Spend [EUR]", "spend.files/dashboard.html")
	if added != "Spend.\n\n![Spend \\[EUR\\]](spend.files/dashboard.html)\n\n## Data\n\n```json stats\n[]\n```\n" {
		t.Fatalf("got %q", added)
	}
	if got := SetDrawing("", "Spend", "spend.files/dashboard.html"); got != "![Spend](spend.files/dashboard.html)\n" {
		t.Fatalf("got %q", got)
	}
}
