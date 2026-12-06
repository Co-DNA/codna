package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/model"
)

// The models automations ask (adr/0026): management keeps a key per
// provider, which is never read back, the models people may choose and the
// month's budget; asking can be switched on only with a key. A person reads
// which models they may name and what is left of the budget.
func TestManagementKeepsTheModelsAndAPersonSeesWhichToName(t *testing.T) {
	setup(t, func(c *api.Config) {
		models := model.New(st, testBox)
		c.Models = models
		c.Connections = connection.New(st, testBox, connection.WithModelKeys(models.Ready))
	})
	m := managementClient(t)
	dana := personClient(t, "dana@acme.test", "Dana")

	_, inst := m.do("GET", "/api/instance", nil)
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("models")) {
		t.Errorf("capabilities = %v, want models among them", inst["capabilities"])
	}
	_, got := dana.do("GET", "/api/models", nil)
	models := got["models"].(map[string]any)
	if models["on"] != false || models["default"] != model.DefaultModel || models["budget_left_cents"] != float64(0) {
		t.Errorf("a new instance's models = %v", models)
	}

	if status, _ := m.do("PUT", "/api/manage/automations/capabilities", map[string]any{"model": true}); status != http.StatusBadRequest {
		t.Errorf("asking was switched on without a key: %d", status)
	}
	if status, _ := dana.do("PUT", "/api/manage/model/keys/gemini", map[string]any{"key": "g-secret-key"}); status != http.StatusForbidden {
		t.Errorf("a person set a key: %d", status)
	}
	status, body := m.do("PUT", "/api/manage/model/keys/gemini", map[string]any{"key": "g-secret-key"})
	if status != http.StatusOK {
		t.Fatalf("set the key = %d %v", status, body)
	}
	for _, path := range []string{"/api/manage/model", "/api/models"} {
		_, got := m.do("GET", path, nil)
		if strings.Contains(strings.Join(flatten(got), " "), "g-secret-key") {
			t.Errorf("%s gave the key back: %v", path, got)
		}
	}
	if keys := body["models"].(map[string]any)["keys"].([]any); len(keys) != 1 || keys[0].(map[string]any)["provider"] != "gemini" {
		t.Errorf("keys = %v", keys)
	}
	if status, _ := m.do("PUT", "/api/manage/automations/capabilities", map[string]any{"model": true}); status != http.StatusOK {
		t.Errorf("with a key, switching asking on = %d", status)
	}

	if status, _ := m.do("PATCH", "/api/manage/model", map[string]any{"allowed": []string{"gpt"}}); status != http.StatusBadRequest {
		t.Errorf("a model without its provider was taken: %d", status)
	}
	status, body = m.do("PATCH", "/api/manage/model", map[string]any{
		"budget_cents": 5000, "allowed": []string{"openai/gpt-5.2"},
		"prices": map[string]any{"openai/gpt-5.2": map[string]any{"in": 1.25, "out": 10}},
	})
	if status != http.StatusOK {
		t.Fatalf("set the models = %d %v", status, body)
	}
	_, got = dana.do("GET", "/api/models", nil)
	models = got["models"].(map[string]any)
	if models["on"] != true || models["budget_left_cents"] != float64(5000) ||
		!slices.Equal(models["allowed"].([]any), []any{model.DefaultModel, "openai/gpt-5.2"}) ||
		models["prices"].(map[string]any)["openai/gpt-5.2"].(map[string]any)["out"] != float64(10) {
		t.Errorf("a person sees %v", models)
	}

	if status, _ := dana.do("GET", "/api/manage/model/usage", nil); status != http.StatusForbidden {
		t.Errorf("a person read everyone's use: %d", status)
	}
	if status, body := m.do("GET", "/api/manage/model/usage", nil); status != http.StatusOK || len(body["uses"].([]any)) != 0 {
		t.Errorf("usage = %d %v", status, body)
	}
	if status, body := dana.do("GET", "/api/models/usage", nil); status != http.StatusOK || len(body["uses"].([]any)) != 0 || body["since"] == nil {
		t.Errorf("her own use = %d %v", status, body)
	}

	// An automation's model is kept when an update does not name one.
	status, body = dana.do("POST", "/api/automations", map[string]any{
		"name": "Report", "kind": "schedule", "schedule": "0 9 * * *", "model": "openai/gpt-5.2",
		"script": "export default function () {}",
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, body)
	}
	id := body["automation"].(map[string]any)["id"].(string)
	status, body = dana.do("PATCH", "/api/automations/"+id, map[string]any{
		"name": "Report", "kind": "schedule", "schedule": "0 10 * * *", "script": "export default function () {}",
	})
	if status != http.StatusOK || body["automation"].(map[string]any)["model"] != "openai/gpt-5.2" {
		t.Errorf("after an update = %d %v", status, body)
	}
	if body["automation"].(map[string]any)["asks_model"] != false {
		t.Errorf("a script that asks nothing is an agent: %v", body)
	}
	status, body = dana.do("PATCH", "/api/automations/"+id, map[string]any{
		"name": "Report", "kind": "schedule", "schedule": "0 10 * * *",
		"script": "export default function ({ actions }) { actions.ask('Write it up.', { into: 'output:r' }) }",
	})
	if status != http.StatusOK || body["automation"].(map[string]any)["asks_model"] != true {
		t.Errorf("a script that asks = %d %v", status, body)
	}

	if status, body := m.do("DELETE", "/api/manage/model/keys/gemini", nil); status != http.StatusOK ||
		len(body["models"].(map[string]any)["keys"].([]any)) != 0 {
		t.Errorf("remove the key = %d %v", status, body)
	}
}
