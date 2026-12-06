package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/version"
)

// The chat's name as an AI tool (docs/adr/0050). Its calls are counted
// under ChatClient, and its reads and edits say ChatName, as every AI tool's
// do (docs/adr/0033).
const (
	ChatClient = "codna-chat"
	ChatName   = "CoDNA chat"
)

// Session connects a client to this server, in this process, as actor: how a
// person's chat (internal/chat) reaches the same tools as an AI tool that
// connects over HTTP, through the same middleware, with the same checks.
// Its initialize result carries the instructions and the person's skills.
// scope is where its calls are made, such as a chat's conversation: an
// exchange with an agent continues only there (docs/adr/0051). Close it
// when done.
func (s *Server) Session(ctx context.Context, actor domain.Actor, scope string) (*mcp.ClientSession, error) {
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	info := &auth.TokenInfo{
		UserID:     actor.ID.String(),
		Expiration: time.Now().Add(24 * time.Hour),
		Extra:      map[string]any{actorKey: actor, clientKey: ChatClient, scopeKey: scope},
	}
	server, err := s.mcp.Connect(ctx, asCaller{serverEnd, info}, nil)
	if err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: ChatName, Version: version.Version}, nil)
	session, err := client.Connect(ctx, clientEnd, nil)
	if err != nil {
		_ = server.Close()
		return nil, err
	}
	return session, nil
}

// asCaller is a transport whose every request arrives as if its bearer token
// had been verified as info: what the HTTP endpoint does for a token, done
// for a caller this process already knows.
type asCaller struct {
	mcp.Transport
	info *auth.TokenInfo
}

func (t asCaller) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return callerConn{conn, t.info}, nil
}

type callerConn struct {
	mcp.Connection
	info *auth.TokenInfo
}

func (c callerConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	if req, ok := msg.(*jsonrpc.Request); ok && err == nil {
		req.Extra = &mcp.RequestExtra{TokenInfo: c.info}
	}
	return msg, err
}
