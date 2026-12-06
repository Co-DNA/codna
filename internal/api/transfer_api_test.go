package api_test

import (
	"context"
	"net/http"
	"testing"
)

// When someone leaves, what they owned goes to someone who stays: documents
// whole, trashed ones included, and automations switched off until their new
// owner reads them. Only away from someone already deactivated.
func TestTransferMovesWhatADeactivatedPersonOwned(t *testing.T) {
	setup(t)
	m := managementClient(t)
	leaverID := makeUser(t, "leaver@codna.test", "Leaver", testPassword).ID.String()
	leaver := newClient(t)
	leaver.login("leaver@codna.test", testPassword)
	stayer := personClient(t, "stayer@codna.test", "Stayer")

	kept := writeDoc(t, leaver, "Runbook")
	trashed := writeDoc(t, leaver, "Old Plan")
	if status, _ := leaver.do("DELETE", "/api/documents/"+trashed, nil); status != http.StatusNoContent {
		t.Fatalf("trash: %d", status)
	}
	status, body := leaver.do("POST", "/api/automations", map[string]any{
		"name": "tagger", "kind": "event", "enabled": true, "triggers": []string{"document.updated"},
		"script": "export default function () {}",
	})
	if status != http.StatusCreated {
		t.Fatalf("automation: %d %v", status, body)
	}
	automationID, _ := body["automation"].(map[string]any)["id"].(string)
	// A run from while it acted as the leaver, whose log quotes a document
	// only they could read.
	if _, err := st.Pool().Exec(context.Background(),
		`INSERT INTO automation_runs (id, automation_id, status, logs) VALUES (gen_random_uuid(), $1, 'ok', 'read: Salary Bands 2027')`,
		automationID); err != nil {
		t.Fatal(err)
	}
	// And what it kept from that run for the next: something it remembered,
	// a step left waiting, a send, an email, a question it waits on.
	for _, sql := range []string{
		`UPDATE automations SET state = '{"seen": "Salary Bands 2027"}' WHERE id = $1`,
		`INSERT INTO automation_laters (id, automation_id, due_at, then_value, step, asked_by_run)
		 VALUES (gen_random_uuid(), $1, now() + interval '1 day', '"Salary Bands 2027"', 1, gen_random_uuid())`,
		`INSERT INTO automation_deliveries (id, automation_id, run_id, action_index, connection, payload)
		 VALUES (gen_random_uuid(), $1, gen_random_uuid(), 0, 'ops', '{"text": "Salary Bands 2027"}')`,
		`INSERT INTO automation_emails (id, automation_id, run_id, action_index, address, subject, body)
		 VALUES (gen_random_uuid(), $1, gen_random_uuid(), 0, 'x@codna.test', 'Bands', 'Salary Bands 2027')`,
		`INSERT INTO automation_sources (automation_id, connection_id, owner_id) VALUES ($1, NULL, NULL)`,
		`INSERT INTO questions (id, automation_id, put_to, body, answers, shown, then_value, then_step)
		 VALUES (gen_random_uuid(), $1, '[]', 'Publish Salary Bands 2027?', '[]', '', '"Salary Bands 2027"', 1)`,
	} {
		if _, err := st.Pool().Exec(context.Background(), sql, automationID); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var before struct {
		Version   float64
		UpdatedAt string
	}
	_, body = leaver.do("GET", "/api/documents/"+kept, nil)
	doc, _ := body["document"].(map[string]any)
	before.Version, _ = doc["version"].(float64)
	before.UpdatedAt, _ = doc["updated_at"].(string)

	// Not while they are still here.
	if status, body := m.do("POST", "/api/users/"+leaverID+"/transfer", map[string]string{"to": "stayer@codna.test"}); status != http.StatusBadRequest {
		t.Fatalf("transfer from an active person: %d %v", status, body)
	}

	m.do("POST", "/api/users/"+leaverID+"/active", map[string]bool{"active": false})
	status, body = m.do("GET", "/api/users/"+leaverID, nil)
	if status != http.StatusOK {
		t.Fatalf("get person: %d %v", status, body)
	}
	owns, _ := body["owns"].(map[string]any)
	docs, _ := owns["documents"].(map[string]any)
	autos, _ := owns["automations"].(map[string]any)
	if docs["live"] != 1.0 || docs["deleted"] != 1.0 || autos["enabled"] != 1.0 {
		t.Errorf("owns = %v, want 1 live and 1 trashed document and 1 enabled automation", owns)
	}

	for _, bad := range []string{"leaver@codna.test", "nobody@codna.test", "00000000-0000-0000-0000-000000000001"} {
		if status, _ := m.do("POST", "/api/users/"+leaverID+"/transfer", map[string]string{"to": bad}); status != http.StatusBadRequest {
			t.Errorf("transfer to %s: status %d, want 400", bad, status)
		}
	}

	status, body = m.do("POST", "/api/users/"+leaverID+"/transfer", map[string]string{"to": "stayer@codna.test"})
	if status != http.StatusOK {
		t.Fatalf("transfer: %d %v", status, body)
	}
	moved, _ := body["transfer"].(map[string]any)
	if moved["documents"] != 2.0 || moved["automations"] != 1.0 {
		t.Errorf("transfer = %v, want 2 documents and 1 automation", moved)
	}

	// The new owner reads it, restores what was trashed, and nothing else
	// about the document changed.
	status, body = stayer.do("GET", "/api/documents/"+kept, nil)
	if status != http.StatusOK {
		t.Fatalf("the new owner cannot read it: %d", status)
	}
	doc, _ = body["document"].(map[string]any)
	if doc["version"] != before.Version || doc["updated_at"] != before.UpdatedAt {
		t.Errorf("the transfer changed the document: version %v→%v, updated %v→%v",
			before.Version, doc["version"], before.UpdatedAt, doc["updated_at"])
	}
	if access, _ := doc["access"].(map[string]any); access["can_share"] != true {
		t.Errorf("the new owner cannot share it: %v", access)
	}
	if status, _ := stayer.do("POST", "/api/documents/"+trashed+"/restore", nil); status != http.StatusOK {
		t.Errorf("the new owner cannot restore the trashed document: %d", status)
	}

	_, body = stayer.do("GET", "/api/automations", nil)
	list, _ := body["automations"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["enabled"] != false {
		t.Errorf("automations = %v, want one, switched off", list)
	}
	// Without the history it made as someone else.
	_, body = stayer.do("GET", "/api/automations/"+automationID+"/runs", nil)
	if runs, _ := body["runs"].([]any); len(runs) != 0 {
		t.Errorf("the new owner reads %d run(s) from when it acted as the leaver", len(runs))
	}

	// Nor with anything else it kept from then.
	for what, sql := range map[string]string{
		"remembered state":  `SELECT count(*) FROM automations WHERE id = $1 AND state <> '{}'`,
		"waiting steps":     `SELECT count(*) FROM automation_laters WHERE automation_id = $1`,
		"sends":             `SELECT count(*) FROM automation_deliveries WHERE automation_id = $1`,
		"emails":            `SELECT count(*) FROM automation_emails WHERE automation_id = $1`,
		"carried sources":   `SELECT count(*) FROM automation_sources WHERE automation_id = $1`,
		"waiting questions": `SELECT count(*) FROM questions WHERE automation_id = $1 AND status = 'waiting'`,
	} {
		var n int
		if err := st.Pool().QueryRow(context.Background(), sql, automationID).Scan(&n); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if n != 0 {
			t.Errorf("the transferred automation keeps its %s from when it acted as the leaver", what)
		}
	}

	_, body = stayer.do("GET", "/api/me/notifications", nil)
	told := false
	for _, n := range body["notifications"].([]any) {
		if note, _ := n.(map[string]any); note["type"] == "documents.transferred" {
			told = true
		}
	}
	if !told {
		t.Error("the new owner was not told")
	}

	// The index learns of the new owner through the outbox, and the history
	// keeps who had it.
	var events, changes int
	ctx := context.Background()
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM events WHERE event_type = 'document.transferred'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM document_owner_changes WHERE from_user = $1`, leaverID).Scan(&changes); err != nil {
		t.Fatal(err)
	}
	if events != 2 || changes != 2 {
		t.Errorf("events = %d, owner changes = %d; want 2 of each", events, changes)
	}
}

func TestOnlyManagementTransfers(t *testing.T) {
	setup(t)
	leaver := makeUser(t, "leaver@codna.test", "Leaver", testPassword)
	someone := personClient(t, "someone@codna.test", "Someone")
	if status, _ := someone.do("POST", "/api/users/"+leaver.ID.String()+"/transfer",
		map[string]string{"to": "someone@codna.test"}); status != http.StatusForbidden {
		t.Errorf("a person transferred someone's documents: %d", status)
	}
}
