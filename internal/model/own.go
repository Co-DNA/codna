package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// A person may bring keys of their own (docs/adr/0072): one per provider,
// sealed like the instance's, never read back. Their chat may then talk to
// any model the provider lists for the key, on the person's account with the
// provider, and what that costs counts against no budget of CoDNA's.
// Management switches it on for the instance (model.own_keys).

// OwnPrefix marks a model reference that runs on the person's own key:
// own:anthropic/claude-opus-5-5. The rest is an ordinary reference.
const OwnPrefix = "own:"

// settingOwnKeys is management's switch: "on" lets people add keys.
const settingOwnKeys = "model.own_keys"

// IsOwn says whether ref runs on the person's own key, and the model it
// names.
func IsOwn(ref string) (string, bool) {
	return strings.CutPrefix(ref, OwnPrefix)
}

// OwnKey is a provider a person keeps a key for, and the models it lists.
// Never the key.
type OwnKey struct {
	Provider  string    `json:"provider"`
	Models    []string  `json:"models"`
	CheckedAt time.Time `json:"checked_at"`
	SetAt     time.Time `json:"set_at"`
}

// OwnKeys answers whether the instance lets people bring keys, and the
// person's own.
func (s *Service) OwnKeys(ctx context.Context, actor domain.Actor) (bool, []OwnKey, error) {
	on, err := s.ownKeysOn(ctx)
	if err != nil {
		return false, nil, err
	}
	out := []OwnKey{}
	if actor.IsManagement() || actor.ID == uuid.Nil {
		return on, out, nil
	}
	rows, err := s.store.PersonModelKeys(ctx, actor.ID)
	if err != nil {
		return false, nil, fmt.Errorf("read a person's model keys: %w", err)
	}
	for _, r := range rows {
		out = append(out, OwnKey{Provider: r.Provider, Models: r.Models, CheckedAt: r.CheckedAt, SetAt: r.UpdatedAt})
	}
	return on, out, nil
}

// OwnModels are the models a person's own keys reach, as own: references,
// in provider order: none while the instance does not allow own keys.
func (s *Service) OwnModels(ctx context.Context, personID uuid.UUID) ([]string, error) {
	on, err := s.ownKeysOn(ctx)
	if err != nil || !on {
		return []string{}, err
	}
	rows, err := s.store.PersonModelKeys(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("read a person's model keys: %w", err)
	}
	out := []string{}
	for _, r := range rows {
		for _, m := range r.Models {
			out = append(out, OwnPrefix+r.Provider+"/"+m)
		}
	}
	return out, nil
}

// OwnPrice is what an own model costs at list price, for the person's own
// count; zero where CoDNA knows none, since their provider bills them anyway.
func (s *Service) OwnPrice(ctx context.Context, ref string) Price {
	m, _ := IsOwn(ref)
	if st, err := s.Settings(ctx); err == nil {
		if p, ok := st.Prices[m]; ok {
			return p
		}
	}
	p, _ := listPrice(m, s.now())
	return p
}

func (s *Service) ownKeysOn(ctx context.Context) (bool, error) {
	rows, err := s.store.SettingsWithPrefix(ctx, settingOwnKeys)
	if err != nil {
		return false, fmt.Errorf("read model settings: %w", err)
	}
	for _, r := range rows {
		if r.Key == settingOwnKeys {
			return r.Value == "on", nil
		}
	}
	return false, nil
}

// SetOwnKeysAllowed switches own keys on or off for the instance. Keys
// already kept stay, unused, while it is off. Management only, and audited.
func (s *Service) SetOwnKeysAllowed(ctx context.Context, actor domain.Actor, on bool) error {
	if !actor.IsManagement() {
		return domain.Denied("let people bring their own model keys", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	v := "off"
	if on {
		v = "on"
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingOwnKeys, Value: v}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.settings", Details: map[string]any{"own_keys": on}})
	})
}

func checkProvider(prov string) (string, error) {
	prov = strings.ToLower(strings.TrimSpace(prov))
	if prov != Anthropic && prov != Gemini && prov != OpenAI {
		return "", domain.Invalid("%q is not a provider: anthropic, gemini or openai", prov)
	}
	return prov, nil
}

