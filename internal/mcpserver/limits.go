package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/ratelimit"
)

// costlyTools take an upload or reach a model, as the REST API's costly
// routes do: a caller's calls to them are counted with those.
var costlyTools = map[string]bool{
	"ingest_text":    true,
	"ask_agent":      true,
	"run_automation": true,
	// docs/adr/0070: a session runs on a model.
	"start_session":   true,
	"send_to_session": true,
}

// limitCostly holds a caller to the costly limit on the tools that upload
// or reach a model. Over it the tool answers when to come back, as a tool
// result: a model can wait, where a protocol error would end its turn.
func (s *Server) limitCostly(next mcp.MethodHandler) mcp.MethodHandler {
	if s.cfg.Costly == nil {
		return next
	}
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || call.Params == nil || !costlyTools[call.Params.Name] {
			return next(ctx, method, req)
		}
		actor, ok := requestActor(req)
		if !ok {
			return next(ctx, method, req)
		}
		if wait := s.cfg.Costly.Take(actor.ID.String()); wait > 0 {
			s.log.Warn("rate limited", "what", "uploads and model calls", "actor", actor.Email, "tool", call.Params.Name)
			res, _ := toolError("Too many uploads and requests to a model in a minute. Try %s again in %d seconds.",
				call.Params.Name, ratelimit.Seconds(wait))
			return res, nil
		}
		return next(ctx, method, req)
	}
}
