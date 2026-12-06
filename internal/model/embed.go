package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Embedding turns text into vectors, for search by meaning (docs/adr/0064):
// each passage of a page once, and each query. It is asked of Gemini on the
// instance's key and counted against the instance's budget at the model's
// list price, with asks and chat messages. The model has no part in what is
// found beyond the numbers it returns.

const (
	// DefaultEmbeddingModel is what an instance embeds with until management
	// names another: Gemini's current embedding model, over a hundred
	// languages.
	DefaultEmbeddingModel = Gemini + "/gemini-embedding-2"
	// EmbeddingDims is how long a vector is. The search engine's field is
	// that long, so every model is asked for this many.
	EmbeddingDims = 768
	// maxEmbedBatch is how many texts one call carries, and maxEmbedText how
	// much of one text is sent: about the 8,192 tokens the model takes.
	maxEmbedBatch = 50
	maxEmbedText  = 24_000
)

// What a text is embedded for: a page's passage, to be found; or a query, to
// find with. The model is told, since the two are written differently.
const (
	EmbedPages   = "pages"
	EmbedQueries = "queries"
)

// EmbedInput is one text to embed, with its page's title when it is a
// passage.
type EmbedInput struct {
	Title string
	Text  string
}

// embeddingPrices are the list prices of the embedding models CoDNA knows,
// in dollars per million tokens; management's own prices (model.prices) come
// first.
var embeddingPrices = map[string]Price{
	Gemini + "/gemini-embedding-2":   {In: 0.20},
	Gemini + "/gemini-embedding-001": {In: 0.15},
}

// EmbedError is why texts could not be embedded: no key, no budget, or the
// provider's refusal.
type EmbedError struct{ Reason string }

func (e *EmbedError) Error() string { return e.Reason }

// CanEmbed says why the instance cannot embed with ref now, or "" when it
// can: the provider must be one CoDNA embeds with, have a key, and the
// month's budget have something left.
func (s *Service) CanEmbed(ctx context.Context, ref string) (string, error) {
	if provider(ref) != Gemini || !Valid(ref) {
		return "embedding is asked of Gemini: name a Gemini embedding model, as gemini/gemini-embedding-2", nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	if _, ok := st.Keys[Gemini]; !ok {
		return "this instance has no Gemini key; management adds one", nil
	}
	return budgetLeft(st), nil
}

// Embed turns each input into a vector of EmbeddingDims numbers, in order,
// with the model ref names. purpose is EmbedPages or EmbedQueries. What it
// cost is recorded for the day.
func (s *Service) Embed(ctx context.Context, ref, purpose string, inputs []EmbedInput) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if why, err := s.CanEmbed(ctx, ref); err != nil {
		return nil, err
	} else if why != "" {
		return nil, &EmbedError{Reason: why}
	}
	key, err := s.key(ctx, Gemini)
	if err != nil {
		return nil, &EmbedError{Reason: "this instance has no Gemini key; management adds one"}
	}
	name := strings.TrimPrefix(ref, Gemini+"/")
	out := make([][]float32, 0, len(inputs))
	for start := 0; start < len(inputs); start += maxEmbedBatch {
		batch := inputs[start:min(start+maxEmbedBatch, len(inputs))]
		vectors, tokens, err := s.embedGemini(ctx, key, name, purpose, batch)
		if err != nil {
			return nil, err
		}
		out = append(out, vectors...)
		s.embedded(ctx, ref, purpose, tokens)
	}
	return out, nil
}

