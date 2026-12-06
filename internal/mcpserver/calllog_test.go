package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestEachToolCallIsLogged(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-logged", "logged@acme.test")

	call(t, session, "whoami", map[string]any{})
	if _, isErr := call(t, session, "get_document", map[string]any{"document": "wiki:nowhere/at-all"}); !isErr {
		t.Fatal("reading a document that does not exist succeeded")
	}

	logs := h.logs.String()
	for _, want := range []string{
		`msg="mcp call"`, "tool=whoami", "actor=logged@acme.test", "outcome=ok",
		"tool=get_document", "outcome=refused", "no such document",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log has no %q:\n%s", want, logs)
		}
	}
}

// Each call is counted too, by person, tool and outcome, so how agents use
// the instance outlives the log. A tool the server does not have is counted
// under one name, so a client cannot fill the table with names it made up.
func TestEachToolCallIsCounted(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-counted", "counted@acme.test")

	call(t, session, "whoami", map[string]any{})
	call(t, session, "whoami", map[string]any{})
	call(t, session, "get_document", map[string]any{"document": "wiki:nowhere/at-all"})
	// The SDK answers an unknown tool with a protocol error, which is the point.
	_, _ = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "no_such_tool", Arguments: map[string]any{}})

	rows, err := st.Pool().Query(context.Background(), `
		SELECT d.tool || ' ' || d.outcome || ' ' || d.count
		FROM usage_daily d JOIN users u ON u.id = d.user_id
		WHERE u.email = 'counted@acme.test' AND d.activity = 'mcp'
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		got = append(got, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{"(unknown) error 1", "get_document refused 1", "whoami ok 2"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("counted %v, want %v", got, want)
	}
}
