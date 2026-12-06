package api_test

import (
	"net/http"
	"testing"
)

// Management names the skill writers (adr/0022): the people whose skills
// reach other people's AI tools. A person cannot name them, or read the
// list through management's routes.
func TestManagementNamesTheSkillWriters(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	personClient(t, "erin@acme.test", "Erin")
	m := managementClient(t)

	if status, body := m.do("GET", "/api/manage/skill-writers", nil); status != http.StatusOK || len(body["writers"].([]any)) != 0 {
		t.Fatalf("with no one named: %d %v", status, body)
	}
	for _, path := range []string{"GET", "PUT"} {
		if status, _ := dana.do(path, "/api/manage/skill-writers", map[string]any{"writers": []string{"dana@acme.test"}}); status == http.StatusOK {
			t.Fatalf("a person reached %s /api/manage/skill-writers", path)
		}
	}
	if status, body := m.do("PUT", "/api/manage/skill-writers", map[string]any{}); status != http.StatusBadRequest {
		t.Errorf("a list left out was taken: %d %v", status, body)
	}
	if status, body := m.do("PUT", "/api/manage/skill-writers", map[string]any{"writers": []string{"nobody@acme.test"}}); status != http.StatusBadRequest {
		t.Errorf("someone who is not here was named: %d %v", status, body)
	}
	status, body := m.do("PUT", "/api/manage/skill-writers", map[string]any{"writers": []string{"erin@acme.test", "dana@acme.test"}})
	writers, _ := body["writers"].([]any)
	if status != http.StatusOK || len(writers) != 2 || writers[0].(map[string]any)["email"] != "dana@acme.test" {
		t.Fatalf("named: %d %v", status, body)
	}
	if status, body = m.do("PUT", "/api/manage/skill-writers", map[string]any{"writers": []string{}}); status != http.StatusOK || len(body["writers"].([]any)) != 0 {
		t.Errorf("none named: %d %v", status, body)
	}
}
