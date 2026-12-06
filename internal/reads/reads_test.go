package reads

import "testing"

// A tool is named as people say it, from what it calls itself in MCP
// initialize; anything else keeps its own name, cut to a safe one.
func TestLabel(t *testing.T) {
	for name, want := range map[string]string{
		"claude-ai":             "Claude",
		"Claude":                "Claude",
		"claude-code":           "Claude Code",
		"openai-mcp":            "ChatGPT",
		"ChatGPT":               "ChatGPT",
		"codex-mcp-client":      "Codex",
		"gemini-cli-mcp-client": "Gemini",
		"Cursor":                "Cursor",
		"my-agent <script>":     "my-agent script",
		"":                      "",
	} {
		if got := Label(name); got != want {
			t.Errorf("Label(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestToolOf(t *testing.T) {
	for via, want := range map[string]string{
		"mcp:Claude": "Claude",
		"mcp":        "an AI tool",
		"web":        "",
		"suggestion": "",
		"":           "",
	} {
		if got := ToolOf(via); got != want {
			t.Errorf("ToolOf(%q) = %q, want %q", via, got, want)
		}
	}
}
