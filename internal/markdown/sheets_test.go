package markdown

import (
	"strings"
	"testing"
)

func TestReadSheet(t *testing.T) {
	shape, err := ReadSheet([]byte(`[{"a":1,"b":"x"},{"c":true,"a":null}]`))
	if err != nil || shape != (SheetShape{Rows: 2, Columns: 3}) {
		t.Fatalf("rows: %+v %v", shape, err)
	}
	for value, says := range map[string]string{
		`{"a":1}`:         "array of rows",
		`[]`:              "at least one row",
		`[1]`:             "row 1 is not an object",
		`[{"a":1},[]]`:    "row 2 is not an object",
		`[{"a":{"b":1}}]`: `"a" is a list or an object`,
		`not json`:        "array of rows",
	} {
		if _, err := ReadSheet([]byte(value)); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", value, err)
		}
	}
	wide := make([]string, SheetMaxColumns+1)
	for i := range wide {
		wide[i] = `"c` + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + strings.Repeat("y", i/26) + `":1`
	}
	if _, err := ReadSheet([]byte(`[{` + strings.Join(wide, ",") + `}]`)); err == nil || !strings.Contains(err.Error(), "at most 500 columns") {
		t.Errorf("too wide: %v", err)
	}
}

func TestSheetsOf(t *testing.T) {
	body := "# Figures\n\n## Data\n\n```json regions\n[\n{\"r\":\"T\",\"n\":1}\n]\n```\n\n```json settings\n{\"a\":1}\n```\n"
	got := SheetsOf(body)
	if len(got) != 1 || got[0].String() != "regions (1 row, 2 columns)" {
		t.Fatalf("%+v", got)
	}
}
