package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// Who can see what. A share answers for itself when it is made; these answer
// afterwards, which is when the question comes up: "what does Theodor see
// now?", "who else has the proposals?". They are asked by whoever may share a
// document -- its owner and its editors (adr/0020) -- so they disclose nothing
// the asker could not already piece together a document at a time.

type listAccessIn struct {
	Document string `json:"document" jsonschema:"Address or id"`
}

type grantOut struct {
	Grantee    string `json:"grantee" jsonschema:"An email address, or group:slug; group:everyone is the whole organisation"`
	Name       string `json:"name,omitempty"`
	Permission string `json:"permission" jsonschema:"read or write"`
	Reason     string `json:"reason" jsonschema:"How it was given: direct, bulk_tag, link_suggestion, script, folder, or import"`
	GrantedAt  string `json:"granted_at"`
	Folder     string `json:"folder,omitempty" jsonschema:"The standing folder share (space:path) that covers it, which keeps sharing what is put in that folder"`
	// SharedBy: the owner, or an editor -- either may share (adr/0020).
	SharedBy *personOut `json:"shared_by,omitempty" jsonschema:"Who made this share: the owner, or one of the document's editors"`
}

type listAccessOut struct {
	Document string     `json:"document"`
	Owner    *personOut `json:"owner,omitempty"`
	Grants   []grantOut `json:"grants"`
	// HoldsDataFrom are the connections whose data it holds (docs/adr/0038).
	HoldsDataFrom []string `json:"holds_data_from,omitempty" jsonschema:"Connections whose data an automation wrote into it, as owner/name: only those who may see each one's data open it, whoever it is shared with"`
}

func (s *Server) addListAccess() {
	addTool(s, &mcp.Tool{
		Name:  "list_access",
		Title: "Who can see a document",
		Description: "List everyone a document is shared with -- people and groups, read or " +
			"write, how each share was made and by whom -- besides its owner, who always can. " +
			"Its owner and its editors may ask: anyone who can edit a document can share it. " +
			"To go the other way, from a person to everything they were given, use shared_with.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listAccessIn) (*mcp.CallToolResult, listAccessOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listAccessOut{}, nil
		}
		grants, err := s.cfg.Sharing.ListAccess(ctx, actor, in.Document)
		if err != nil {
			msg := describeError("list who can see "+in.Document, err)
			if errors.Is(err, domain.ErrForbidden) {
				msg += s.ownerHint(ctx, actor, in.Document, "list the access of", true)
			}
			res, _ := toolError("%s", msg)
			return res, listAccessOut{}, nil
		}
		doc, err := s.cfg.Documents.Get(ctx, actor, in.Document)
		if err != nil {
			res, _ := toolError("%s", describeError("read "+in.Document, err))
			return res, listAccessOut{}, nil
		}
		sources, err := s.cfg.Sharing.DataSources(ctx, actor, in.Document)
		if err != nil {
			res, _ := toolError("%s", describeError("list who can see "+in.Document, err))
			return res, listAccessOut{}, nil
		}
		data := ""
		if len(sources) > 0 {
			refs := make([]string, 0, len(sources))
			for _, d := range sources {
				refs = append(refs, d.Ref)
			}
			data = fmt.Sprintf("\nIt holds data from %s: only those who may see that data open it, "+
				"whoever it is shared with.", strings.Join(refs, ", "))
		}

		out := listAccessOut{
			Document: doc.Address.String(), Owner: s.person(ctx, &doc.CreatedBy),
			Grants: make([]grantOut, 0, len(grants)),
		}
		for _, d := range sources {
			out.HoldsDataFrom = append(out.HoldsDataFrom, d.Ref)
		}
		lines := []string{}
		for _, g := range grants {
			out.Grants = append(out.Grants, grantOut{
				Grantee: g.Principal.Label, Name: g.Principal.Name,
				Permission: string(g.Permission), Reason: g.Reason,
				GrantedAt: g.CreatedAt.Format(time.RFC3339),
				SharedBy:  s.person(ctx, g.GrantedBy),
			})
			lines = append(lines, fmt.Sprintf("  %s  %s  (%s, %s)",
				g.Principal.Label, g.Permission, g.Reason, g.CreatedAt.Format("2006-01-02")))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{
				Content: text("%s is shared with nobody: only its owner can see it.%s", out.Document, data),
			}, out, nil
		}
		return &mcp.CallToolResult{
			Content: text("%s is shared with:\n%s%s", out.Document, strings.Join(lines, "\n"), data),
		}, out, nil
	})
}

