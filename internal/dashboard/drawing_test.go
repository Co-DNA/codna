package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/markdown"
)

func page(datasets string) Page {
	return Page{
		Title: "Campaigns", Address: "output:dashboards/campaigns", Version: 3,
		Updated: time.Date(2026, 11, 6, 8, 30, 0, 0, time.UTC), Theme: "dark",
		Datasets: markdown.Datasets(datasets),
	}
}

func TestWhatCoDNAAddsGoesInsideTheHead(t *testing.T) {
	for name, c := range map[string]struct{ file, before, after string }{
		"a whole page": {
			file:   "<!doctype html>\n<html lang=\"en\">\n<head><title>x</title></head><body>hi</body></html>",
			before: "<!doctype html>\n<html lang=\"en\">\n<head>", after: "<title>x</title></head>",
		},
		"no head": {
			file:   "<!DOCTYPE html><html><body><p>hi</p></body></html>",
			before: "<!DOCTYPE html><html><head>", after: "</head><body><p>hi</p>",
		},
		"a fragment": {
			file: "<div id=\"chart\"></div><script>draw()</script>", before: "", after: "</script><div id=\"chart\">",
		},
		"a head in a comment": {
			file:   "<!-- <head> --><html><head></head></html>",
			before: "<!-- <head> --><html><head>", after: "</head></html>",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := string(Drawing([]byte(c.file), page("")))
			if !strings.HasPrefix(got, c.before+`<meta charset="utf-8">`) {
				t.Fatalf("starts\n%s", got[:min(len(got), 160)])
			}
			if !strings.Contains(got, c.after) {
				t.Fatalf("lost %q:\n%s", c.after, got)
			}
			if strings.Count(got, "id=\"codna-data\"") != 1 {
				t.Fatalf("data put in %d times", strings.Count(got, "id=\"codna-data\""))
			}
		})
	}
}

func TestTheDataCannotCloseItsElement(t *testing.T) {
	got := string(Drawing([]byte("<p>hi</p>"), page(
		"```json notes\n{\"text\":\"</script><script>alert(1)</script>\"}\n```\n")))
	if strings.Contains(got, "</script><script>alert") {
		t.Fatalf("the data closed its element:\n%s", got)
	}
	if !strings.Contains(got, `\u003c/script\u003e`) {
		t.Fatalf("the data was not escaped:\n%s", got)
	}
}

func TestADrawingIsToldItsPageAndData(t *testing.T) {
	got := string(Drawing([]byte("<p>hi</p>"), page(
		"```json stats\n[{\"day\":\"2026-11-05\",\"spend\":120.5}]\n```\n\n"+
			"```json broken\n{oops\n```\n")))
	start := strings.Index(got, `<script type="application/json" id="codna-data">`)
	end := strings.Index(got[start:], "</script>")
	raw := got[start+len(`<script type="application/json" id="codna-data">`) : start+end]
	var g struct {
		Page     map[string]any             `json:"page"`
		Theme    string                     `json:"theme"`
		Data     map[string]json.RawMessage `json:"data"`
		Datasets []string                   `json:"datasets"`
		Problems map[string]string          `json:"problems"`
	}
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		t.Fatalf("%v in %s", err, raw)
	}
	if g.Theme != "dark" || g.Page["address"] != "output:dashboards/campaigns" || g.Page["version"] != float64(3) {
		t.Fatalf("told %+v", g)
	}
	if string(g.Data["stats"]) != `[{"day":"2026-11-05","spend":120.5}]` || len(g.Datasets) != 1 {
		t.Fatalf("data %s, datasets %v", g.Data["stats"], g.Datasets)
	}
	if g.Problems["broken"] == "" {
		t.Fatalf("the broken dataset is not named: %v", g.Problems)
	}
	if !strings.Contains(got, "dashboard-open") {
		t.Fatal("links are not handed to the page")
	}
	if !strings.Contains(got, "color-scheme:dark") || !strings.Contains(got, "--codna-series-1:#7fb2ea;") {
		t.Fatal("not told its theme, or its colours in it")
	}
	if strings.Contains(got, "light-dark(") {
		t.Fatal("a colour a canvas cannot read")
	}
}

func TestThePolicyClosesTheNetwork(t *testing.T) {
	for _, want := range []string{"sandbox allow-scripts", "connect-src 'none'", "img-src data: blob:", "frame-ancestors 'self'", "default-src 'none'"} {
		if !strings.Contains(CSP, want) {
			t.Errorf("the policy lacks %q", want)
		}
	}
	if !strings.HasPrefix(CSP, "sandbox allow-scripts; ") {
		t.Errorf("a drawing may do more than run its scripts: %s", CSP)
	}
	// Libraries by their packages' paths, not any repository a CDN serves.
	if !strings.Contains(CSP, "https://cdn.jsdelivr.net/npm/ ") || strings.Contains(CSP, "https://cdn.jsdelivr.net ") {
		t.Errorf("jsDelivr is allowed beyond npm: %s", CSP)
	}
}
