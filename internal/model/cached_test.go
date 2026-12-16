package model

import (
	"context"
	"testing"
	"time"
)

// What a provider read from its cache counts at the price's cached figure;
// without one, at a tenth of the input price for Anthropic and at the full
// price for the others, whose discounts differ by model.
func TestCachedRate(t *testing.T) {
	for _, c := range []struct {
		prov  string
		price Price
		want  float64
	}{
		{Anthropic, Price{In: 2, Out: 10}, 0.2},
		{Anthropic, Price{In: 2, Out: 10, Cached: 0.5}, 0.5},
		{Gemini, listPrices["gemini/gemini-3.8-flash"], 0.075},
		{Gemini, Price{In: 4, Out: 20}, 4},
		{OpenAI, Price{In: 2, Out: 10}, 2},
		{OpenAI, Price{In: 2, Out: 10, Cached: 0.1}, 0.1},
	} {
		if got := c.price.CachedRate(c.prov); got != c.want {
			t.Errorf("%s %+v: cached at %v, want %v", c.prov, c.price, got, c.want)
		}
	}
}

// Gemini's prompt count takes in what it read from its cache: those tokens
// cost the cached price, the rest the input price.
func TestGeminiCachedTokensCostTheCachedPrice(t *testing.T) {
	f := &sse{events: []string{
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Done."}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10000,"cachedContentTokenCount":8000,"candidatesTokenCount":80,"thoughtsTokenCount":20}}`,
	}}
	srv := f.serve(t)
	got, err := service(Gemini, srv.URL).converse(context.Background(), "g-key",
		Turn{Model: "gemini/gemini-3.8-flash", Frame: "the frame", Messages: conversation},
		listPrices["gemini/gemini-3.8-flash"], func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	// 2000×0.75 + 8000×0.075 + 100×3.75 micros, against 7875 at full price.
	if got.In != 10000 || got.Out != 100 || got.CostMicros != 1500+600+375 {
		t.Errorf("counted in %d out %d cost %d", got.In, got.Out, got.CostMicros)
	}
}

// OpenAI's prompt count takes in what it read from and wrote to its cache:
// read tokens cost the cached figure, written ones a quarter more than the
// input price.
func TestOpenAICachedTokensCostTheCachedPrice(t *testing.T) {
	f := &sse{events: []string{
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],"usage":null}`,
		`data: {"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800,"cache_write_tokens":100}}}`,
		`data: [DONE]`,
	}}
	srv := f.serve(t)
	got, err := service(OpenAI, srv.URL).converse(context.Background(), "o-key",
		Turn{Model: "openai/gpt-6.2-sol", Frame: "the frame", Messages: conversation},
		Price{In: 2, Out: 10, Cached: 0.1}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	// 100×2 + 800×0.1 + 100×2.5 + 50×10 micros.
	if got.In != 1000 || got.Out != 50 || got.CostMicros != 200+80+250+500 {
		t.Errorf("counted in %d out %d cost %d", got.In, got.Out, got.CostMicros)
	}
}

// An ask reads the same counts: Gemini's and OpenAI's cached tokens, and
// Anthropic's, which its input count leaves out.
func TestAnAskCountsCachedTokens(t *testing.T) {
	for _, c := range []struct {
		prov, ref, body string
		price           Price
		in, cached, w   int64
		cost            int64
	}{
		{Gemini, "gemini/gemini-3.8-flash",
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"# Report\n"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10000,"cachedContentTokenCount":8000,"candidatesTokenCount":100}}`,
			listPrices["gemini/gemini-3.8-flash"], 10000, 8000, 0, 1500 + 600 + 375},
		{OpenAI, "openai/gpt-6.2-sol",
			`{"choices":[{"message":{"role":"assistant","content":"# Report\n"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800,"cache_write_tokens":100}}}`,
			Price{In: 2, Out: 10, Cached: 0.1}, 1000, 800, 100, 200 + 80 + 250 + 500},
		{Anthropic, "anthropic/claude-sonnet-5-5",
			`{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"# Report\n"}],"stop_reason":"end_turn","usage":{"input_tokens":100,"cache_creation_input_tokens":1000,"cache_read_input_tokens":2000,"output_tokens":50}}`,
			listPrices["anthropic/claude-sonnet-5-5"], 3100, 2000, 1000, 200 + 2500 + 400 + 500},
	} {
		t.Run(c.prov, func(t *testing.T) {
			f := &fake{status: 200, body: c.body}
			srv := f.serve(t)
			got, err := service(c.prov, srv.URL).call(context.Background(), c.ref, "key", "the frame", "the material")
			if err != nil {
				t.Fatal(err)
			}
			if got.In != c.in || got.Cached != c.cached || got.Written != c.w {
				t.Errorf("answer = %+v", got)
			}
			if cost := got.cost(c.ref, c.price); cost != c.cost {
				t.Errorf("cost %d, want %d", cost, c.cost)
			}
		})
	}
}

// Gemini 3.8 Flash counts at Google's introductory rates until the end of
// 2026 and at twice them from midnight UTC on 1 January 2027; a model with
// no later price keeps its own.
func TestAListPriceChangesWhenAnnounced(t *testing.T) {
	const flash = "gemini/gemini-3.8-flash"
	newYear := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		at   time.Time
		want Price
	}{
		{time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), Price{In: 0.75, Out: 3.75, Cached: 0.075}},
		{newYear.Add(-time.Second), Price{In: 0.75, Out: 3.75, Cached: 0.075}},
		{newYear, Price{In: 1.50, Out: 7.50, Cached: 0.15}},
		{newYear.In(time.FixedZone("Tbilisi", 4*3600)).Add(time.Hour), Price{In: 1.50, Out: 7.50, Cached: 0.15}},
		{time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC), Price{In: 1.50, Out: 7.50, Cached: 0.15}},
	} {
		if got, ok := listPrice(flash, c.at); !ok || got != c.want {
			t.Errorf("at %s: %+v, want %+v", c.at, got, c.want)
		}
	}
	if got, ok := listPrice("anthropic/claude-sonnet-5-5", newYear); !ok || got != (Price{In: 2, Out: 10}) {
		t.Errorf("sonnet after the new year: %+v", got)
	}
	if _, ok := listPrice("openai/gpt-5.2", newYear); ok {
		t.Error("a model with no list price got one")
	}
	for m, later := range laterPrices {
		for i := 1; i < len(later); i++ {
			if !later[i-1].From.Before(later[i].From) {
				t.Errorf("%s: later prices are out of order", m)
			}
		}
	}
}
