package main

import (
	"testing"

	"github.com/Co-DNA/codna/internal/model"
)

// --price takes a model's input and output prices, and what a token read
// from the provider's cache costs after a third slash.
func TestParsePrice(t *testing.T) {
	for in, want := range map[string]model.Price{
		"openai/gpt-5.2=1.25/10":         {In: 1.25, Out: 10},
		"openai/gpt-5.2=1.25/10/0.125":   {In: 1.25, Out: 10, Cached: 0.125},
		"gemini/gemini-4-carbon=4/20/.4": {In: 4, Out: 20, Cached: 0.4},
	} {
		got, err := parsePrice(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		for _, p := range got {
			if p != want {
				t.Errorf("%s: %+v, want %+v", in, p, want)
			}
		}
	}
	for _, bad := range []string{"openai/gpt-5.2", "openai/gpt-5.2=1.25", "openai/gpt-5.2=1/2/3/4", "openai/gpt-5.2=a/b"} {
		if _, err := parsePrice(bad); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
}
