package indexer

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// RebuildOptions are the hooks a rebuild offers its caller.
type RebuildOptions struct {
	// Progress is told the running total after each batch.
	Progress func(indexed int)
	// AfterCopy runs once every document is copied, before the rebuilt
	// collection takes over. Tests change documents here, as a live instance
	// would while a rebuild runs.
	AfterCopy func()
}

// RebuildReport says what a rebuild did.
type RebuildReport struct {
	Collection string
	Indexed    int
	CaughtUp   int
	Failures   []search.Failure
}

// Rebuild writes every live document into a fresh collection, swaps it in by
// moving the alias, and then catches up on whatever changed while it ran.
//
// Search keeps answering from the old collection throughout, so there is never
// a window where the knowledge base looks empty. But the outbox worker keeps
// indexing through the alias too, into the old collection, and a share
// revoked or a document deleted after its page was copied would come back with
// the swap. So once the new collection is live, every document an event has
// touched since the rebuild began -- or still waits to touch, dead letters
// included -- is rewritten from Postgres. Writing is idempotent, so a document
// the worker also rewrites ends up the same.
//
// If any document fails to copy, the alias is left alone: a partial index is
// worse than a stale one, because it looks complete.
func (i *Indexer) Rebuild(ctx context.Context, opts RebuildOptions) (RebuildReport, error) {
	var report RebuildReport

	// The database's clock, not this machine's: it is the one that stamps
	// processed_at on the events compared against it.
	var began time.Time
	if err := i.store.Pool().QueryRow(ctx, "SELECT now()").Scan(&began); err != nil {
		return report, fmt.Errorf("read the database clock: %w", err)
	}

	collection, err := i.search.PrepareReindex(ctx)
	if err != nil {
		return report, fmt.Errorf("create rebuild collection: %w", err)
	}
	report.Collection = collection

	const batchSize = 200
	var after uuid.UUID
	for {
		rows, err := i.store.DocumentsForIndex(ctx, sqlcgen.DocumentsForIndexParams{
			After: after, RowLimit: batchSize,
		})
		if err != nil {
			return report, fmt.Errorf("read documents: %w", err)
		}
		if len(rows) == 0 {
			break
		}

		batch := make([]search.IndexedDocument, 0, len(rows))
		for _, row := range rows {
			doc, err := i.build(ctx, row)
			if err != nil {
				return report, fmt.Errorf("prepare %s: %w", row.ID, err)
			}
			batch = append(batch, doc)
			after = row.ID
		}

		indexed, failed, err := i.search.IndexBatch(ctx, collection, batch)
		if err != nil {
			return report, fmt.Errorf("index batch: %w", err)
		}
		report.Indexed += indexed
		report.Failures = append(report.Failures, failed...)
		if opts.Progress != nil {
			opts.Progress(report.Indexed)
		}
	}

	if len(report.Failures) > 0 {
		return report, fmt.Errorf("%d documents failed to index; the live index was left untouched", len(report.Failures))
	}
	if opts.AfterCopy != nil {
		opts.AfterCopy()
	}

	if err := i.search.PromoteReindex(ctx, collection); err != nil {
		return report, fmt.Errorf("promote rebuilt index: %w", err)
	}

	touched, err := i.store.DocumentsTouchedSince(ctx, &began)
	if err != nil {
		return report, fmt.Errorf("find documents changed during the rebuild: %w", err)
	}
	for _, id := range touched {
		if id == nil {
			continue
		}
		if err := i.Reindex(ctx, *id); err != nil {
			return report, fmt.Errorf("catch up %s: %w", *id, err)
		}
		report.CaughtUp++
	}
	return report, nil
}
