package mcpserver_test

import (
	"fmt"
	"strings"
	"testing"
)

// An AI tool puts a spreadsheet on CoDNA as a sheet, reads it back with its
// size in the header, changes one worksheet, and the rest stay
// (docs/adr/0044).
func TestAnAgentWritesASheet(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	var out struct {
		Document struct {
			Address string `json:"address"`
			Version int    `json:"version"`
		} `json:"document"`
		Created bool `json:"created"`
		Sheets  []struct {
			Name    string `json:"name"`
			Rows    int    `json:"rows"`
			Columns int    `json:"columns"`
		} `json:"sheets"`
		URL string `json:"url"`
	}
	structured(t, dana, "write_sheet", map[string]any{
		"document": "output:finance/q3", "title": "Q3 figures",
		"description": "Sales by region for Q3, from the finance team's workbook.",
		"sheets": map[string]any{
			"regions": []map[string]any{{"region": "Tbilisi", "sales": 1200}, {"region": "Batumi", "sales": 640, "note": nil}},
			"months":  []map[string]any{{"month": "July", "total": 600}},
		},
	}, &out)
	if !out.Created || out.Document.Address != "output:finance/q3" || out.URL != "http://codna.test/d/output:finance/q3" ||
		len(out.Sheets) != 2 || out.Sheets[0].Name != "months" || out.Sheets[1].Rows != 2 || out.Sheets[1].Columns != 3 {
		t.Fatalf("wrote %+v", out)
	}

	page, isErr := call(t, dana, "get_document", map[string]any{"document": "output:finance/q3"})
	if isErr || !strings.Contains(page, "sheets: months (1 row, 2 columns), regions (2 rows, 3 columns)\n") ||
		!strings.Contains(page, "```json regions\n[\n") || !strings.Contains(page, "Sales by region for Q3") {
		t.Fatalf("get_document:\n%s", page)
	}

	// One worksheet changes and one goes; the description stays.
	said, isErr := call(t, dana, "write_sheet", map[string]any{
		"document": "output:finance/q3",
		"sheets":   map[string]any{"regions": []map[string]any{{"region": "Kutaisi", "sales": 300}}, "months": nil},
	})
	if isErr || !strings.Contains(said, "v2") || !strings.Contains(said, "Its sheet: regions (1 row, 2 columns).") ||
		strings.Contains(said, "Only you") {
		t.Fatalf("changing a sheet: %v %s", isErr, said)
	}
	page, _ = call(t, dana, "get_document", map[string]any{"document": "output:finance/q3"})
	if !strings.Contains(page, "Kutaisi") || strings.Contains(page, "Tbilisi") || strings.Contains(page, "```json months") ||
		!strings.Contains(page, "Sales by region for Q3") {
		t.Fatalf("after changing a sheet:\n%s", page)
	}

	// It is private until shared.
	erin := h.connect(t, "sub-erin", "erin@acme.test")
	if said, isErr := call(t, erin, "get_document", map[string]any{"document": "output:finance/q3"}); !isErr {
		t.Errorf("someone else read a private sheet: %s", said)
	}
}

func TestASheetMustBeRows(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	base := map[string]any{"document": "output:finance/bad", "title": "Bad", "description": "Not rows."}
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	for name, tc := range map[string]struct {
		args map[string]any
		says string
	}{
		"an object":        {with(map[string]any{"sheets": map[string]any{"x": map[string]any{"a": 1}}}), "is not rows"},
		"no rows":          {with(map[string]any{"sheets": map[string]any{"x": []any{}}}), "at least one row"},
		"a row of numbers": {with(map[string]any{"sheets": map[string]any{"x": []any{1, 2}}}), "row 1 is not an object"},
		"a list in a cell": {with(map[string]any{"sheets": map[string]any{"x": []map[string]any{{"a": []int{1}}}}}), `"a" is a list or an object`},
		"no sheets":        {with(nil), "sheets"},
		"a new one, untitled": {map[string]any{"document": "output:finance/x", "description": "d",
			"sheets": map[string]any{"x": []map[string]any{{"a": 1}}}}, "a new sheet needs a title"},
	} {
		said, isErr := call(t, dana, "write_sheet", tc.args)
		if !isErr || !strings.Contains(said, tc.says) {
			t.Errorf("%s: %v %s", name, isErr, said)
		}
	}
}

func TestASheetHasLimits(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	rows := make([]map[string]any, 12000)
	for i := range rows {
		rows[i] = map[string]any{"id": i, "name": strings.Repeat("x", 80)}
	}
	said, isErr := call(t, dana, "write_sheet", map[string]any{
		"document": "output:finance/big", "title": "Big", "description": "Too much.",
		"sheets": map[string]any{"all": rows},
	})
	if !isErr || !strings.Contains(said, "at most 1024 KB") {
		t.Errorf("a page over the limit: %v %s", isErr, said)
	}

	many := map[string]any{}
	for i := 0; i < 51; i++ {
		many[fmt.Sprintf("s%d", i)] = []map[string]any{{"a": i}}
	}
	said, isErr = call(t, dana, "write_sheet", map[string]any{
		"document": "output:finance/many", "title": "Many", "description": "Too many.", "sheets": many,
	})
	if !isErr || !strings.Contains(said, "at most 50") {
		t.Errorf("too many sheets: %v %s", isErr, said)
	}
}
