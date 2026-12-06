package search

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/typesense/typesense-go/v3/typesense/api"
	"github.com/typesense/typesense-go/v3/typesense/api/pointer"
)

// The passages of pages, each with its vector, for search by meaning
// (docs/adr/0064). They live in a collection of their own beside the pages:
// derived like the rest of the index, and never truth. Each passage carries
// who can read its page, kept in step by the same events that keep the page's
// entry, and a search over them is filtered by it, as a search over pages is.

// VectorDims is how long a passage's vector is.
const VectorDims = 768

// passagesCollection is the collection passages live in, named from the
// pages' alias so two instances, or two test runs, never share one.
func (c *Client) passagesCollection() string { return c.alias + "_passages" }

func passagesSchema(name string) *api.CollectionSchema {
	return &api.CollectionSchema{
		Name: name,
		Fields: []api.Field{
			{Name: "document_id", Type: "string", Facet: pointer.True()},
			{Name: "passage", Type: "int32"},
			// The text is kept to show what matched, and never searched by
			// its words: the pages' collection does that.
			{Name: "content", Type: "string", Index: pointer.False(), Optional: pointer.True()},
			{Name: "space", Type: "string", Facet: pointer.True()},
			{Name: "status", Type: "string", Facet: pointer.True()},
			{Name: "acl_read", Type: "string[]"},
			{Name: "embedding", Type: "float[]", NumDim: pointer.Int(VectorDims)},
		},
	}
}

// EnsurePassages makes the passages' collection if it is missing. Safe to
// call each time passages are about to be written.
func (c *Client) EnsurePassages(ctx context.Context) error {
	name := c.passagesCollection()
	if _, err := c.ts.Collection(name).Retrieve(ctx); err == nil {
		return nil
	} else if !isNotFound(err) {
		return fmt.Errorf("check the passages' collection: %w", err)
	}
	if _, err := c.ts.Collections().Create(ctx, passagesSchema(name)); err != nil && !isConflict(err) {
		return fmt.Errorf("create the passages' collection: %w", err)
	}
	return nil
}

// DropPassages removes the passages' collection: tests, and an instance
// whose vectors are to be made again from nothing.
func (c *Client) DropPassages(ctx context.Context) error {
	if _, err := c.ts.Collection(c.passagesCollection()).Delete(ctx); err != nil && !isNotFound(err) {
		return fmt.Errorf("drop the passages' collection: %w", err)
	}
	return nil
}

func isConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "already exists")
}

// passage is one passage as it is kept.
type passage struct {
	ID         string    `json:"id"`
	DocumentID string    `json:"document_id"`
	Passage    int32     `json:"passage"`
	Content    string    `json:"content"`
	Space      string    `json:"space"`
	Status     string    `json:"status"`
	AclRead    []string  `json:"acl_read"`
	Embedding  []float32 `json:"embedding"`
}

// ReplacePassages puts a page's passages in place of whatever it had: texts
// and vectors pair up, in the page's order. The page is given as its index
// entry, which carries who can read it.
func (c *Client) ReplacePassages(ctx context.Context, doc IndexedDocument, texts []string, vectors [][]float32) error {
	if len(texts) != len(vectors) {
		return fmt.Errorf("%d passages and %d vectors for %s", len(texts), len(vectors), doc.ID)
	}
	if err := c.RemovePassages(ctx, doc.ID); err != nil {
		return err
	}
	if len(texts) == 0 {
		return nil
	}
	rows := make([]interface{}, len(texts))
	for i, text := range texts {
		rows[i] = passage{
			ID: doc.ID + "_" + strconv.Itoa(i), DocumentID: doc.ID, Passage: int32(i), Content: text,
			Space: doc.Space, Status: doc.Status, AclRead: doc.AclRead, Embedding: vectors[i],
		}
	}
	results, err := c.ts.Collection(c.passagesCollection()).Documents().Import(ctx, rows, &api.ImportDocumentsParams{
		Action:    pointer.Any(api.IndexAction("upsert")),
		BatchSize: pointer.Int(100),
	})
	if err != nil {
		return fmt.Errorf("keep the passages of %s: %w", doc.ID, err)
	}
	for _, r := range results {
		if r != nil && !r.Success {
			return fmt.Errorf("keep the passages of %s: %s", doc.ID, r.Error)
		}
	}
	return nil
}

// SyncPassages brings a page's passages in step with its index entry where
// that changed without its text: who can read it, its space, its status. It
// is called with every reindex of the page, so a share revoked reaches the
// passages when it reaches the page. An instance with no passages has
// nothing to bring in step.
func (c *Client) SyncPassages(ctx context.Context, doc IndexedDocument) error {
	acl := doc.AclRead
	if acl == nil {
		acl = []string{}
	}
	_, err := c.ts.Collection(c.passagesCollection()).Documents().Update(ctx,
		map[string]interface{}{"acl_read": acl, "space": doc.Space, "status": doc.Status},
		&api.UpdateDocumentsParams{FilterBy: pointer.String("document_id:=" + safeBareValue(doc.ID))})
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("bring the passages of %s in step: %w", doc.ID, err)
	}
	return nil
}

