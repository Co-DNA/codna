package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/typesense/typesense-go/v3/typesense"
	"github.com/typesense/typesense-go/v3/typesense/api"
)

// Client wraps the Typesense client with CoDNA's conventions.
type Client struct {
	ts    *typesense.Client
	alias string
}

type Config struct {
	URL    string
	APIKey string
	// Alias overrides the collection alias. Defaults to DocumentsCollection;
	// tests set it so parallel runs do not share an index.
	Alias string
}

func New(cfg Config) *Client {
	alias := cfg.Alias
	if alias == "" {
		alias = DocumentsCollection
	}
	return &Client{
		ts: typesense.NewClient(
			typesense.WithServer(cfg.URL),
			typesense.WithAPIKey(cfg.APIKey),
			typesense.WithNumRetries(3),
			typesense.WithRetryInterval(250*time.Millisecond),
			typesense.WithConnectionTimeout(10*time.Second),
		),
		alias: alias,
	}
}

// Ensure makes the index ready to use, creating the collection and alias if
// they are missing. Safe to call on every boot.
//
// `codna_documents` is always an alias, never a collection. That costs nothing
// day to day and means a reindex can build a fresh collection and repoint the
// alias atomically -- so a rebuild never leaves a window where searches return
// nothing.
func (c *Client) Ensure(ctx context.Context) error {
	if a, err := c.ts.Alias(c.alias).Retrieve(ctx); err == nil {
		return c.addMissingFields(ctx, a.CollectionName)
	} else if !isNotFound(err) {
		return fmt.Errorf("check alias: %w", err)
	}

	physical, err := c.createPhysicalCollection(ctx)
	if err != nil {
		return err
	}
	return c.promote(ctx, physical)
}

// addMissingFields adds to a live collection the fields its schema gained
// since it was made, such as check_state (docs/adr/0056), so filtering on
// one works without a rebuild. Pages indexed before it carry no value for it
// until they are next indexed; only optional fields are added, so none is
// refused for lacking one.
func (c *Client) addMissingFields(ctx context.Context, physical string) error {
	if physical == "" {
		return nil
	}
	live, err := c.ts.Collection(physical).Retrieve(ctx)
	if err != nil {
		return fmt.Errorf("read collection %s: %w", physical, err)
	}
	have := make(map[string]bool, len(live.Fields))
	for _, f := range live.Fields {
		have[f.Name] = true
	}
	var missing []api.Field
	for _, f := range CollectionSchema(physical).Fields {
		if !have[f.Name] && f.Optional != nil && *f.Optional {
			missing = append(missing, f)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if _, err := c.ts.Collection(physical).Update(ctx, &api.CollectionUpdateSchema{Fields: missing}); err != nil {
		return fmt.Errorf("add fields to collection %s: %w", physical, err)
	}
	return nil
}

// PrepareReindex creates a new empty collection to rebuild into. The alias is
// untouched, so searches keep hitting the live collection throughout.
func (c *Client) PrepareReindex(ctx context.Context) (string, error) {
	return c.createPhysicalCollection(ctx)
}

// PromoteReindex repoints the alias at a rebuilt collection and drops the one
// it replaced.
func (c *Client) PromoteReindex(ctx context.Context, physical string) error {
	previous, err := c.currentPhysical(ctx)
	if err != nil && !isNotFound(err) {
		return err
	}
	if err := c.promote(ctx, physical); err != nil {
		return err
	}
	if previous != "" && previous != physical {
		if _, err := c.ts.Collection(previous).Delete(ctx); err != nil && !isNotFound(err) {
			// The swap succeeded; a leftover collection costs disk, not
			// correctness, so this is reported rather than fatal.
			return fmt.Errorf("alias promoted but old collection %s not removed: %w", previous, err)
		}
	}
	return nil
}

// createPhysicalCollection makes a new backing collection.
//
// Named from c.alias rather than the package constant, so an instance
// configured with a different alias does not create -- or collide with --
// collections belonging to another. Nanosecond precision because Ensure and
// PrepareReindex can easily run within the same second.
func (c *Client) createPhysicalCollection(ctx context.Context) (string, error) {
	name := fmt.Sprintf("%s_%d", c.alias, time.Now().UTC().UnixNano())
	if _, err := c.ts.Collections().Create(ctx, CollectionSchema(name)); err != nil {
		return "", fmt.Errorf("create collection %s: %w", name, err)
	}
	return name, nil
}

func (c *Client) promote(ctx context.Context, physical string) error {
	_, err := c.ts.Aliases().Upsert(ctx, c.alias, &api.CollectionAliasSchema{CollectionName: physical})
	if err != nil {
		return fmt.Errorf("point alias at %s: %w", physical, err)
	}
	return nil
}

func (c *Client) currentPhysical(ctx context.Context) (string, error) {
	a, err := c.ts.Alias(c.alias).Retrieve(ctx)
	if err != nil {
		return "", err
	}
	if a == nil {
		return "", nil
	}
	return a.CollectionName, nil
}

// Drop removes the alias and the collection behind it. Used by tests and by
// `codna reindex --from-scratch`.
func (c *Client) Drop(ctx context.Context) error {
	physical, err := c.currentPhysical(ctx)
	if err != nil && !isNotFound(err) {
		return err
	}
	if _, err := c.ts.Alias(c.alias).Delete(ctx); err != nil && !isNotFound(err) {
		return err
	}
	if physical != "" {
		if _, err := c.ts.Collection(physical).Delete(ctx); err != nil && !isNotFound(err) {
			return err
		}
	}
	return nil
}

// isNotFound reports a 404 from Typesense. The client returns errors as
// formatted strings for some paths, so the status code is checked first and
// the message only as a fallback.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *typesense.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status == http.StatusNotFound
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "404")
}
