package chat

import (
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

// An examples page is read one question to a list item, with what a good
// answer says on a line beneath it (docs/adr/0053).
func TestAnExamplesPageIsReadOneQuestionToAnItem(t *testing.T) {
	got := parseExamples(`Improve tries the instructions on these.

- How do I add a partner?
  A good answer says: Partners, then New.
* Why does an offer not show,
  when it is switched on?
1. What does the field "tier" mean?
   - a good answer says: it is being removed
-
Some closing words.
`)
	want := []ImproveExample{
		{Question: "How do I add a partner?", Good: "Partners, then New."},
		{Question: "Why does an offer not show, when it is switched on?"},
		{Question: `What does the field "tier" mean?`, Good: "it is being removed"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestTheExamplesPageIsBesideTheInstructions(t *testing.T) {
	for in, want := range map[domain.Address]string{
		{Space: domain.SpaceWiki, Path: "agents", Slug: "admin-helper"}: "wiki:agents/admin-helper-examples",
		{Space: domain.SpaceOutput, Slug: "helper"}:                     "output:helper-examples",
	} {
		if got := examplesAddress(in).String(); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestTheReviewingModelIsTheDearestByDefault(t *testing.T) {
	prices := map[string]model.Price{"a/cheap": {In: 1, Out: 2}, "a/dear": {In: 4, Out: 20}, "a/reads": {In: 9, Out: 20}}
	if got := mostCapable([]string{"a/cheap", "a/dear", "a/reads"}, prices); got != "a/reads" {
		t.Errorf("got %s", got)
	}
	if got := mostCapable(nil, prices); got != "" {
		t.Errorf("none: got %s", got)
	}
}

func TestAModelsJSONIsReadThroughAFence(t *testing.T) {
	var v struct {
		Choice string `json:"choice"`
	}
	if err := decodeJSON("Here it is:\n```json\n{\"choice\":\"1\"}\n```", &v); err != nil || v.Choice != "1" {
		t.Errorf("got %+v, %v", v, err)
	}
	if err := decodeJSON("no json", &v); err == nil {
		t.Error("read JSON from words")
	}
}
