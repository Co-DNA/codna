// Package meaning keeps search by meaning (docs/adr/0064): management's
// switch, the worker that embeds pages in the background, and the vector of
// each query a search asks for.
//
// It is off until management switches it on, because switched on it sends
// every page's text to the embedding model's provider. The vectors are made
// by the model service, on the instance's key and against its budget; the
// passages and their vectors are kept by the search client, in the search
// engine, which is derived and never truth.
package meaning

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The settings management keeps, as search.* in settings.
const (
	// settingOn is "on" when management switched search by meaning on.
	settingOn = "search.meaning"
	// settingModel is the embedding model, when management named one.
	settingModel = "search.meaning_model"
	// settingWithin is the distance within which a passage counts as close
	// to a query, when management set one.
	settingWithin = "search.meaning_within"
)

const (
	// DefaultWithin is how close a passage must be to a query to count: a
	// cosine distance, 0 the same and 1 unrelated. The nearest passage to
	// any query is not always about it; past this, it is left out.
	DefaultWithin = 0.45
	// embedBatch is how many pages one pass embeds before it looks again.
	embedBatch = 10
	// queryMemory is how long a query's vector is remembered, and
	// queriesRemembered how many: the same search asked again, or paged
	// through, costs nothing more.
	queryMemory       = 10 * time.Minute
	queriesRemembered = 500
	// settingsMemory is how long the settings are remembered between
	// searches.
	settingsMemory = 15 * time.Second
)

// Settings are management's: whether search by meaning is on, the model that
// embeds, and how close counts.
type Settings struct {
	On     bool    `json:"on"`
	Model  string  `json:"model"`
	Within float64 `json:"within"`
}

// Status is search by meaning as management sees it: its settings, how far
// embedding has got, and what it cost this month.
type Status struct {
	Settings
	// Pages is how many pages there are, Embedded how many are embedded as
	// they read now, and Failed how many could not be.
	Pages    int `json:"pages"`
	Embedded int `json:"embedded"`
	Failed   int `json:"failed"`
	// LastError is why the last page that failed did.
	LastError string `json:"last_error,omitempty"`
	// Cannot is why nothing can be embedded now, such as no Gemini key or
	// the month's budget spent; empty when it can.
	Cannot string               `json:"cannot,omitempty"`
	Uses   []model.EmbeddingUse `json:"uses"`
}

type remembered struct {
	vector []float32
	at     time.Time
}

// Service keeps search by meaning.
type Service struct {
	store   *store.Store
	models  *model.Service
	search  *search.Client
	indexer *indexer.Indexer
	log     *slog.Logger
	now     func() time.Time

	mu       sync.Mutex
	queries  map[string]remembered
	settings Settings
	readAt   time.Time
}

func New(st *store.Store, models *model.Service, sc *search.Client, ix *indexer.Indexer, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store: st, models: models, search: sc, indexer: ix, log: log,
		now: func() time.Time { return time.Now().UTC() }, queries: map[string]remembered{},
	}
}

func (s *Service) readSettings(ctx context.Context) (Settings, error) {
	out := Settings{Model: model.DefaultEmbeddingModel, Within: DefaultWithin}
	rows, err := s.store.SettingsWithPrefix(ctx, "search.meaning")
	if err != nil {
		return out, fmt.Errorf("read the settings of search by meaning: %w", err)
	}
	for _, r := range rows {
		switch r.Key {
		case settingOn:
			out.On = r.Value == "on"
		case settingModel:
			if r.Value != "" {
				out.Model = r.Value
			}
		case settingWithin:
			if w, err := strconv.ParseFloat(r.Value, 64); err == nil && w > 0 && w <= 1 {
				out.Within = w
			}
		}
	}
	return out, nil
}

// current is the settings, remembered for a moment: every search asks.
func (s *Service) current(ctx context.Context) (Settings, error) {
	s.mu.Lock()
	if !s.readAt.IsZero() && s.now().Sub(s.readAt) < settingsMemory {
		set := s.settings
		s.mu.Unlock()
		return set, nil
	}
	s.mu.Unlock()
	set, err := s.readSettings(ctx)
	if err != nil {
		return set, err
	}
	s.mu.Lock()
	s.settings, s.readAt = set, s.now()
	s.mu.Unlock()
	return set, nil
}

