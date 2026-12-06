package markdown

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Sheets (docs/adr/0044): a dataset that is rows -- an array of at least one
// object, every value a string, number, boolean or null -- is drawn as a
// grid. Nothing else about it is known: no column types, no row ids. The
// web reads it the same way (web/src/lib/sheet.ts).

// Limits on a page written as sheets.
const (
	// SheetMaxPage is the most a page written with write_sheet may hold:
	// every version is kept, so a sheet is what people and AI tools read,
	// not a source system's whole table.
	SheetMaxPage = 1 << 20
	// SheetMaxDatasets is the most datasets such a page may have.
	SheetMaxDatasets = 50
	// SheetMaxColumns is the most columns drawn as a grid.
	SheetMaxColumns = 500
)

// SheetShape is a sheet's size.
type SheetShape struct {
	Rows, Columns int
}

// ReadSheet says how big the sheet a dataset's JSON holds is, or why it is
// not one. Its columns are every key of its rows.
func ReadSheet(value []byte) (SheetShape, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(value, &rows); err != nil {
		return SheetShape{}, fmt.Errorf("a sheet is an array of rows, each an object such as {\"region\": \"Tbilisi\", \"sales\": 1200}")
	}
	if len(rows) == 0 {
		return SheetShape{}, fmt.Errorf("a sheet needs at least one row")
	}
	columns := map[string]bool{}
	for i, raw := range rows {
		var row map[string]json.RawMessage
		if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(trimmed, &row) != nil {
			return SheetShape{}, fmt.Errorf("row %d is not an object of column to value", i+1)
		}
		for key, cell := range row {
			if c := bytes.TrimSpace(cell); len(c) > 0 && (c[0] == '{' || c[0] == '[') {
				return SheetShape{}, fmt.Errorf("row %d's %q is a list or an object; a cell is text, a number, true, false or null", i+1, key)
			}
			if !columns[key] {
				if len(columns) == SheetMaxColumns {
					return SheetShape{}, fmt.Errorf("a sheet has at most %d columns", SheetMaxColumns)
				}
				columns[key] = true
			}
		}
	}
	return SheetShape{Rows: len(rows), Columns: len(columns)}, nil
}

// SheetsOf names each dataset of a page that is a sheet, with its size, in
// the page's order.
func SheetsOf(body string) []NamedSheet {
	var out []NamedSheet
	for _, d := range Datasets(body) {
		if shape, err := ReadSheet([]byte(d.Value)); err == nil {
			out = append(out, NamedSheet{Name: d.Name, SheetShape: shape})
		}
	}
	return out
}

// NamedSheet is one of a page's sheets.
type NamedSheet struct {
	Name string
	SheetShape
}

// String reads as "regions (12 rows, 4 columns)".
func (s NamedSheet) String() string {
	return fmt.Sprintf("%s (%s, %s)", s.Name, count(s.Rows, "row"), count(s.Columns, "column"))
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}
