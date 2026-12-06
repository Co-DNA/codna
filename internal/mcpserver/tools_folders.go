package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// Standing folder shares (docs/adr/0014). Giving someone a folder used to be
// a share of every page in it plus an automation per folder and recipient for
// the pages to come.

type shareFolderIn struct {
	Folder     string `json:"folder" jsonschema:"Comma-separated folders as space:path, for example wiki:se/proposals. Each covers every folder beneath it; wiki: alone is the whole space."`
	Recipient  string `json:"recipient" jsonschema:"Comma-separated email addresses, or group:slug for a team"`
	Permission string `json:"permission,omitempty" jsonschema:"read (default) or write"`
}

type shareFolderOut struct {
	Shares  []folderShareOut `json:"folder_shares"`
	Granted []string         `json:"granted" jsonschema:"Documents already in the folders, shared now"`
	Skipped []struct {
		Document string `json:"document"`
		Reason   string `json:"reason"`
	} `json:"skipped"`
}

func (s *Server) addShareFolder() {
	addTool(s, &mcp.Tool{
		Name:  "share_folder",
		Title: "Share a folder, now and from now on",
		Description: "Share a folder of this person's with people or teams, standing: every " +
			"document of theirs in it and beneath it is shared now, and every one they put " +
			"there later -- by writing it there or moving it there -- is shared as it arrives. " +
			"Only their own documents: a page someone else keeps in the same folder is theirs " +
			"to share. Several folders and several recipients can go in one call. Run " +
			"preview_share with the folder first and show the person what it covers and what " +
			"it links to; never share on your own initiative. Sharing again changes the " +
			"permission; unshare_folder ends it.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in shareFolderIn) (*mcp.CallToolResult, shareFolderOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, shareFolderOut{}, nil
		}
		folders, recipients := splitList(in.Folder), splitList(in.Recipient)
		if len(folders) == 0 || len(recipients) == 0 {
			res, _ := toolError("Give a folder and a recipient.")
			return res, shareFolderOut{}, nil
		}

		out := shareFolderOut{Shares: []folderShareOut{}, Granted: []string{}}
		seen := map[string]bool{}
		var lines []string
		for _, folder := range folders {
			for _, recipient := range recipients {
				res, err := s.cfg.Sharing.ShareFolder(ctx, actor, folder, recipient, domain.Permission(in.Permission))
				if err != nil {
					msg := describeError(fmt.Sprintf("share %s with %s", folder, recipient), err)
					if len(out.Shares) > 0 {
						msg += fmt.Sprintf(" These were shared before it: %s.", strings.Join(lines, "; "))
					}
					result, _ := toolError("%s", msg)
					return result, out, nil
				}
				out.Shares = append(out.Shares, viewFolderShares([]sharing.FolderShare{res.Share})...)
				for _, g := range res.Granted {
					if !seen[g.Address.String()] {
						seen[g.Address.String()] = true
						out.Granted = append(out.Granted, g.Address.String())
					}
				}
				for _, sk := range res.Skipped {
					if sk.Reason == sharing.ReasonAlreadyHasAccess {
						continue
					}
					out.Skipped = append(out.Skipped, struct {
						Document string `json:"document"`
						Reason   string `json:"reason"`
					}{sk.Ref, sk.Reason})
				}
				lines = append(lines, fmt.Sprintf("%s with %s (%s), %d shared now",
					res.Share.Folder, res.Share.Principal.Ref(), res.Share.Permission, len(res.Granted)))
			}
		}
		summary := "Shared " + strings.Join(lines, "; ") +
			". What is put in these folders from now on is shared as it arrives."
		if len(out.Skipped) > 0 {
			summary += fmt.Sprintf(" %d document(s) could not be shared; see skipped.", len(out.Skipped))
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

type unshareFolderIn struct {
	Folder         string `json:"folder" jsonschema:"The folder as space:path, as it was shared"`
	Recipient      string `json:"recipient" jsonschema:"An email address, or group:slug"`
	RevokeExisting bool   `json:"revoke_existing,omitempty" jsonschema:"Also take back what the folder share already shared. A document shared with them directly stays shared."`
}

func (s *Server) addUnshareFolder() {
	addTool(s, &mcp.Tool{
		Name:  "unshare_folder",
		Title: "Stop sharing a folder",
		Description: "End a standing folder share: nothing put in the folder from now on is " +
			"shared by it. What it already shared stays shared unless revoke_existing is set. " +
			"Ask the person which they mean.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in unshareFolderIn) (*mcp.CallToolResult, okOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, okOut{}, nil
		}
		revoked, err := s.cfg.Sharing.UnshareFolder(ctx, actor, in.Folder, in.Recipient, in.RevokeExisting)
		if err != nil {
			res, _ := toolError("%s", describeError("stop sharing "+in.Folder, err))
			return res, okOut{}, nil
		}
		msg := fmt.Sprintf("%s is no longer shared with %s as a folder.", in.Folder, in.Recipient)
		if in.RevokeExisting {
			msg += fmt.Sprintf(" %d document(s) it had shared were taken back.", revoked)
		} else {
			msg += " What it already shared stays shared."
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, okOut{OK: true, Message: msg}, nil
	})
}

type listFolderSharesOut struct {
	FolderShares []folderShareOut `json:"folder_shares"`
}

func (s *Server) addListFolderShares() {
	addTool(s, &mcp.Tool{
		Name:  "list_folder_shares",
		Title: "Which folders are shared, and with whom",
		Description: "List this person's standing folder shares: which folders, with whom, " +
			"read or write. Each goes on sharing what they put in that folder.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, listFolderSharesOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listFolderSharesOut{}, nil
		}
		shares, err := s.cfg.Sharing.ListFolderShares(ctx, actor)
		if err != nil {
			res, _ := toolError("%s", describeError("list folder shares", err))
			return res, listFolderSharesOut{}, nil
		}
		out := listFolderSharesOut{FolderShares: viewFolderShares(shares)}
		if len(shares) == 0 {
			return &mcp.CallToolResult{Content: text("No folders are shared.")}, out, nil
		}
		var lines []string
		for _, f := range out.FolderShares {
			lines = append(lines, fmt.Sprintf("  %s  %s  %s", f.Folder, f.Grantee, f.Permission))
		}
		return &mcp.CallToolResult{
			Content: text("%d folder share(s):\n%s", len(lines), strings.Join(lines, "\n")),
		}, out, nil
	})
}
