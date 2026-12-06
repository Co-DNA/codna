package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Everything a break-glass response may say. A key outside this set fails the
// test: a document's metadata must never grow a field that carries what it is
// called or what it says.
var metadataKeys = map[string]bool{
	"documents": true, "document": true, "next": true, "revoked": true, "restored": true, "skipped": true,
	"id": true, "space": true, "status": true, "owner": true, "email": true, "name": true, "active": true,
	"created_at": true, "updated_at": true, "deleted_at": true, "quarantined_at": true,
	"grants": true, "principal": true, "type": true, "label": true, "permission": true, "reason": true,
	"granted_at": true, "quarantines": true, "at": true, "released_at": true, "restored_sharing": true,
	"owner_changes": true, "from": true, "to": true, "transfer_id": true,
}

func checkMetadataOnly(t *testing.T, body map[string]any, secrets ...string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	for _, secret := range secrets {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(secret)) {
			t.Errorf("a management response carries %q: %s", secret, raw)
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if !metadataKeys[k] {
					t.Errorf("a management response has the key %q", k)
				}
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	walk(body)
}

func TestManagementFindsDocumentsWithoutReadingThem(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	status, body := owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "legal/zephyr", "title": "Acquisition Zephyr", "tags": []string{"zephyr-deal"},
		"content": "# Acquisition Zephyr\n\nThe price is confidential.\n",
	})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %v", status, body)
	}
	id := docID(body)
	owner.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "everyone"})
	secrets := []string{"zephyr", "acquisition", "legal", "confidential"}

	status, body = m.do("GET", "/api/manage/documents?owner=owner@codna.test", nil)
	if status != http.StatusOK {
		t.Fatalf("find: %d %v", status, body)
	}
	docs, _ := body["documents"].([]any)
	if len(docs) != 1 {
		t.Fatalf("found %d documents, want 1", len(docs))
	}
	checkMetadataOnly(t, body, secrets...)
	grants, _ := docs[0].(map[string]any)["grants"].([]any)
	if len(grants) != 1 || grants[0].(map[string]any)["principal"].(map[string]any)["label"] != "group:everyone" {
		t.Errorf("grants = %v, want the one to Everyone", grants)
	}

	for query, want := range map[string]int{
		"shared_with=everyone": 1, "shared_with=none": 0, "shared_with=any": 1,
		"space=raw": 0, "quarantined=true": 0, "deleted=false": 1,
	} {
		_, body := m.do("GET", "/api/manage/documents?"+query, nil)
		if got := len(body["documents"].([]any)); got != want {
			t.Errorf("%s: %d documents, want %d", query, got, want)
		}
	}

	for _, bad := range []string{"status=finished", "space=attic", "owner=nobody@codna.test", "shared_with=group:nope"} {
		if status, _ := m.do("GET", "/api/manage/documents?"+bad, nil); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, status)
		}
	}

	status, body = m.do("GET", "/api/manage/documents/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("detail: %d %v", status, body)
	}
	checkMetadataOnly(t, body, secrets...)

	// A person may not look, and management may not read.
	if status, _ := owner.do("GET", "/api/manage/documents", nil); status != http.StatusForbidden {
		t.Errorf("a person used break-glass: %d", status)
	}
	if status, _ := m.do("GET", "/api/documents/"+id, nil); status != http.StatusForbidden {
		t.Errorf("management read the document: %d", status)
	}
}

