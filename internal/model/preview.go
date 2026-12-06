package model

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A preview (docs/adr/0026) makes a run's asks at once, for real, and answers
// with what the model wrote instead of writing it: how a person approves a
// report before switching its automation on. Each ask is recorded as a
// preview and draws on the month's budget like any other; no page is written,
// and nothing is tried again.

// Answer is what one ask in a preview came back with: the page the model
// wrote, as Markdown, or why there is none.
type Answer struct {
	Model      string `json:"model"`
	Page       string `json:"page,omitempty"`
	Error      string `json:"error,omitempty"`
	TokensIn   int64  `json:"tokens_in"`
	TokensOut  int64  `json:"tokens_out"`
	CostMicros int64  `json:"cost_micros"`
}

// Preview makes asks now, side by side, as owner, reading the pages each
// gives from docs. The answers are in the order of the asks.
func (s *Service) Preview(ctx context.Context, docs *document.Service, owner domain.Actor, asks []Ask) []Answer {
	out := make([]Answer, len(asks))
	var wg sync.WaitGroup
	for i, a := range asks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = s.previewOne(ctx, docs, owner, a)
		}()
	}
	wg.Wait()
	return out
}

func (s *Service) previewOne(ctx context.Context, docs *document.Service, owner domain.Actor, a Ask) Answer {
	ans := Answer{Model: a.Model}
	id := domain.NewID()
	automation := a.AutomationID
	pages := a.Documents
	if pages == nil {
		pages = []uuid.UUID{}
	}
	if _, err := s.store.CreateModelAsk(ctx, sqlcgen.CreateModelAskParams{
		ID: id, AutomationID: &automation, AutomationName: a.AutomationName, OwnerID: owner.ID,
		Model: a.Model, Prompt: a.Prompt, Documents: pages, IntoAddress: a.Into, Title: a.Title, Preview: true,
	}); err != nil {
		ans.Error = "the ask could not be recorded"
		return ans
	}
	finish := func(status string, page string, reason string) Answer {
		ans.Page, ans.Error = page, reason
		var why *string
		if reason != "" {
			why = &reason
		}
		// The record is kept even when the request was cancelled: what was
		// asked of the provider was spent.
		_ = s.store.FinishModelAsk(context.WithoutCancel(ctx), sqlcgen.FinishModelAskParams{
			ID: id, Status: status, Attempts: 1, TokensIn: ans.TokensIn, TokensOut: ans.TokensOut,
			CostMicros: ans.CostMicros, Error: why,
		})
		return ans
	}

	got, status := s.answer(ctx, docs, owner, a, nil)
	ans.Model, ans.TokensIn, ans.TokensOut, ans.CostMicros = got.Model, got.TokensIn, got.TokensOut, got.CostMicros
	return finish(status, got.Page, got.Error)
}

// AskAgain makes an ask now as owner, and records nothing: what the model
// wrote, or why it wrote nothing, and what it cost. instead gives a page's
// text in place of what the page says now, by its id: how a change to a
// report's template is tried on what the report was given before
// (docs/adr/0053). The month's budget is checked as for any ask; the caller
// records the cost.
func (s *Service) AskAgain(ctx context.Context, docs *document.Service, owner domain.Actor, a Ask, instead map[uuid.UUID]string) Answer {
	got, _ := s.answer(ctx, docs, owner, a, instead)
	return got
}

// answer asks, once, and says how it went as an ask's status.
func (s *Service) answer(ctx context.Context, docs *document.Service, owner domain.Actor, a Ask, instead map[uuid.UUID]string) (Answer, string) {
	ans := Answer{Model: a.Model}
	model, price, reason := s.Check(ctx, a.Model)
	ans.Model = model
	if reason != "" {
		ans.Error = reason
		return ans, StatusFailed
	}
	key, err := s.key(ctx, provider(model))
	if err != nil {
		ans.Error = "the provider's key did not open"
		return ans, StatusFailed
	}
	text, err := material(ctx, docs, owner, a.Prompt, a.Documents, instead)
	if err != nil {
		ans.Error = err.Error()
		return ans, StatusFailed
	}

	ctx2, cancel := context.WithTimeout(ctx, AskTimeout)
	got, err := s.call(ctx2, model, key, frame(a.Into, a.AutomationName), text)
	cancel()
	if err != nil {
		var ae *askError
		if !errors.As(err, &ae) {
			ae = &askError{reason: err.Error(), retry: true}
		}
		ans.TokensIn, ans.TokensOut, ans.CostMicros = ae.in, ae.out, Cost(price, ae.in, ae.out)
		ans.Error = ae.reason
		if ae.retry {
			ans.Error += "; a run tries again, and a preview can be tried again in a minute"
		}
		return ans, StatusFailed
	}
	ans.TokensIn, ans.TokensOut, ans.CostMicros = got.In, got.Out, Cost(price, got.In, got.Out)
	page := unfence(strings.TrimSpace(got.Text))
	if page == "" {
		ans.Error = "the model wrote nothing"
		return ans, StatusFailed
	}
	ans.Page = page + "\n"
	return ans, StatusDone
}
