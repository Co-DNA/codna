package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/store"
)

// reindex rebuilds the search index from Postgres.
//
// Built into a fresh collection and swapped in by moving the alias, so search
// keeps answering from the old index throughout and there is never a window
// where the knowledge base looks empty; see indexer.Rebuild.
//
// Needed whenever the indexed *representation* changes rather than the
// documents themselves -- a different excerpt, a new field, or a fix to how
// markdown is flattened into indexable text.
func reindex(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("reindex", flag.ContinueOnError)
	if err := parseAll(flags, args); err != nil || flags.NArg() != 0 {
		return errUsage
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

	searchClient := search.New(search.Config{
		URL: cfg.TypesenseURL, APIKey: cfg.TypesenseAPIKey, Alias: cfg.SearchCollection,
	})
	if err := searchClient.Ensure(ctx); err != nil {
		return fmt.Errorf("prepare search index: %w", err)
	}

	started := time.Now()
	fmt.Println("Rebuilding the search index …")
	report, err := indexer.New(st, searchClient).Rebuild(ctx, indexer.RebuildOptions{
		Progress: func(n int) { fmt.Printf("  %d documents…\n", n) },
	})
	for _, f := range report.Failures {
		fmt.Printf("  failed: %s — %s\n", f.ID, f.Error)
	}
	if err != nil {
		return err
	}

	fmt.Printf("Reindexed %d documents into %s in %s, and caught up on %d changed while it ran.\n",
		report.Indexed, report.Collection, time.Since(started).Round(time.Millisecond), report.CaughtUp)
	return nil
}