// Set changes management's settings: nil leaves one as it is; an empty model
// goes back to the default. Switching it on is refused when nothing could be
// embedded, with the reason. Audited.
func (s *Service) Set(ctx context.Context, actor domain.Actor, on *bool, ref *string, within *float64) (Status, error) {
	if !actor.IsManagement() {
		return Status{}, domain.Denied("set search by meaning", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	now, err := s.readSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	next := now
	if ref != nil {
		next.Model = strings.TrimSpace(*ref)
		if next.Model == "" {
			next.Model = model.DefaultEmbeddingModel
		}
	}
	if within != nil {
		if *within <= 0 || *within > 1 {
			return Status{}, domain.Invalid("within is a distance above 0 and at most 1: the smaller, the closer a passage must be")
		}
		next.Within = *within
	}
	if on != nil {
		next.On = *on
	}
	if next.On && (on != nil || ref != nil) {
		why, err := s.models.CanEmbed(ctx, next.Model)
		if err != nil {
			return Status{}, err
		}
		if why != "" {
			return Status{}, domain.Invalid("search by meaning cannot be switched on: %s", why)
		}
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		details := map[string]any{}
		if on != nil {
			v := "off"
			if *on {
				v = "on"
			}
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingOn, Value: v}); err != nil {
				return err
			}
			details["on"] = *on
		}
		if ref != nil {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingModel, Value: next.Model}); err != nil {
				return err
			}
			details["model"] = next.Model
		}
		if within != nil {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingWithin, Value: strconv.FormatFloat(next.Within, 'g', 4, 64)}); err != nil {
				return err
			}
			details["within"] = next.Within
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "search.meaning", Details: details})
	})
	if err != nil {
		return Status{}, fmt.Errorf("set search by meaning: %w", err)
	}
	s.mu.Lock()
	s.readAt = time.Time{}
	s.queries = map[string]remembered{} // another model's vectors are not this one's
	s.mu.Unlock()
	return s.Status(ctx)
}

// Status answers search by meaning as management sees it.
func (s *Service) Status(ctx context.Context) (Status, error) {
	set, err := s.readSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	out := Status{Settings: set, Uses: []model.EmbeddingUse{}}
	p, err := s.store.EmbeddingProgress(ctx, set.Model)
	if err != nil {
		return Status{}, fmt.Errorf("read how far embedding has got: %w", err)
	}
	out.Pages, out.Embedded, out.Failed, out.LastError = int(p.Pages), int(p.Embedded), int(p.Failed), p.LastError
	if out.Cannot, err = s.models.CanEmbed(ctx, set.Model); err != nil {
		return Status{}, err
	}
	if out.Uses, err = s.models.EmbeddingUseThisMonth(ctx); err != nil {
		return Status{}, err
	}
	return out, nil
}

// QueryVector is the vector of a query, where search by meaning is on. It
// says no, and the search goes by words, when it is off or the query could
// not be embedded now.
func (s *Service) QueryVector(ctx context.Context, text string) ([]float32, float32, bool) {
	set, err := s.current(ctx)
	if err != nil || !set.On {
		return nil, 0, false
	}
	key := set.Model + "\x00" + strings.ToLower(strings.Join(strings.Fields(text), " "))
	s.mu.Lock()
	if r, ok := s.queries[key]; ok && s.now().Sub(r.at) < queryMemory {
		s.mu.Unlock()
		return r.vector, float32(set.Within), true
	}
	s.mu.Unlock()

	vectors, err := s.models.Embed(ctx, set.Model, model.EmbedQueries, []model.EmbedInput{{Text: text}})
	if err != nil || len(vectors) != 1 {
		var refused *model.EmbedError
		if !errors.As(err, &refused) {
			s.log.Warn("a query could not be embedded; searching by words", "error", err)
		}
		return nil, 0, false
	}
	s.mu.Lock()
	if len(s.queries) >= queriesRemembered {
		s.queries = map[string]remembered{}
	}
	s.queries[key] = remembered{vector: vectors[0], at: s.now()}
	s.mu.Unlock()
	return vectors[0], float32(set.Within), true
}

