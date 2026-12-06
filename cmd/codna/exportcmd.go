package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// exportTree writes the knowledge base out as a directory of markdown.
//
// One of --as and --all is required, and which one is recorded in the
// manifest. --as exports exactly what one person can read. --all exports
// everything: a backup, or a move to another instance. It is the one read in
// CoDNA that no permission bounds, and it exists only here, on the host,
// because whoever runs this already holds the database. No API call can make
// it.
func exportTree(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	asUser := flags.String("as", "", "email of the person to export as")
	all := flags.Bool("all", false, "export every document, whoever can read it (a backup or a move)")
	out := flags.String("out", "", "directory to write into (default codna-export-<date>)")
	spaces := flags.String("space", "", "comma-separated spaces to include (default all)")
	withHistory := flags.Bool("with-history", false, "include every revision")
	includeDeleted := flags.Bool("include-deleted", false, "include tombstoned documents")
	withOriginals := flags.Bool("with-originals", true, "copy ingested source files next to their conversions")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	if (*asUser == "") == !*all {
		return errors.New(
			"give --as <email> to export what one person can read, or --all for everything; " +
				"which one has to be stated")
	}

	root := *out
	if root == "" {
		root = "codna-export-" + time.Now().UTC().Format("2006-01-02")
	}
	if entries, err := os.ReadDir(root); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s already exists and is not empty", root)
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

	actor := cliManagement
	if !*all {
		if actor, err = auth.New(st).ActorByEmail(ctx, *asUser, domain.AuthCLI); err != nil {
			return err
		}
	}

	opts := export.Options{
		WithHistory: *withHistory, IncludeDeleted: *includeDeleted,
		WithOriginals: *withOriginals, All: *all,
	}
	for _, name := range splitCSV(*spaces) {
		space := domain.Space(name)
		if !space.Valid() {
			return fmt.Errorf("unknown space %q", name)
		}
		opts.Spaces = append(opts.Spaces, space)
	}

	// Pages' files are always written beside their pages; the originals of
	// raw only when asked.
	blobs, err := storage.Open(cfg.StorageDriver, cfg.StoragePath)
	if err != nil {
		return fmt.Errorf("open blob storage: %w", err)
	}

	exporter := export.New(st, document.New(st), blobs)
	result, err := exporter.Export(ctx, actor, root, opts)
	if err != nil {
		return err
	}
	details := map[string]any{
		"documents": result.Documents, "revisions": result.Revisions,
		"spaces": *spaces, "include_deleted": *includeDeleted,
	}
	if *all {
		// The one read nothing bounds is on the record: who can run this
		// already holds the database, but a complete copy leaving it is
		// still worth a line in the management audit.
		if err := st.Tx(ctx, func(q *sqlcgen.Queries) error {
			return audit.Record(ctx, q, actor, audit.Entry{Action: "export.all", Details: details})
		}); err != nil {
			return fmt.Errorf("the export is written, but recording it failed: %w", err)
		}
	} else if err := recordActingAs(ctx, st, "export.as", actor, details); err != nil {
		return fmt.Errorf("the export is written, but recording it failed: %w", err)
	}

	abs, _ := filepath.Abs(result.Root)
	fmt.Printf("Exported %d document(s) to %s\n", result.Documents, abs)
	if result.Revisions > 0 {
		fmt.Printf("  %d revision snapshot(s) under %s\n", result.Revisions, export.HistoryDir)
	}
	if result.Files > 0 {
		fmt.Printf("  %d image(s) and file(s) in each page's <slug>.files/ folder\n", result.Files)
	}
	if result.Originals > 0 {
		fmt.Printf("  %d original file(s) alongside their conversions\n", result.Originals)
	}
	if !*all {
		// Said out loud, because an export that quietly contained one person's
		// slice would be mistaken for a backup at exactly the wrong moment.
		fmt.Printf("\nThis is what %s can read, not the whole knowledge base.\n", actor.Email)
		fmt.Printf("Use --all for everything. The scope is recorded in %s.\n", export.ManifestName)
	}
	return nil
}

// importTree reads an exported tree, or any markdown directory, back in.
func importTree(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	asUser := flags.String("as", "", "email of the account to import as (required)")
	space := flags.String("space", "", "space for files whose path does not name one")
	dryRun := flags.Bool("dry-run", false, "report what would be created and updated, and write nothing")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	if flags.NArg() != 1 {
		return errors.New("usage: codna import --as <email> <directory>")
	}
	if *asUser == "" {
		return errors.New("--as is required: imported documents are owned by somebody")
	}
	root := flags.Arg(0)

	defaultSpace := domain.Space(*space)
	if *space != "" && !defaultSpace.Valid() {
		return fmt.Errorf("unknown space %q", *space)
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
		return err
	}

	blobs, err := storage.Open(cfg.StorageDriver, cfg.StoragePath)
	if err != nil {
		return fmt.Errorf("open blob storage: %w", err)
	}
	docs := document.New(st)
	importer := export.NewImporter(st, docs, export.WithFiles(attachment.New(st, blobs, docs)))
	result, err := importer.Import(ctx, actor, root, export.ImportOptions{
		DryRun: *dryRun, DefaultSpace: defaultSpace,
	})
	if err != nil {
		return err
	}
	if !*dryRun {
		if err := recordActingAs(ctx, st, "import.as", actor, map[string]any{
			"created": len(result.Created), "updated": len(result.Updated), "files": len(result.Files),
		}); err != nil {
			return fmt.Errorf("the import is written, but recording it failed: %w", err)
		}
	}

	verb := ""
	if *dryRun {
		verb = "would be "
	}
	fmt.Printf("%d document(s) %screated, %d %supdated\n",
		len(result.Created), verb, len(result.Updated), verb)
	if len(result.Unchanged) > 0 {
		fmt.Printf("%d left unchanged: raw is immutable, and re-importing must not "+
			"rewrite the record of what was received\n", len(result.Unchanged))
	}
	for _, address := range result.Created {
		fmt.Printf("  + %s\n", address)
	}
	for _, address := range result.Updated {
		fmt.Printf("  ~ %s\n", address)
	}
	if len(result.Files) > 0 {
		fmt.Printf("%d image(s) and file(s) %sadded to their pages\n", len(result.Files), verb)
	}
	for _, skipped := range result.Skipped {
		fmt.Fprintf(os.Stderr, "  skipped %s: %s\n", skipped.Path, skipped.Reason)
	}
	if !*dryRun && len(result.Created)+len(result.Updated) > 0 {
		// Links are extracted off the outbox, so a forward reference between
		// two imported files resolves once both exist -- which is why the
		// worker has to actually be running.
		fmt.Println("\nLinks and search are updated by the outbox worker; run `codna serve` if it is not running.")
	}
	return nil
}

// recordActingAs puts a run on the host that acted as a person in the
// management audit, as management via the command line, naming the person:
// whoever runs it can read or write as anyone, and each time is on the
// record, as `export --all` is.
func recordActingAs(ctx context.Context, st *store.Store, action string, person domain.Actor, details map[string]any) error {
	id := person.ID
	return st.Tx(ctx, func(q *sqlcgen.Queries) error {
		return audit.Record(ctx, q, cliManagement, audit.Entry{Action: action, User: &id, Details: details})
	})
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}