// RemovePassages takes a page's passages out: the page was deleted, or its
// text is about to be embedded again.
func (c *Client) RemovePassages(ctx context.Context, id string) error {
	_, err := c.ts.Collection(c.passagesCollection()).Documents().Delete(ctx, &api.DeleteDocumentsParams{
		FilterBy: pointer.String("document_id:=" + safeBareValue(id)),
	})
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("remove the passages of %s: %w", id, err)
	}
	return nil
}

// Near is a page one of whose passages is close to a query's vector.
type Near struct {
	DocumentID string
	// Passage is the text of the closest passage, and Distance how far it
	// is: 0 the same, 1 unrelated.
	Passage  string
	Distance float32
}

// Nearest finds the pages whose passages are closest to vector, among those
// v can read, the closest first, one passage a page. Only a query's spaces
// and status narrow it here; the rest of a query's filters are applied when
// the pages themselves are fetched. within is the distance past which a
// passage is not close enough to count.
func (c *Client) Nearest(ctx context.Context, v Viewer, q Query, vector []float32, k int, within float32) ([]Near, error) {
	var vec strings.Builder
	for i, f := range vector {
		if i > 0 {
			vec.WriteByte(',')
		}
		vec.WriteString(strconv.FormatFloat(float64(f), 'g', 7, 32))
	}
	filter := BuildFilter(v, Query{Status: q.Status, Spaces: q.Spaces})
	// A vector is too long for a query string: a multi-search carries it in
	// the body.
	res, err := c.ts.MultiSearch.Perform(ctx, &api.MultiSearchParams{}, api.MultiSearchSearchesParameter{
		Searches: []api.MultiSearchCollectionParameters{{
			Collection:    pointer.String(c.passagesCollection()),
			Q:             pointer.String("*"),
			FilterBy:      pointer.String(filter),
			VectorQuery:   pointer.String(fmt.Sprintf("embedding:([%s], k:%d, distance_threshold:%g)", vec.String(), k*4, within)),
			GroupBy:       pointer.String("document_id"),
			GroupLimit:    pointer.Int(1),
			PerPage:       pointer.Int(k),
			ExcludeFields: pointer.String("embedding,acl_read"),
		}},
	})
	if err != nil {
		return nil, fmt.Errorf("search the passages: %w", err)
	}
	if res == nil || len(res.Results) == 0 {
		return nil, nil
	}
	item := res.Results[0]
	if item.Error != nil && *item.Error != "" {
		if item.Code != nil && *item.Code == 404 {
			return nil, nil // no passages yet
		}
		return nil, fmt.Errorf("search the passages: %s", *item.Error)
	}
	if item.GroupedHits == nil {
		return nil, nil
	}
	out := make([]Near, 0, len(*item.GroupedHits))
	for _, g := range *item.GroupedHits {
		if len(g.Hits) == 0 || g.Hits[0].Document == nil {
			continue
		}
		doc := *g.Hits[0].Document
		id, _ := doc["document_id"].(string)
		text, _ := doc["content"].(string)
		near := Near{DocumentID: id, Passage: text}
		if d := g.Hits[0].VectorDistance; d != nil {
			near.Distance = *d
		}
		if id != "" {
			out = append(out, near)
		}
	}
	return out, nil
}

// ByIDs fetches the index entries of the pages named, among those v can read
// and q's filters let through, in no particular order.
func (c *Client) ByIDs(ctx context.Context, v Viewer, q Query, ids []string) ([]IndexedDocument, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	safe := make([]string, 0, len(ids))
	for _, id := range ids {
		safe = append(safe, safeBareValue(id))
	}
	only := Query{Status: q.Status, Spaces: q.Spaces, Tags: q.Tags, Path: q.Path, Paths: q.Paths, Creator: q.Creator, Check: q.Check}
	filter := BuildFilter(v, only) + " && id:=[" + strings.Join(safe, ",") + "]"
	raw, err := c.ts.Collection(c.alias).Documents().Search(ctx, &api.SearchCollectionParams{
		Q:             pointer.String("*"),
		FilterBy:      pointer.String(filter),
		PerPage:       pointer.Int(len(ids)),
		ExcludeFields: pointer.String("acl_read,acl_write,content"),
	})
	if err != nil {
		return nil, fmt.Errorf("fetch pages found by meaning: %w", err)
	}
	res, err := toResult(raw)
	if err != nil {
		return nil, err
	}
	out := make([]IndexedDocument, 0, len(res.Hits))
	for _, h := range res.Hits {
		out = append(out, h.Document)
	}
	return out, nil
}