// Run embeds pages in the background while search by meaning is on, looking
// every every for pages whose text changed. Safe on every replica: a page
// embedded twice costs twice and is otherwise the same.
func (s *Service) Run(ctx context.Context, every time.Duration) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		// Pass after pass while there is work, so a first run goes through
		// everything there is without waiting between batches.
		for ctx.Err() == nil {
			n, err := s.EmbedDue(ctx)
			if err != nil {
				s.log.Error("embedding pages", "error", err)
				break
			}
			if n == 0 {
				break
			}
			s.log.Info("embedded pages", "pages", n)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// EmbedDue embeds one batch of the pages whose text is not embedded as it
// reads now, and says how many it embedded. It does nothing while search by
// meaning is off, or while nothing can be embedded.
func (s *Service) EmbedDue(ctx context.Context) (int, error) {
	set, err := s.readSettings(ctx)
	if err != nil || !set.On {
		return 0, err
	}
	if why, err := s.models.CanEmbed(ctx, set.Model); err != nil || why != "" {
		return 0, err
	}
	ids, err := s.store.DocumentsToEmbed(ctx, sqlcgen.DocumentsToEmbedParams{Model: set.Model, RowLimit: embedBatch})
	if err != nil {
		return 0, fmt.Errorf("read which pages wait to be embedded: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := s.search.EnsurePassages(ctx); err != nil {
		return 0, err
	}
	done := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		ok, err := s.embed(ctx, set.Model, id)
		if err != nil {
			var refused *model.EmbedError
			if errors.As(err, &refused) {
				// No key, no budget, or the provider's refusal: the pages
				// after this one would meet the same. The page keeps why.
				s.failed(ctx, set.Model, id, refused.Reason)
				s.log.Warn("embedding stopped", "reason", refused.Reason)
				break
			}
			s.failed(ctx, set.Model, id, err.Error())
			s.log.Warn("a page could not be embedded", "page", id, "error", err)
			continue
		}
		if ok {
			done++
		}
	}
	return done, nil
}

// embed cuts one page into passages, embeds them and keeps them, and says
// whether there was a page to embed.
func (s *Service) embed(ctx context.Context, ref string, id uuid.UUID) (bool, error) {
	row, err := s.store.GetDocument(ctx, id)
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the page: %w", err)
	}
	if row.DeletedAt != nil {
		return false, s.search.RemovePassages(ctx, id.String())
	}
	doc, err := s.indexer.Build(ctx, row)
	if err != nil {
		return false, err
	}
	texts := search.Passages(row.Content)
	inputs := make([]model.EmbedInput, len(texts))
	for i, t := range texts {
		inputs[i] = model.EmbedInput{Title: row.Title, Text: t}
	}
	vectors, err := s.models.Embed(ctx, ref, model.EmbedPages, inputs)
	if err != nil {
		return false, err
	}
	if err := s.search.ReplacePassages(ctx, doc, texts, vectors); err != nil {
		return false, err
	}
	if err := s.store.SetDocumentEmbedding(ctx, sqlcgen.SetDocumentEmbeddingParams{
		DocumentID: id, ContentHash: row.ContentHash, Title: row.Title, Model: ref, Passages: int32(len(texts)),
	}); err != nil {
		return false, fmt.Errorf("record the page as embedded: %w", err)
	}
	return true, nil
}

// failed records why a page could not be embedded; it is tried again in an
// hour.
func (s *Service) failed(ctx context.Context, ref string, id uuid.UUID, why string) {
	if len(why) > 500 {
		why = why[:500]
	}
	row, err := s.store.GetDocument(ctx, id)
	if err != nil {
		return
	}
	if err := s.store.SetDocumentEmbedding(context.WithoutCancel(ctx), sqlcgen.SetDocumentEmbeddingParams{
		DocumentID: id, ContentHash: row.ContentHash, Title: row.Title, Model: ref, Error: &why,
	}); err != nil {
		s.log.Warn("could not record why a page was not embedded", "page", id, "error", err)
	}
}
