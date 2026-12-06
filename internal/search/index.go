package search

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/typesense/typesense-go/v3/typesense/api"
	"github.com/typesense/typesense-go/v3/typesense/api/pointer"
)

// Index upserts one document. Called from the outbox worker on every change
// that affects content OR visibility -- a share and a revoke must reindex too,
// or a revoked grant stays searchable.
func (c *Client) Index(ctx context.Context, doc IndexedDocument) error {
	return c.indexInto(ctx, c.alias, doc)
}

func (c *Client) indexInto(ctx context.Context, collection string, doc IndexedDocument) error {
	if _, err := c.ts.Collection(collection).Documents().Upsert(ctx, doc, &api.DocumentIndexParameters{}); err != nil {
		return fmt.Errorf("index %s: %w", doc.ID, err)
	}
	return nil
}

// Failure is one row that could not be indexed during a bulk import.
type Failure struct {
	ID    string
	Error string
}

// IndexBatch bulk-upserts, used by reindex. Pass the physical collection name
// returned by PrepareReindex to build into a collection that is not yet live.
//
// Typesense reports per-row outcomes in the response rather than failing the
// call, so failures have to be collected explicitly -- a bulk import that
// "succeeded" can still have dropped half its rows.
func (c *Client) IndexBatch(ctx context.Context, collection string, docs []IndexedDocument) (int, []Failure, error) {
	if collection == "" {
		collection = c.alias
	}
	if len(docs) == 0 {
		return 0, nil, nil
	}

	payload := make([]interface{}, len(docs))
	for i, d := range docs {
		payload[i] = d
	}

	results, err := c.ts.Collection(collection).Documents().Import(ctx, payload, &api.ImportDocumentsParams{
		Action:    pointer.Any(api.IndexAction("upsert")),
		ReturnId:  pointer.True(),
		BatchSize: pointer.Int(100),
	})
	if err != nil {
		return 0, nil, fmt.Errorf("bulk index: %w", err)
	}

	var (
		indexed  int
		failures []Failure
	)
	for i, r := range results {
		if r != nil && r.Success {
			indexed++
			continue
		}
		// ImportDocumentResponse carries no id, so the failure is matched back
		// to its input by position -- Typesense returns one result per row, in
		// order.
		f := Failure{ID: docs[i].ID, Error: "unknown import error"}
		if r != nil && r.Error != "" {
			f.Error = r.Error
		}
		failures = append(failures, f)
	}
	return indexed, failures, nil
}

// Remove deletes a document from the index.
//
// Tombstoned documents are removed rather than flagged. A deleted_at filter
// somebody forgets to apply is a disclosure; an absent document cannot leak.
func (c *Client) Remove(ctx context.Context, id string) error {
	if _, err := c.ts.Collection(c.alias).Document(id).Delete(ctx); err != nil {
		if isNotFound(err) {
			// Removing something never indexed is not a problem, and the
			// outbox delivers at-least-once, so this happens normally.
			return nil
		}
		return fmt.Errorf("remove %s: %w", id, err)
	}
	return nil
}

// Get reads one indexed document back. Used by tests and by `codna doctor` to
// compare the index against Postgres.
func (c *Client) Get(ctx context.Context, id string) (*IndexedDocument, error) {
	raw, err := c.ts.Collection(c.alias).Document(id).Retrieve(ctx)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return decodeDocument(raw)
}

func decodeDocument(raw map[string]interface{}) (*IndexedDocument, error) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var doc IndexedDocument
	if err := json.Unmarshal(encoded, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}
