package mcpserver_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"sort"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/tool_interface.json from the tools as they are")

// toolInterface is what a client remembers of a tool between connecting and
// calling it: the names of its inputs and of its output's fields.
type toolInterface struct {
	Input  []string `json:"input"`
	Output []string `json:"output,omitempty"`
}

// A client keeps the tools it read when it connected, for as long as the
// session lasts -- the Claude app's connector does not read them again. So a
// release may add tools, inputs and output fields, and never take one away:
// on 2026-10-14 a removed input was refused as an "unexpected additional
// property" in a session that still offered it. testdata/tool_interface.json
// records every tool as released; this fails when one loses anything. After
// adding, run `go test ./internal/mcpserver -run ToolInterfaces -update`.
func TestToolInterfacesOnlyGrow(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-iface", "iface@acme.test")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	current := map[string]toolInterface{}
	for _, tool := range tools.Tools {
		current[tool.Name] = toolInterface{
			Input: propertyNames(tool.InputSchema), Output: propertyNames(tool.OutputSchema),
		}
		// Claude Code cuts a description at 2048 characters, and the end of
		// one is often the part that says what will be refused.
		if n := len([]rune(tool.Description)); n > 2048 {
			t.Errorf("%s's description is %d characters; clients keep 2048", tool.Name, n)
		}
	}

	const golden = "testdata/tool_interface.json"
	if *update {
		raw, _ := json.MarshalIndent(current, "", "  ")
		if err := os.WriteFile(golden, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v; run with -update to record the tools", err)
	}
	var released map[string]toolInterface
	if err := json.Unmarshal(raw, &released); err != nil {
		t.Fatal(err)
	}
	for name, was := range released {
		now, ok := current[name]
		if !ok {
			t.Errorf("tool %s was released and is gone", name)
			continue
		}
		for _, in := range was.Input {
			if !slices.Contains(now.Input, in) {
				t.Errorf("%s lost its input %q", name, in)
			}
		}
		for _, out := range was.Output {
			if len(now.Output) > 0 && !slices.Contains(now.Output, out) {
				t.Errorf("%s lost its output field %q", name, out)
			}
		}
	}
	for name := range current {
		if _, ok := released[name]; !ok {
			t.Errorf("tool %s is not recorded; run with -update", name)
		}
	}
}

func propertyNames(schema any) []string {
	raw, err := json.Marshal(schema)
	if err != nil || string(raw) == "null" {
		return nil
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(raw, &s)
	names := make([]string, 0, len(s.Properties))
	for n := range s.Properties {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