type sharedWithIn struct {
	Person string `json:"person" jsonschema:"An email address, or group:slug"`
	Folder string `json:"folder,omitempty" jsonschema:"Only documents in this folder or beneath it, as space:path (wiki:se); a folder without a space is in wiki"`
}

type sharedDocOut struct {
	Address    string     `json:"address"`
	Title      string     `json:"title"`
	Permission string     `json:"permission" jsonschema:"The most any of the grants below gives: read or write"`
	Via        []grantOut `json:"via" jsonschema:"Every grant that lets them open it: to them, or to a group they are in"`
}

type folderShareOut struct {
	Folder     string `json:"folder" jsonschema:"space:path; the folder and every folder beneath it"`
	Grantee    string `json:"grantee"`
	Permission string `json:"permission"`
	Since      string `json:"since"`
}

type sharedWithOut struct {
	Person    string           `json:"person"`
	Documents []sharedDocOut   `json:"documents"`
	Folders   []folderShareOut `json:"folders" jsonschema:"Standing folder shares that reach them: what is put in these folders later is shared too"`
	Truncated bool             `json:"truncated" jsonschema:"The answer was cut short; narrow it with folder"`
}

func viewFolderShares(shares []sharing.FolderShare) []folderShareOut {
	out := make([]folderShareOut, 0, len(shares))
	for _, f := range shares {
		out = append(out, folderShareOut{
			Folder: f.Folder.String(), Grantee: f.Principal.Ref(),
			Permission: string(f.Permission), Since: f.CreatedAt.Format(time.RFC3339),
		})
	}
	return out
}

func (s *Server) addSharedWith() {
	addTool(s, &mcp.Tool{
		Name:  "shared_with",
		Title: "What a person was given",
		Description: "List what this person has given someone else -- a person or a group -- " +
			"and through which shares: given to them directly, or to a group they are in, Everyone " +
			"included. Their own documents, and other people's they shared as an editor. Answers " +
			"\"what does Theodor see of mine now?\" in one call. Shares somebody else made on other " +
			"people's documents are theirs to report.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sharedWithIn) (*mcp.CallToolResult, sharedWithOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, sharedWithOut{}, nil
		}
		result, err := s.cfg.Sharing.SharedWith(ctx, actor, in.Person, in.Folder)
		if err != nil {
			res, _ := toolError("%s", describeError("list what "+in.Person+" was given", err))
			return res, sharedWithOut{}, nil
		}
		docs := result.Documents

		out := sharedWithOut{
			Person: result.Principal.Ref(), Documents: make([]sharedDocOut, 0, len(docs)),
			Folders: viewFolderShares(result.Folders), Truncated: result.Truncated,
		}
		var lines []string
		for _, d := range docs {
			v := sharedDocOut{
				Address: d.Document.Address.String(), Title: d.Document.Title,
				Permission: string(d.Permission),
			}
			var via []string
			for _, g := range d.Via {
				v.Via = append(v.Via, grantOut{
					Grantee: g.Grantee, Permission: string(g.Permission), Reason: g.Reason,
					GrantedAt: g.GrantedAt.Format(time.RFC3339), Folder: g.Folder,
				})
				how := g.Grantee + " " + g.Reason
				if g.Folder != "" {
					how = g.Grantee + " by the folder share of " + g.Folder
				}
				via = append(via, how)
			}
			out.Documents = append(out.Documents, v)
			lines = append(lines, fmt.Sprintf("  %s  %s  (via %s)", v.Address, v.Permission, strings.Join(via, ", ")))
		}
		var folders []string
		for _, f := range out.Folders {
			folders = append(folders, fmt.Sprintf("  %s  %s  (via %s)", f.Folder, f.Permission, f.Grantee))
		}
		standing := ""
		if len(folders) > 0 {
			standing = "\n\nFolders shared with them, so what you put there later is shared too:\n" + strings.Join(folders, "\n")
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{
				Content: text("%s can open nothing you own or shared.%s", out.Person, standing),
			}, out, nil
		}
		summary := fmt.Sprintf("%s can open %d documents you own or shared:\n%s%s", out.Person, len(lines), strings.Join(lines, "\n"), standing)
		if out.Truncated {
			summary += "\n\nThe list was cut short; narrow it with folder."
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}
