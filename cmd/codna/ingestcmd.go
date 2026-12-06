package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// ingestDir bulk-loads a directory into raw.
//
// This is how a company gets started: point it at the shared drive, the folder
// of policy PDFs, the pile of exported Confluence HTML. Everything lands in
// raw as evidence -- converted, not interpreted -- and the wiki is written
// afterwards from what is there, which is the order the whole system assumes.
//
// Distinct from `codna import`, which reads a structured tree back in and
// preserves addresses, ids and history. Use that to round-trip an export or
// migrate an Obsidian vault; use this for material that has no structure to
// preserve.
//
// Deliberately not resumable by default: re-running produces a second copy of
// each file rather than silently reconciling, because deciding two versions of
// handbook.pdf are the same document is a judgement, not a hash comparison.
// --skip-existing is there for when the operator has made that judgement.
func ingestDir(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("ingest", flag.ContinueOnError)
	asUser := flags.String("as", "", "email of the account to file the documents under (required)")
	// --user is accepted as well: it is what the first version of this command
	// took, and an operator with it in a script should not be told it is wrong.
	alsoUser := flags.String("user", "", "alias for --as")
	dryRun := flags.Bool("dry-run", false, "list what would be imported and stop")
	skipExisting := flags.Bool("skip-existing", false, "skip files already ingested under the same name")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("usage: codna ingest --as <email> <directory>")
	}
	root := flags.Arg(0)
	if *asUser == "" {
		*asUser = *alsoUser
	}
	if *asUser == "" {
		return errors.New("--as is required: every document has an owner, and a bulk ingest is no exception")
	}

	files, err := collectFiles(root)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no importable files under %s", root)
	}

	if *dryRun {
		fmt.Printf("%d file(s) would be ingested from %s:\n", len(files), root)
		for _, f := range files {
			fmt.Printf("  %s\n", f)
		}
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer st.Close()

	actor, err := auth.New(st).ActorByEmail(ctx, *asUser, domain.AuthCLI)
	if err != nil {
		return fmt.Errorf("%w: create them first with `codna people create`", err)
	}

	blobs, err := storage.Open(cfg.StorageDriver, cfg.StoragePath)
	if err != nil {
		return fmt.Errorf("open blob storage: %w", err)
	}
	svc := ingest.New(st, blobs, ingest.WithMaxBytes(cfg.MaxUploadBytes))
	readPDFsApart(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	already := map[string]bool{}
	if *skipExisting {
		rows, err := st.ListIngestions(ctx, sqlcgen.ListIngestionsParams{
			UserID: actor.ID, RowLimit: 100000,
		})
		if err != nil {
			return fmt.Errorf("check existing ingestions: %w", err)
		}
		for _, r := range rows {
			already[r.Filename] = true
		}
	}

	var ingested, skipped int
	var failures []string
	// Each run that filed something is in the management audit, an
	// interrupted one too.
	defer func() {
		if ingested == 0 {
			return
		}
		if err := recordActingAs(context.WithoutCancel(ctx), st, "ingest.as", actor, map[string]any{
			"ingested": ingested, "skipped": skipped, "failed": len(failures),
		}); err != nil {
			fmt.Fprintf(os.Stderr, "the files are ingested, but recording it failed: %v\n", err)
		}
	}()

	for _, path := range files {
		name := filepath.Base(path)
		if already[name] {
			skipped++
			continue
		}

		f, err := os.Open(path)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		res, err := svc.File(ctx, actor, name, f)
		f.Close()

		if err != nil {
			// Reported and carried on rather than aborted: stopping a 4,000
			// file import on one unreadable PDF wastes the other 3,999, and
			// the original is stored either way.
			failures = append(failures, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		ingested++
		line := fmt.Sprintf("  %s → %s", name, res.Address)
		if res.Warning != "" {
			line += "  (" + res.Warning + ")"
		}
		fmt.Println(line)

		if ctx.Err() != nil {
			return fmt.Errorf("interrupted after %d file(s)", ingested)
		}
	}

	fmt.Printf("\ningested %d, skipped %d, failed %d\n", ingested, skipped, len(failures))
	for _, f := range failures {
		fmt.Fprintf(os.Stderr, "  failed: %s\n", f)
	}
	if ingested > 0 {
		fmt.Println("\nSearch is updated by the outbox worker; run `codna serve` if it is not running.")
	}
	if len(failures) > 0 && ingested == 0 {
		return fmt.Errorf("nothing could be ingested")
	}
	return nil
}

// collectFiles walks the directory, skipping what is never source material.
func collectFiles(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	if !info.IsDir() {
		return []string{root}, nil
	}

	var out []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			// Version control internals, dependency trees and editor caches
			// are not knowledge, and one .git directory dwarfs the documents.
			if name != root && (strings.HasPrefix(name, ".") ||
				name == "node_modules" || name == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || name == "Thumbs.db" {
			return nil
		}
		// A link is not a file of this directory: it can point anywhere on
		// the host, and what it points at would become a page.
		if !d.Type().IsRegular() {
			return nil
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// readPDFsApart has PDFs read by this binary in a process of their own
// (ingest.ReadPDFsApart), so one that sends the reader round for ever is
// killed instead of holding a core of the server. Where the binary cannot be
// found, they are read in this process, as before.
func readPDFsApart(log *slog.Logger) {
	exe, err := os.Executable()
	if err != nil {
		log.Warn("PDFs are read in the server's own process: its program could not be found", "error", err)
		return
	}
	ingest.ReadPDFsApart(exe)
}
