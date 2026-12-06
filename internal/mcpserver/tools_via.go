package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
)

// clientKey is the entry under TokenInfo.Extra carrying the OAuth client the
// token was issued to: one connection from one AI tool (docs/adr/0033).
const clientKey = "codna.client"

// withTool learns which AI tool a token belongs to, and says so on each of
// its tool calls (docs/adr/0033).
//
// The endpoint keeps nothing between requests, so the tool's name, from its
// initialize (or, on the newer protocol, from each request's own client
// info), is kept against the token's OAuth client. A tool call then runs
// with "mcp:<tool>" in its context: its versions record it, and the pages
// it opens are counted under it.
func (s *Server) withTool(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		client := requestClient(req)
		switch method {
		case "initialize":
			if p, ok := req.GetParams().(*mcp.InitializeParams); ok && p != nil && p.ClientInfo != nil {
				s.cfg.Reads.NoteClient(ctx, client, p.ClientInfo.Name, p.ClientInfo.Version)
			}
		case "tools/call":
			if call, ok := req.(*mcp.CallToolRequest); ok {
				// A client on the newer protocol names itself on every call.
				if info := call.ClientInfo(); info != nil {
					s.cfg.Reads.NoteClient(ctx, client, info.Name, info.Version)
				}
			}
			label := s.cfg.Reads.Tool(ctx, client)
			if client == ChatClient {
				// CoDNA's own chat, in this process (docs/adr/0050).
				label = ChatName
			}
			ctx = domain.WithVia(ctx, domain.ViaTool(label))
		}
		return next(ctx, method, req)
	}
}

// requestClient is the OAuth client of any request's token, "" when the
// token names none.
func requestClient(req mcp.Request) string {
	extra := req.GetExtra()
	if extra == nil || extra.TokenInfo == nil {
		return ""
	}
	client, _ := extra.TokenInfo.Extra[clientKey].(string)
	return client
}