// embedGemini asks Gemini for one batch. The model is told what each text is
// for in the text itself, as its guide says to: it takes no task field.
func (s *Service) embedGemini(ctx context.Context, key, name, purpose string, batch []EmbedInput) ([][]float32, int64, error) {
	type part struct {
		Text string `json:"text"`
	}
	type request struct {
		Model   string `json:"model"`
		Content struct {
			Parts []part `json:"parts"`
		} `json:"content"`
		OutputDimensionality int `json:"output_dimensionality"`
	}
	body := struct {
		Requests []request `json:"requests"`
	}{}
	var chars int64
	for _, in := range batch {
		text := in.Text
		if len(text) > maxEmbedText {
			text = strings.ToValidUTF8(text[:maxEmbedText], "")
		}
		if purpose == EmbedQueries {
			text = "task: search result | query: " + text
		} else {
			title := strings.TrimSpace(in.Title)
			if title == "" {
				title = "none"
			}
			text = "title: " + title + " | text: " + text
		}
		chars += int64(len(text))
		r := request{Model: "models/" + name, OutputDimensionality: EmbeddingDims}
		r.Content.Parts = []part{{Text: text}}
		body.Requests = append(body.Requests, r)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	url := s.bases[Gemini] + "/v1beta/models/" + name + ":batchEmbedContents"
	answer, status, err := s.post(ctx, url, raw, map[string]string{"x-goog-api-key": key})
	if err != nil {
		return nil, 0, &EmbedError{Reason: "Gemini could not be reached"}
	}
	if status < 200 || status > 299 {
		return nil, 0, &EmbedError{Reason: fmt.Sprintf("Gemini refused to embed (%d): %s", status, providerMessage(answer))}
	}
	var got struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
		UsageMetadata struct {
			PromptTokenCount int64 `json:"promptTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, 0, &EmbedError{Reason: "Gemini's answer could not be read"}
	}
	if len(got.Embeddings) != len(batch) {
		return nil, 0, &EmbedError{Reason: fmt.Sprintf("Gemini answered %d vectors for %d texts", len(got.Embeddings), len(batch))}
	}
	out := make([][]float32, len(batch))
	for i, e := range got.Embeddings {
		if len(e.Values) != EmbeddingDims {
			return nil, 0, &EmbedError{Reason: fmt.Sprintf("Gemini answered a vector of %d numbers, not %d", len(e.Values), EmbeddingDims)}
		}
		out[i] = e.Values
	}
	tokens := got.UsageMetadata.PromptTokenCount
	if tokens <= 0 {
		// The answer does not always say; a token is about four bytes of
		// English and fewer of Georgian, so this counts high, not low.
		tokens = chars/3 + 1
	}
	return out, tokens, nil
}

// providerMessage is the provider's own error message from its answer, or
// the start of the answer.
func providerMessage(answer []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(answer, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	text := strings.TrimSpace(string(answer))
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

// embedded records what one call cost, for the day. A record that cannot be
// written loses a fraction of a cent from the count, and nothing else.
func (s *Service) embedded(ctx context.Context, ref, purpose string, tokens int64) {
	price, ok := embeddingPrices[ref]
	if st, err := s.Settings(ctx); err == nil {
		if p, set := st.Prices[ref]; set {
			price, ok = p, true
		}
	}
	if !ok {
		price = embeddingPrices[DefaultEmbeddingModel]
	}
	now := s.now()
	_ = s.store.AddEmbeddingUse(context.WithoutCancel(ctx), sqlcgen.AddEmbeddingUseParams{
		Day:     pgtype.Date{Time: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), Valid: true},
		Purpose: purpose, Model: ref, Tokens: tokens, CostMicros: Cost(price, tokens, 0),
	})
}

// EmbeddingUse is what embedding cost since a day, by what it was for.
type EmbeddingUse struct {
	Purpose    string `json:"purpose"`
	Calls      int    `json:"calls"`
	Tokens     int64  `json:"tokens"`
	CostMicros int64  `json:"cost_micros"`
}

// EmbeddingUseThisMonth answers what embedding cost this month.
func (s *Service) EmbeddingUseThisMonth(ctx context.Context) ([]EmbeddingUse, error) {
	now := s.now()
	rows, err := s.store.EmbeddingUseSince(ctx, pgtype.Date{Time: time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("read what embedding cost: %w", err)
	}
	out := make([]EmbeddingUse, 0, len(rows))
	for _, r := range rows {
		out = append(out, EmbeddingUse{Purpose: r.Purpose, Calls: int(r.Calls), Tokens: r.Tokens, CostMicros: r.CostMicros})
	}
	return out, nil
}
