package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listModelsIn struct{}

type modelOut struct {
	Model    string  `json:"model" jsonschema:"provider/model, as an automation's model names it"`
	Default  bool    `json:"default,omitempty"`
	PriceIn  float64 `json:"price_in" jsonschema:"Dollars per million tokens in"`
	PriceOut float64 `json:"price_out" jsonschema:"Dollars per million tokens out"`
}

type listModelsOut struct {
	On      bool       `json:"on" jsonschema:"Whether this instance has asking a model switched on"`
	Models  []modelOut `json:"models"`
	Month   string     `json:"month"`
	LeftUSD float64    `json:"budget_left_usd" jsonschema:"What is left of this month's budget, which every ask on the instance draws on"`
}

// addListModels says which models an automation may ask, and what is left of
// the month's budget (docs/adr/0026).
func (s *Server) addListModels() {
	addTool(s, &mcp.Tool{
		Name:  "list_models",
		Title: "Which models an automation may ask",
		Description: "List the models an automation may name in its model field (provider/model), " +
			"the instance's default, what each costs, and what is left of this month's budget, " +
			"which every ask on the instance draws on. Read it before writing a script that asks.\n\n" +
			"A script asks with\n" +
			"  actions.ask(prompt, { into: 'output:reports/x', documents: [template.address], title })\n" +
			"After the run commits, the automation's model is given the prompt and up to 20 pages " +
			"the owner can read (512KB in all), as material, and its answer -- Markdown -- becomes " +
			"the page at into, in output, written as the owner. The model has no tools: the answer " +
			"never acts. At most 3 asks a run. A dry run asks nothing; the run's record says how each " +
			"ask went and what it cost. An ask is refused when asking is switched off, the model is " +
			"not allowed, or the month's budget is spent.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listModelsIn) (*mcp.CallToolResult, listModelsOut, error) {
		if _, err := actorFrom(req); err != nil {
			res, _ := toolError("%v", err)
			return res, listModelsOut{}, nil
		}
		if s.cfg.Models == nil {
			res, _ := toolError("This server does not ask models.")
			return res, listModelsOut{}, nil
		}
		st, err := s.cfg.Models.Settings(ctx)
		if err != nil {
			res, _ := toolError("%s", describeError("read which models may be asked", err))
			return res, listModelsOut{}, nil
		}
		left := max(st.BudgetCents-(st.SpentMicros+9999)/10000, 0)
		out := listModelsOut{On: st.On, Models: []modelOut{}, Month: st.Month.Format("January 2006"), LeftUSD: float64(left) / 100}
		var lines []string
		for _, m := range st.Allowed {
			p, priced := st.Prices[m]
			o := modelOut{Model: m, Default: m == st.Default, PriceIn: p.In, PriceOut: p.Out}
			out.Models = append(out.Models, o)
			line := "  " + m
			if o.Default {
				line += " (the default)"
			}
			if _, keyed := st.Keys[providerOf(m)]; !keyed {
				line += ": no key for it yet"
			} else if !priced {
				line += ": no price set, so it cannot be asked yet"
			} else {
				line += fmt.Sprintf(": $%g in, $%g out per million tokens", p.In, p.Out)
			}
			lines = append(lines, line)
		}
		var summary strings.Builder
		if !st.On {
			summary.WriteString("Asking a model is switched off on this instance: an ask is refused. Its managers switch it on.\n")
		}
		fmt.Fprintf(&summary, "Models an automation may name:\n%s\n", strings.Join(lines, "\n"))
		if st.BudgetCents <= 0 {
			summary.WriteString("No model budget is set, so every ask is refused until this instance's managers set one.")
		} else {
			fmt.Fprintf(&summary, "$%.2f of %s's budget is left.", out.LeftUSD, out.Month)
		}
		return &mcp.CallToolResult{Content: text("%s", summary.String())}, out, nil
	})
}

func providerOf(ref string) string {
	p, _, _ := strings.Cut(ref, "/")
	return p
}