func TestQuarantineTakesADocumentOutOfCirculation(t *testing.T) {
	setup(t)
	m := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	groupID := createGroup(t, m, "Ops")
	m.do("POST", "/api/groups/"+groupID+"/members", map[string]string{"user": "dana@codna.test"})

	id := writeDoc(t, owner, "Credentials")
	for _, to := range []string{"dana@codna.test", "group:ops", "everyone"} {
		if status, body := owner.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": to}); status != http.StatusOK {
			t.Fatalf("share with %s: %d %v", to, status, body)
		}
	}
	if status, _ := dana.do("GET", "/api/documents/"+id, nil); status != http.StatusOK {
		t.Fatal("setup: dana cannot read it")
	}

	if status, _ := m.do("POST", "/api/manage/documents/"+id+"/quarantine", map[string]string{"reason": " "}); status != http.StatusBadRequest {
		t.Errorf("a quarantine without a reason: %d", status)
	}
	status, body := m.do("POST", "/api/manage/documents/"+id+"/quarantine", map[string]string{"reason": "it holds a password"})
	if status != http.StatusOK {
		t.Fatalf("quarantine: %d %v", status, body)
	}
	doc, _ := body["document"].(map[string]any)
	if doc["quarantined_at"] == nil || len(doc["grants"].([]any)) != 0 {
		t.Errorf("after quarantine: %v, want held and shared with nobody", doc)
	}
	if status, _ := m.do("POST", "/api/manage/documents/"+id+"/quarantine", map[string]string{"reason": "again"}); status != http.StatusConflict {
		t.Errorf("a second quarantine: %d, want 409", status)
	}

	// Gone for everyone but its owner, who sees why.
	if status, _ := dana.do("GET", "/api/documents/"+id, nil); status != http.StatusNotFound {
		t.Errorf("dana still reads it: %d", status)
	}
	status, body = owner.do("GET", "/api/documents/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("the owner lost it: %d", status)
	}
	if q, _ := body["document"].(map[string]any)["quarantine"].(map[string]any); q["reason"] != "it holds a password" {
		t.Errorf("the owner's view of the quarantine = %v", q)
	}

	// And nobody shares it, its owner included, by any route.
	_, body = owner.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "dana@codna.test"})
	if granted, _ := body["granted"].([]any); len(granted) != 0 {
		t.Errorf("a quarantined document was shared: %v", body)
	}
	owner.do("PATCH", "/api/documents/"+id, map[string]any{"tags": []string{"held"}})
	_, body = owner.do("POST", "/api/share/by-tag", map[string]any{"tags": []string{"held"}, "recipient": "dana@codna.test"})
	if granted, _ := body["granted"].([]any); len(granted) != 0 {
		t.Errorf("a quarantined document was shared by tag: %v", body)
	}

	_, body = owner.do("GET", "/api/me/notifications", nil)
	told := false
	for _, n := range body["notifications"].([]any) {
		if note, _ := n.(map[string]any); note["type"] == "document.quarantined" {
			told = true
		}
	}
	if !told {
		t.Error("the owner was not told")
	}

	// Released with its sharing back -- except to a group deleted meanwhile.
	m.do("DELETE", "/api/groups/"+groupID, nil)
	status, body = m.do("POST", "/api/manage/documents/"+id+"/release", map[string]bool{"restore_sharing": true})
	if status != http.StatusOK {
		t.Fatalf("release: %d %v", status, body)
	}
	if body["restored"] != 2.0 || len(body["skipped"].([]any)) != 1 {
		t.Errorf("release restored %v and skipped %v; want 2 back and the deleted group skipped", body["restored"], body["skipped"])
	}
	if status, _ := dana.do("GET", "/api/documents/"+id, nil); status != http.StatusOK {
		t.Errorf("dana cannot read it after the release: %d", status)
	}
	if status, _ := m.do("POST", "/api/manage/documents/"+id+"/release", map[string]bool{"restore_sharing": true}); status != http.StatusConflict {
		t.Errorf("releasing what is not held: %d, want 409", status)
	}

	// A share taken away is advisory: the owner may share again.
	status, body = m.do("DELETE", "/api/manage/documents/"+id+"/access?principal=everyone", nil)
	if status != http.StatusOK || body["revoked"] != 1.0 {
		t.Errorf("unshare everyone: %d %v", status, body)
	}
	_, body = m.do("GET", "/api/manage/documents/"+id, nil)
	doc, _ = body["document"].(map[string]any)
	if len(doc["quarantines"].([]any)) != 1 || len(doc["grants"].([]any)) != 1 {
		t.Errorf("detail = %v, want one past quarantine and dana's share left", doc)
	}
}
