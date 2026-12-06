package api

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/document"
)

// What management reads never carries content. Every view a management route
// answers with is checked here for a field that would: a document's title,
// path, address, tags, or its body or an excerpt of it. A new field with one
// of these names in a management view fails this test before it ships. (A
// group's slug is not on the list: groups are management's own names.)
func TestManagementViewsCarryNoContent(t *testing.T) {
	forbidden := []string{"title", "path", "address", "tags", "content", "excerpt", "body"}
	views := []any{
		actorView{}, meView{}, userView{}, memberView{}, groupView{},
		tokenView{}, statusView{}, deadEventView{}, auditView{}, ownsView{}, transferView{},
		docMetaView{}, docDetailView{}, usageView{},
	}
	for _, v := range views {
		walk(t, reflect.TypeOf(v), reflect.TypeOf(v).Name(), forbidden, map[reflect.Type]bool{})
	}
}

func walk(t *testing.T, typ reflect.Type, where string, forbidden []string, seen map[reflect.Type]bool) {
	t.Helper()
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name := strings.ToLower(f.Name)
		if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag != "" && tag != "-" {
			name = tag
		}
		for _, bad := range forbidden {
			if name == bad || strings.HasSuffix(name, "_"+bad) || strings.HasPrefix(name, bad+"_") {
				t.Errorf("%s.%s (%q) would carry content to management", where, f.Name, name)
			}
		}
		walk(t, f.Type, where+"."+f.Name, forbidden, seen)
	}
}

// The "mcp" object is there exactly when the endpoint is, and carries only
// what was configured: no client means no client_id key, rather than an empty
// one a client would try to use.
func TestTheInstanceSaysHowToConnectAnAgent(t *testing.T) {
	describe := func(inst Instance) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		(&Server{instance: inst}).handleInstance(rec, httptest.NewRequest("GET", "/api/instance", nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	if body := describe(Instance{ID: "x"}); body["mcp"] != nil {
		t.Errorf("mcp = %v with the endpoint off, want none", body["mcp"])
	}

	body := describe(Instance{ID: "x", MCP: &MCPConnect{URL: "https://kb.example/mcp"}})
	mcp, _ := body["mcp"].(map[string]any)
	if mcp["url"] != "https://kb.example/mcp" {
		t.Errorf("mcp = %v", body["mcp"])
	}
	for _, key := range []string{"client_id", "client_secret_required", "callback_port"} {
		if _, present := mcp[key]; present {
			t.Errorf("%s is present though nothing was configured: %v", key, mcp)
		}
	}

	body = describe(Instance{ID: "x", MCP: &MCPConnect{
		URL: "https://kb.example/mcp", ClientID: "kb-mcp", ClientSecretRequired: true, CallbackPort: 33418,
	}})
	mcp, _ = body["mcp"].(map[string]any)
	if mcp["client_id"] != "kb-mcp" || mcp["client_secret_required"] != true || mcp["callback_port"] != float64(33418) {
		t.Errorf("mcp = %v", mcp)
	}
	caps, _ := body["capabilities"].([]any)
	if !slices.Contains(caps, any("mcp_connect")) {
		t.Errorf("capabilities = %v, want mcp_connect, so its absence means an older core", caps)
	}
}

// A list row's excerpt is what the author said the document is, when the
// frontmatter says, and otherwise how the body opens past its title and the
// callout it leads with.
func TestAnExcerptPrefersWhatTheAuthorSaid(t *testing.T) {
	body := "# Plan\n\n> Status: built.\n\nWhat we will do.\n"
	cases := []struct {
		name  string
		front map[string]any
		want  string
	}{
		{"a description", map[string]any{"description": "The plan for the quarter.", "summary": "Not this."},
			"The plan for the quarter."},
		{"a summary, when there is no description", map[string]any{"summary": "  The plan, briefly.\n"},
			"The plan, briefly."},
		{"in any case", map[string]any{"Description": "Capitalised."}, "Capitalised."},
		{"an empty description is none", map[string]any{"description": " ", "summary": "The summary."},
			"The summary."},
		{"and so is one that is not text", map[string]any{"description": []any{"a", "b"}}, "What we will do."},
		{"otherwise the body, past its title and its callout", nil, "What we will do."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (document.Document{Content: body, FrontmatterExtra: c.front}).Excerpt(excerptRunes); got != c.want {
				t.Errorf("excerpt = %q, want %q", got, c.want)
			}
		})
	}

	t.Run("a long description is cut as the body would be", func(t *testing.T) {
		long := strings.Repeat("A description that goes on and on. ", 10)
		got := document.Document{Content: body, FrontmatterExtra: map[string]any{"description": long}}.Excerpt(excerptRunes)
		if len([]rune(got)) > excerptRunes+1 || !strings.HasSuffix(got, "…") {
			t.Errorf("excerpt = %q", got)
		}
	})
}
