package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/agentview"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/domain"
)

// A page's images and PDFs (docs/adr/0015). An agent reads them; adding them
// comes later.

type getFileIn struct {
	Document string `json:"document" jsonschema:"The page the file is in, or the page whose link to it you are following: an address like wiki:engineering/onboarding, or a document id"`
	File     string `json:"file" jsonschema:"The file's name, such as diagram.png, or its link exactly as the page writes it, such as onboarding.files/diagram.png or ../ops/deploy.files/flow.png"`
}

func (s *Server) addGetFile() {
	addTool(s, &mcp.Tool{
		Name:  "get_file",
		Title: "Look at an image in a page",
		Description: "Look at an image a page shows: a screenshot, a diagram, a scanned form. A page keeps " +
			"its images and PDFs in a folder beside it and shows them with ordinary markdown, such as " +
			"![The deploy pipeline](onboarding.files/diagram.png); get_document lists a page's files in " +
			"its header. Pass the page and the link as the page writes it, or just the file's name, and " +
			"an image comes back as an image you can see. An image larger than 1568 pixels on a side is " +
			"scaled to fit first, which is all a model sees of it anyway. A PDF is described, not sent: " +
			"a person opens it from the page. A dashboard's drawing (an .html file) comes back as its " +
			"HTML, to change and publish again. You see a file only if you can read its page, and a page " +
			"that shows another page's image shows it only to people who can read that one.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in getFileIn) (*mcp.CallToolResult, any, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, nil, nil
		}
		if s.cfg.Files == nil {
			res, _ := toolError("This CoDNA keeps no files.")
			return res, nil, nil
		}
		file, err := s.cfg.Files.FindIn(ctx, actor, in.Document, in.File)
		if err != nil {
			res, _ := toolError("%s", describeFileError(in, err))
			return res, nil, nil
		}
		if actor.IsAgent() {
			s.cfg.Usage.AgentRead(ctx, actor.ID, file.DocumentID)
		} else {
			s.cfg.Reads.Read(ctx, actor.ID, file.DocumentID, domain.ViaFrom(ctx))
		}
		where := fmt.Sprintf("%s in %s (%s, %s)", file.Name, file.Page, file.MIMEType, agentview.Size(file.Size))
		if file.IsDrawing() {
			data, err := s.readFile(ctx, file)
			if err != nil {
				s.log.Error("read a page's file", "path", file.Path(), "error", err)
				res, _ := toolError("Could not read %s: it is recorded, but its bytes could not be read.", where)
				return res, nil, nil
			}
			return drawingText(where, data, file.Href()), nil, nil
		}
		if !file.IsImage() {
			return &mcp.CallToolResult{Content: text(
				"%s is a PDF. CoDNA hands agents images, not PDFs; a person opens it from the page, "+
					"where it is linked as %s.", where, file.Href())}, nil, nil
		}

		data, err := s.readFile(ctx, file)
		if err != nil {
			s.log.Error("read a page's file", "path", file.Path(), "error", err)
			res, _ := toolError("Could not read %s: it is recorded, but its bytes could not be read.", where)
			return res, nil, nil
		}
		view, err := attachment.ForModel(data, file.MIMEType)
		if err != nil {
			res, _ := toolError("Could not show %s: %v. A person can open it from the page.", where, err)
			return res, nil, nil
		}
		desc := where
		if view.Width > 0 {
			desc += fmt.Sprintf(", %d×%d", view.OriginalWidth, view.OriginalHeight)
		}
		if view.Scaled {
			desc += fmt.Sprintf(", scaled to %d×%d", view.Width, view.Height)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: desc},
			&mcp.ImageContent{Data: view.Data, MIMEType: view.MIMEType},
		}}, nil, nil
	})
}

func (s *Server) readFile(ctx context.Context, file attachment.Attachment) ([]byte, error) {
	rc, err := s.cfg.Files.Open(ctx, file)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, attachment.MaxBytes+1))
}

func describeFileError(in getFileIn, err error) string {
	switch {
	case errors.Is(err, domain.ErrInvalid):
		return fmt.Sprintf("Could not read %q: %s. Pass the file's name, or its link as the page writes it.",
			in.File, domain.Message(err))
	case errors.Is(err, domain.ErrNotFound):
		return fmt.Sprintf("Could not read %q from %s: no such file, or its page is private to someone else. "+
			"get_document lists the files a page holds.", in.File, in.Document)
	}
	return describeError("read "+in.File, err)
}
