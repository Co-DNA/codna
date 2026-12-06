package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/ingest"
)

// Ingestion is the one way anything enters raw. An agent handed a document --
// a pasted email, a page it fetched, a transcript -- files it here, and it
// becomes evidence the wiki can cite rather than something that lives only in
// a conversation that ends.

type ingestTextIn struct {
	Title   string `json:"title" jsonschema:"What this is. Becomes the document title and its address."`
	Content string `json:"content" jsonschema:"The material itself."`
	Source  string `json:"source,omitempty" jsonschema:"Where it came from: a URL, an email subject, a person. Recorded with the document."`
	Format  string `json:"format,omitempty" jsonschema:"markdown (default), html, or text."`
}

type ingestOut struct {
	Address string `json:"address" jsonschema:"Where it landed. Link to this from wiki documents that use it."`
	Title   string `json:"title"`
	ID      string `json:"id"`
	// Warning surfaces a conversion that technically succeeded but probably
	// lost something, so the model can say so rather than cite an empty page.
	Warning string `json:"warning,omitempty"`
}

func (s *Server) addIngestText() {
	addTool(s, &mcp.Tool{
		Name:  "ingest_text",
		Title: "File source material into raw",
		Description: "Store source material in the raw space, where it becomes citable evidence. " +
			"Use this for anything given to you rather than written by you: a pasted email or " +
			"document, a fetched page, a meeting transcript. Raw is immutable, so file it as it " +
			"is -- do not summarise or tidy it first. Write the summary into wiki afterwards and " +
			"link back to the address this returns. Always record where it came from in source.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ingestTextIn) (*mcp.CallToolResult, ingestOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, ingestOut{}, nil
		}
		if strings.TrimSpace(in.Title) == "" {
			res, _ := toolError("Give the material a title: it becomes the document's address.")
			return res, ingestOut{}, nil
		}

		res, err := s.cfg.Ingest.Text(ctx, actor, ingest.TextInput{
			Title: strings.TrimSpace(in.Title), Content: in.Content,
			Source: strings.TrimSpace(in.Source), Format: in.Format,
		})
		if err != nil {
			out, _ := toolError("%s", describeError("file this into raw", err))
			return out, ingestOut{}, nil
		}

		out := ingestOut{
			Address: res.Address.String(), Title: res.Title,
			ID: res.DocumentID.String(), Warning: res.Warning,
		}
		summary := "Filed as " + out.Address + ". Link to it from wiki as evidence."
		if res.Warning != "" {
			summary += " Note: " + res.Warning
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

type listIngestionsIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum rows, default 20."`
}

type ingestionOut struct {
	Filename string `json:"filename"`
	Status   string `json:"status" jsonschema:"ready, failed, or processing"`
	MimeType string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	Address  string `json:"address,omitempty" jsonschema:"Empty when the ingestion failed, except for a recording, whose page is there first"`
	Error    string `json:"error,omitempty"`
	Source   string `json:"source,omitempty"`
	Uploaded string `json:"uploaded_at"`
	// Transcription says where a recording's transcript stands.
	Transcription string   `json:"transcription,omitempty" jsonschema:"For audio and video: uploading, meeting (a meeting still on, its recording to come), queued, transcribing, done, failed, or untranscribed (no transcription service here)"`
	Progress      *float64 `json:"progress,omitempty" jsonschema:"How far the transcription has got, 0 to 1, when the service says"`
}

type listIngestionsOut struct {
	Ingestions []ingestionOut `json:"ingestions"`
}

func (s *Server) addListIngestions() {
	addTool(s, &mcp.Tool{
		Name:  "list_ingestions",
		Title: "What this user has uploaded",
		Description: "List what this user has fed into raw, most recent first, including uploads " +
			"that failed to convert. A failed ingestion produces no document, so this is the only " +
			"way to answer \"where did the file I uploaded go?\". Recordings (audio and video) are " +
			"listed from the moment they start arriving, with where their transcript stands: a " +
			"recording's raw page is filed at once and gains the transcript as its next version.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listIngestionsIn) (*mcp.CallToolResult, listIngestionsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listIngestionsOut{}, nil
		}
		limit := in.Limit
		if limit <= 0 || limit > 200 {
			limit = 20
		}

		rows, err := s.cfg.Ingest.Recent(ctx, actor, limit)
		if err != nil {
			res, _ := toolError("%s", describeError("list ingestions", err))
			return res, listIngestionsOut{}, nil
		}

		out := listIngestionsOut{Ingestions: make([]ingestionOut, 0, len(rows))}
		if s.cfg.Recordings != nil {
			unfiled, err := s.cfg.Recordings.Unfiled(ctx, actor, limit)
			if err != nil {
				res, _ := toolError("%s", describeError("list ingestions", err))
				return res, listIngestionsOut{}, nil
			}
			for _, r := range unfiled {
				out.Ingestions = append(out.Ingestions, ingestionOut{
					Filename: r.Filename, Status: "processing", MimeType: r.MIMEType, Bytes: r.Bytes,
					Uploaded: r.Created.Format(time.RFC3339), Transcription: r.Status,
				})
			}
		}
		for _, r := range rows {
			out.Ingestions = append(out.Ingestions, ingestionOut{
				Filename: r.Filename, Status: r.Status, MimeType: r.MimeType,
				Bytes: r.ByteSize, Address: r.Address, Error: r.Error,
				Source: r.Source, Uploaded: r.CreatedAt.Format(time.RFC3339),
				Transcription: r.Transcription, Progress: r.Progress,
			})
		}
		return &mcp.CallToolResult{
			Content: text("%d recent ingestion(s).", len(out.Ingestions)),
		}, out, nil
	})
}
