package model

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// vectorJSON is a vector of n numbers as Gemini answers one.
func vectorJSON(n int, first float32) string {
	values := make([]float32, n)
	values[0] = first
	raw, _ := json.Marshal(values)
	return `{"values":` + string(raw) + `}`
}

// Gemini is asked for one vector a text, told in the text what each is for,
// and for vectors as long as the search engine keeps.
func TestGeminiEmbedsPassagesAndQueries(t *testing.T) {
	f := &fake{status: 200, body: `{"embeddings":[` + vectorJSON(EmbeddingDims, 0.5) + `,` + vectorJSON(EmbeddingDims, 0.25) + `],"usageMetadata":{"promptTokenCount":42}}`}
	s := service(Gemini, f.serve(t).URL)

	vectors, tokens, err := s.embedGemini(context.Background(), "g-key", "gemini-embedding-2", EmbedPages, []EmbedInput{
		{Title: "Refunds", Text: "Policy\n\nIn full within 30 days."},
		{Text: "No title here."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 2 || len(vectors[0]) != EmbeddingDims || vectors[0][0] != 0.5 || vectors[1][0] != 0.25 || tokens != 42 {
		t.Errorf("%d vectors, first %v…, %d tokens", len(vectors), vectors[0][:2], tokens)
	}
	if f.path != "/v1beta/models/gemini-embedding-2:batchEmbedContents" || f.header != "g-key" {
		t.Errorf("asked %s with key %q", f.path, f.header)
	}
	requests, _ := f.got["requests"].([]any)
	if len(requests) != 2 {
		t.Fatalf("sent %d requests: %v", len(requests), f.got)
	}
	sent := func(i int) (string, string, float64) {
		r := requests[i].(map[string]any)
		parts := r["content"].(map[string]any)["parts"].([]any)
		dims, _ := r["output_dimensionality"].(float64)
		return r["model"].(string), parts[0].(map[string]any)["text"].(string), dims
	}
	if name, text, dims := sent(0); name != "models/gemini-embedding-2" || text != "title: Refunds | text: Policy\n\nIn full within 30 days." || int(dims) != EmbeddingDims {
		t.Errorf("a passage was sent as %q, %q, %v dims", name, text, dims)
	}
	if _, text, _ := sent(1); text != "title: none | text: No title here." {
		t.Errorf("a passage with no title was sent as %q", text)
	}

	// A query says it is one.
	f.body = `{"embeddings":[` + vectorJSON(EmbeddingDims, 1) + `]}`
	_, tokens, err = s.embedGemini(context.Background(), "g-key", "gemini-embedding-2", EmbedQueries, []EmbedInput{{Text: "refunds for annual plans"}})
	if err != nil {
		t.Fatal(err)
	}
	requests, _ = f.got["requests"].([]any)
	if _, text, _ := sent(0); text != "task: search result | query: refunds for annual plans" {
		t.Errorf("a query was sent as %q", text)
	}
	// With no count in the answer, one is estimated, and never as nothing.
	if tokens <= 0 {
		t.Errorf("an answer with no token count was counted as %d tokens", tokens)
	}
}

// What Gemini refuses, or answers wrongly, is an error that says why, and no
// vectors.
func TestGeminiEmbeddingFailuresSayWhy(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"a refusal":        {429, `{"error":{"message":"quota exceeded"}}`, "quota exceeded"},
		"too few vectors":  {200, `{"embeddings":[]}`, "0 vectors for 1 texts"},
		"a short vector":   {200, `{"embeddings":[` + vectorJSON(3, 1) + `]}`, "3 numbers"},
		"not JSON":         {200, `<html>`, "could not be read"},
		"a server failure": {503, `unavailable`, "unavailable"},
	} {
		f := &fake{status: c.status, body: c.body}
		s := service(Gemini, f.serve(t).URL)
		vectors, _, err := s.embedGemini(context.Background(), "g-key", "gemini-embedding-2", EmbedPages, []EmbedInput{{Text: "x"}})
		var refused *EmbedError
		if vectors != nil || !errors.As(err, &refused) || !strings.Contains(refused.Reason, c.want) {
			t.Errorf("%s: vectors %v, error %v, want one saying %q", name, vectors != nil, err, c.want)
		}
	}
}