// SetOwnKey keeps a person's key for a provider, once the provider has
// listed the models it reaches: a key it refuses is not kept. Audited
// without the key.
func (s *Service) SetOwnKey(ctx context.Context, actor domain.Actor, prov, key string) (OwnKey, error) {
	if actor.IsManagement() || actor.IsAgent() || actor.ID == uuid.Nil {
		return OwnKey{}, domain.Invalid("only a person keeps model keys of their own")
	}
	on, err := s.ownKeysOn(ctx)
	if err != nil {
		return OwnKey{}, err
	}
	if !on {
		return OwnKey{}, domain.Invalid("this instance does not let people bring their own model keys; management can switch it on")
	}
	if prov, err = checkProvider(prov); err != nil {
		return OwnKey{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, " \t\r\n") || len(key) > 512 {
		return OwnKey{}, domain.Invalid("a key is the one line the provider gave, with no spaces")
	}
	models, err := s.listModels(ctx, prov, key)
	if err != nil {
		return OwnKey{}, err
	}
	sealed, err := s.box.Seal([]byte(key))
	if err != nil {
		return OwnKey{}, domain.Invalid("%s: set it to keep a model key", err.Error())
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetPersonModelKey(ctx, sqlcgen.SetPersonModelKeyParams{PersonID: actor.ID, Provider: prov, KeySealed: sealed, Models: models}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.own_key", Details: map[string]any{"provider": prov, "set": true, "models": len(models)}})
	})
	if err != nil {
		return OwnKey{}, fmt.Errorf("keep a model key: %w", err)
	}
	now := s.now()
	return OwnKey{Provider: prov, Models: models, CheckedAt: now, SetAt: now}, nil
}

// CheckOwnKey asks the provider again which models the person's key
// reaches: new models appear, and a key since revoked says so.
func (s *Service) CheckOwnKey(ctx context.Context, actor domain.Actor, prov string) (OwnKey, error) {
	prov, err := checkProvider(prov)
	if err != nil {
		return OwnKey{}, err
	}
	key, err := s.ownKey(ctx, actor.ID, prov)
	if err != nil {
		return OwnKey{}, err
	}
	models, err := s.listModels(ctx, prov, key)
	if err != nil {
		return OwnKey{}, err
	}
	if err := s.store.SetPersonModelKeyModels(ctx, sqlcgen.SetPersonModelKeyModelsParams{PersonID: actor.ID, Provider: prov, Models: models}); err != nil {
		return OwnKey{}, fmt.Errorf("keep a key's models: %w", err)
	}
	row, err := s.store.GetPersonModelKey(ctx, sqlcgen.GetPersonModelKeyParams{PersonID: actor.ID, Provider: prov})
	if err != nil {
		return OwnKey{}, err
	}
	return OwnKey{Provider: prov, Models: row.Models, CheckedAt: row.CheckedAt, SetAt: row.UpdatedAt}, nil
}

// RemoveOwnKey forgets a person's key for a provider.
func (s *Service) RemoveOwnKey(ctx context.Context, actor domain.Actor, prov string) error {
	prov, err := checkProvider(prov)
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.DeletePersonModelKey(ctx, sqlcgen.DeletePersonModelKeyParams{PersonID: actor.ID, Provider: prov})
		if err != nil {
			return err
		}
		if n == 0 {
			return domain.Invalid("you keep no %s key here", providerNames[prov])
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.own_key", Details: map[string]any{"provider": prov, "set": false}})
	})
}

