package api_test

import (
	"net/http"
	"testing"
)

// Where instances share a parent domain, every one of them is the same site
// as every other, so SameSite does not keep a script on one from writing
// through someone's session on another. What the browser says about where a
// request came from does.
func TestWritesFromAnotherOriginAreRefused(t *testing.T) {
	setup(t)
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@acme.test", testPassword)

	logout := func(header, value string) int {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+"/api/auth/logout", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(header, value)
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	signedIn := func() bool {
		status, _ := c.do("GET", "/api/auth/me", nil)
		return status == http.StatusOK
	}

	t.Run("a page on another instance under the same domain", func(t *testing.T) {
		if status := logout("Sec-Fetch-Site", "same-site"); status != http.StatusForbidden {
			t.Errorf("status %d, want 403", status)
		}
		if !signedIn() {
			t.Error("the write went through: the session ended")
		}
	})
	t.Run("an older browser naming another origin", func(t *testing.T) {
		if status := logout("Origin", "https://other.example.com"); status != http.StatusForbidden {
			t.Errorf("status %d, want 403", status)
		}
		if !signedIn() {
			t.Error("the write went through: the session ended")
		}
	})
	t.Run("this site's own page", func(t *testing.T) {
		if status := logout("Sec-Fetch-Site", "same-origin"); status != http.StatusNoContent {
			t.Errorf("status %d, want 204", status)
		}
		if signedIn() {
			t.Error("its own sign-out was refused")
		}
	})
}
