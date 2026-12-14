package chat_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

const ownOpus = model.OwnPrefix + "anthropic/claude-opus-5-5"

// A person brings their own key (docs/adr/0072): only once management lets
// them, never a key the provider refuses, and then their chat talks to the
// models the key reaches, on that key, with no budget of CoDNA's set.
func TestAPersonChatsOnTheirOwnKey(t *testing.T) {
	h := setup(t)
	if _, err := h.models.SetOwnKey(ctx(), h.ana, model.Anthropic, "sk-ant-mine"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("kept a key while own keys are off: %v", err)
	}
	on := true
	if _, err := h.models.Set(ctx(), mgmt, model.Change{OwnKeys: &on}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.models.SetOwnKey(ctx(), h.ana, model.Anthropic, "sk-ant-refused"); err == nil || !strings.Contains(err.Error(), "refused the key") {
		t.Fatalf("kept a refused key: %v", err)
	}
	if _, err := h.models.SetOwnKey(ctx(), mgmt, model.Anthropic, "sk-ant-mine"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("management kept a key of its own: %v", err)
	}
	k, err := h.models.SetOwnKey(ctx(), h.ana, model.Anthropic, "sk-ant-mine")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(k.Models, []string{"claude-opus-5-5", "claude-sonnet-5-5"}) {
		t.Errorf("models = %v", k.Models)
	}

	// No chat budget is set, so the instance's model refuses; her own
	// answer all the same.
	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if state.Refusal != "" || !slices.Contains(state.Models, ownOpus) || !strings.HasPrefix(state.Model, model.OwnPrefix) || !state.OwnKeys {
		t.Fatalf("state = %+v", state)
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "hello", sonnet, nil, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("the instance's model answered without a budget: %v", err)
	}
	if err := h.chat.ChooseModel(ctx(), h.ana, ownOpus); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says("Hello, on your key.")}
	if err := h.chat.Send(ctx(), h.ana, "hello", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := h.prov.keys; len(got) != 1 || got[0] != "sk-ant-mine" {
		t.Errorf("calls came with keys %v", got)
	}
	if body := h.prov.sent[len(h.prov.sent)-1]; body["model"] != "claude-opus-5-5" {
		t.Errorf("asked model %v", body["model"])
	}
	state, err = h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if state.Budget.SpentMicros != 0 {
		t.Errorf("her own key's answer counted %d micros against her budget", state.Budget.SpentMicros)
	}
	if st, _ := h.models.Settings(ctx()); st.SpentMicros != 0 {
		t.Errorf("her own key's answer counted %d micros against the instance", st.SpentMicros)
	}

	// Removed, the key's models go, and so does her choice of one.
	if err := h.models.RemoveOwnKey(ctx(), h.ana, model.Anthropic); err != nil {
		t.Fatal(err)
	}
	state, _ = h.chat.State(ctx(), h.ana)
	if slices.Contains(state.Models, ownOpus) || state.Model != sonnet || state.Refusal == "" {
		t.Errorf("after removing the key, state = %+v", state)
	}
}