// ownKey opens a person's key, for the moment of asking.
func (s *Service) ownKey(ctx context.Context, personID uuid.UUID, prov string) (string, error) {
	row, err := s.store.GetPersonModelKey(ctx, sqlcgen.GetPersonModelKeyParams{PersonID: personID, Provider: prov})
	if store.IsNotFound(err) {
		return "", domain.Invalid("you keep no %s key here", providerNames[prov])
	}
	if err != nil {
		return "", err
	}
	raw, err := s.box.Open(row.KeySealed)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// MaxOwnModels bounds the models one key lists.
const MaxOwnModels = 60

// listModels asks a provider which models a key reaches, keeping those a
// chat can talk to. A key the provider refuses is said so.
func (s *Service) listModels(ctx context.Context, prov, key string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	base := strings.TrimRight(s.bases[prov], "/")
	var (
		url     string
		headers = map[string]string{}
	)
	switch prov {
	case Anthropic:
		url = base + "/v1/models?limit=1000"
		headers["x-api-key"] = key
		headers["anthropic-version"] = "2023-06-01"
	case OpenAI:
		url = base + "/v1/models"
		headers["Authorization"] = "Bearer " + key
	case Gemini:
		url = base + "/v1beta/models?pageSize=1000"
		headers["x-goog-api-key"] = key
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, domain.Invalid("%s could not be reached to check the key; try again", providerNames[prov])
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		(prov == Gemini && resp.StatusCode == http.StatusBadRequest):
		return nil, domain.Invalid("%s refused the key: %s", providerNames[prov], domain.CutText(apiMessage(string(raw)), 200))
	case resp.StatusCode != http.StatusOK:
		return nil, domain.Invalid("%s answered %d when asked which models the key reaches; try again", providerNames[prov], resp.StatusCode)
	}
	var ids []string
	switch prov {
	case Anthropic, OpenAI:
		var body struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &body) != nil {
			return nil, domain.Invalid("%s's list of models could not be read", providerNames[prov])
		}
		for _, d := range body.Data {
			ids = append(ids, d.ID)
		}
	case Gemini:
		var body struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		if json.Unmarshal(raw, &body) != nil {
			return nil, domain.Invalid("Gemini's list of models could not be read")
		}
		for _, m := range body.Models {
			if slices.Contains(m.Methods, "generateContent") {
				ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
			}
		}
	}
	out := chatCapable(prov, ids)
	if len(out) == 0 {
		return nil, domain.Invalid("%s accepted the key but lists no model CoDNA's chat can talk to", providerNames[prov])
	}
	return out, nil
}

// notChat are words in a model's name that mean it does not hold a
// conversation with tools: speech, pictures, search, embeddings, and
// OpenAI's models that answer only through its Responses API.
var notChat = regexp.MustCompile(`audio|realtime|tts|transcribe|image|imagen|veo|embedding|search|moderation|instruct|codex|computer-use|deep-research|aqa|learnlm|live|robotics|dall-e|whisper|babbage|davinci`)

// openaiResponsesOnly are OpenAI's pro models, which answer only through
// its Responses API, not the chat completions CoDNA speaks.
var openaiResponsesOnly = regexp.MustCompile(`-pro$|-pro-`)

// dated is a snapshot of a model under its date, listed beside the model's
// own name.
var dated = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

var openaiChat = regexp.MustCompile(`^(gpt-|o\d|chatgpt-)`)

// chatCapable keeps the models a chat can talk to, newest-looking first,
// at most MaxOwnModels.
func chatCapable(prov string, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if !Valid(prov+"/"+id) || notChat.MatchString(id) || slices.Contains(out, id) {
			continue
		}
		switch prov {
		case Anthropic:
			if !strings.HasPrefix(id, "claude-") {
				continue
			}
		case OpenAI:
			if !openaiChat.MatchString(id) || dated.MatchString(id) || openaiResponsesOnly.MatchString(id) {
				continue
			}
		case Gemini:
			if !strings.HasPrefix(id, "gemini-") {
				continue
			}
		}
		out = append(out, id)
	}
	// Anthropic lists newest first already; the others in no useful order.
	if prov != Anthropic {
		slices.SortFunc(out, func(a, b string) int { return strings.Compare(b, a) })
	}
	if len(out) > MaxOwnModels {
		out = out[:MaxOwnModels]
	}
	return out
}

// ModelChoice is the model a person's chat starts with, "" for the default.
func (s *Service) ModelChoice(ctx context.Context, personID uuid.UUID) (string, error) {
	m, err := s.store.PersonModelChoice(ctx, personID)
	if store.IsNotFound(err) {
		return "", nil
	}
	return m, err
}

// SetModelChoice keeps the model a person's chat starts with; "" goes back
// to the default. Whether the person may use it is the chat's to check.
func (s *Service) SetModelChoice(ctx context.Context, personID uuid.UUID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return s.store.DeletePersonModelChoice(ctx, personID)
	}
	m, _ := IsOwn(ref)
	if !Valid(m) {
		return domain.Invalid("%q is not a model: write it provider/model, such as %s", ref, DefaultModel)
	}
	return s.store.SetPersonModelChoice(ctx, sqlcgen.SetPersonModelChoiceParams{PersonID: personID, Model: ref})
}
