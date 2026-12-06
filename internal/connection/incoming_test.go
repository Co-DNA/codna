package connection_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
)

/* ----------------------------------------------- incoming connections (0027) -- */

// receiving is a Service that knows the instance's address, so an incoming
// connection's own address can be shown.
func receiving(t *testing.T) *connection.Service {
	t.Helper()
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return connection.New(st, box, connection.WithSharing(sharing.New(st)),
		connection.WithPublicURL("https://acme.codna.test/"))
}

// secretOf is the part of an address after /in/.
func secretOf(t *testing.T, c connection.Connection) string {
	t.Helper()
	_, secret, ok := strings.Cut(c.Address, "/in/")
	if !ok || secret == "" {
		t.Fatalf("%s has no address: %q", c.Name, c.Address)
	}
	return secret
}

func post(body, contentType string, header ...string) connection.Request {
	h := http.Header{}
	h.Set("Content-Type", contentType)
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return connection.Request{Method: http.MethodPost, ContentType: contentType, Header: h, Query: url.Values{}, Body: []byte(body)}
}

// A person makes an incoming connection and is shown its address, every time
// they open it. Nobody else is: not management, not those it is shared with.
// Only a request to it, as a POST, is taken.
func TestAnIncomingConnectionHasAnAddressOnlyItsOwnerSees(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana, erin := person(t, "dana"), person(t, "erin")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "signup-form", Kind: connection.KindIncoming,
		Description: "Sign-ups from the website's form"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c.Address, "https://acme.codna.test/in/") || len(secretOf(t, c)) != 43 {
		t.Fatalf("address = %q, want https://acme.codna.test/in/ and 43 characters", c.Address)
	}
	again, err := s.Get(ctx(), dana, "signup-form")
	if err != nil || again.Address != c.Address {
		t.Fatalf("opened again: %q, %v; want the same address", again.Address, err)
	}
	yours, err := s.Yours(ctx(), dana)
	if err != nil || len(yours.Own) != 1 || yours.Own[0].Address != c.Address {
		t.Fatalf("their connections page = %+v, %v", yours.Own, err)
	}
	if managed, err := s.Get(ctx(), mgmt, c.ID.String()); err != nil || managed.Address != "" {
		t.Fatalf("management sees address %q, %v; want none", managed.Address, err)
	}
	if _, err := s.Share(ctx(), dana, "signup-form", erin.Email, ""); err != nil {
		t.Fatal(err)
	}
	theirs, err := s.Yours(ctx(), erin)
	if err != nil || len(theirs.Shared) != 1 || theirs.Shared[0].Address != "" {
		t.Fatalf("erin sees %+v, %v; want it shared with no address", theirs.Shared, err)
	}

	secret := secretOf(t, c)
	if got := s.Receive(ctx(), secret, post(`{"company":"Acme"}`, "application/json")); got.Status != http.StatusAccepted {
		t.Fatalf("a POST was answered %d %q, want 202", got.Status, got.Reason)
	}
	get := post("", "")
	get.Method = http.MethodGet
	if got := s.Receive(ctx(), secret, get); got.Status != http.StatusMethodNotAllowed {
		t.Fatalf("a GET was answered %d, want 405", got.Status)
	}
	for _, wrong := range []string{"", "nope", strings.Repeat("A", 43), secret[:42] + "x"} {
		if got := s.Receive(ctx(), wrong, post(`{}`, "application/json")); got.Status != http.StatusNotFound {
			t.Fatalf("%q was answered %d, want 404", wrong, got.Status)
		}
	}

	// Nothing about the address can be changed but the address itself.
	if _, err := s.Update(ctx(), dana, "signup-form", connection.Change{URL: ptr("https://elsewhere.example.com")}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a URL on an incoming connection: %v, want refused", err)
	}
	if _, err := s.Test(ctx(), dana, "signup-form"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a test post to an incoming connection: %v, want refused", err)
	}
	if _, err := s.Create(ctx(), dana, connection.Input{Name: "other", Kind: connection.KindIncoming, URL: "https://x.example.com"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an incoming connection given a URL: %v, want refused", err)
	}
}

// A new address stops the old one at once. Switching the connection off, or
// connections on the instance, stops the address too, the same way an
// address that never was is answered.
func TestANewAddressStopsTheOldOne(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "orders", Kind: connection.KindIncoming})
	if err != nil {
		t.Fatal(err)
	}
	old := secretOf(t, c)
	renewed, err := s.NewAddress(ctx(), dana, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Address == c.Address {
		t.Fatal("the new address is the old one")
	}
	if got := s.Receive(ctx(), old, post(`{}`, "application/json")); got.Status != http.StatusNotFound {
		t.Fatalf("the old address was answered %d, want 404", got.Status)
	}
	fresh := secretOf(t, renewed)
	if got := s.Receive(ctx(), fresh, post(`{}`, "application/json")); got.Status != http.StatusAccepted {
		t.Fatalf("the new address was answered %d, want 202", got.Status)
	}
	if _, err := s.NewAddress(ctx(), mgmt, c.ID.String()); err == nil {
		t.Fatal("management gave someone's connection a new address")
	}

	off := false
	if _, err := s.Update(ctx(), dana, "orders", connection.Change{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if got := s.Receive(ctx(), fresh, post(`{}`, "application/json")); got.Status != http.StatusNotFound {
		t.Fatalf("switched off, it was answered %d, want 404", got.Status)
	}
	on := true
	if _, err := s.Update(ctx(), dana, "orders", connection.Change{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCapability(ctx(), mgmt, connection.CapConnections, false); err != nil {
		t.Fatal(err)
	}
	if got := s.Receive(ctx(), fresh, post(`{}`, "application/json")); got.Status != http.StatusNotFound {
		t.Fatalf("with connections off, it was answered %d, want 404", got.Status)
	}
}

// What is taken is kept, with how it was answered, and only its owner reads
// it. A retry of a delivery starts nothing; a body that is too large, not what
// its type says, or a file is refused, and kept without its body.
func TestARequestIsKeptAndARetryStartsNothing(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana, erin := person(t, "dana"), person(t, "erin")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "github", Kind: connection.KindIncoming})
	if err != nil {
		t.Fatal(err)
	}
	secret := secretOf(t, c)

	first := post(`{"action":"published"}`, "application/json", "X-GitHub-Delivery", "d-1", "Authorization", "Bearer x", "X-Forwarded-For", "1.2.3.4")
	if got := s.Receive(ctx(), secret, first); got.Status != http.StatusAccepted {
		t.Fatalf("first delivery: %d %q", got.Status, got.Reason)
	}
	if got := s.Receive(ctx(), secret, first); got.Status != http.StatusOK {
		t.Fatalf("its retry was answered %d, want 200", got.Status)
	}
	form := post("name=Nino&company=Acme", "application/x-www-form-urlencoded")
	form.Query = url.Values{"source": {"site"}}
	if got := s.Receive(ctx(), secret, form); got.Status != http.StatusAccepted {
		t.Fatalf("a form: %d %q", got.Status, got.Reason)
	}
	refusals := map[int]connection.Request{
		http.StatusBadRequest:            post(`{not json`, "application/json"),
		http.StatusUnsupportedMediaType:  post("%PDF-1.7", "application/pdf"),
		http.StatusRequestEntityTooLarge: {Method: http.MethodPost, Header: http.Header{}, TooLarge: true},
	}
	for want, req := range refusals {
		if got := s.Receive(ctx(), secret, req); got.Status != want {
			t.Fatalf("answered %d %q, want %d", got.Status, got.Reason, want)
		}
	}

	got, err := s.Requests(ctx(), dana, "github", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("kept %d requests, want 5: two taken and three refused", len(got))
	}
	var taken []connection.ReceivedRequest
	for _, r := range got {
		if r.Status == http.StatusAccepted {
			taken = append(taken, r)
		} else if r.Bytes != 0 {
			t.Fatalf("a refused request kept %d bytes of its body", r.Bytes)
		}
	}
	if len(taken) != 2 {
		t.Fatalf("taken %d, want 2", len(taken))
	}
	formGot, jsonGot := taken[0], taken[1] // newest first
	var fields map[string]string
	if err := json.Unmarshal(formGot.Body, &fields); err != nil || fields["company"] != "Acme" || formGot.Query["source"] != "site" {
		t.Fatalf("the form came back as %s, query %v", formGot.Body, formGot.Query)
	}
	if !bytes.Equal(jsonGot.Body, []byte(`{"action":"published"}`)) {
		t.Fatalf("the JSON came back as %s", jsonGot.Body)
	}
	if _, kept := jsonGot.Headers["authorization"]; kept || jsonGot.Headers["x-github-delivery"] != "d-1" {
		t.Fatalf("headers kept: %v; want no authorization, and the delivery id", jsonGot.Headers)
	}
	if _, kept := jsonGot.Headers["x-forwarded-for"]; kept {
		t.Fatal("a proxy's header reached the request")
	}

	if _, err := s.Requests(ctx(), erin, "github", 0); err == nil {
		t.Fatal("someone else read what dana's connection was sent")
	}
	if _, err := s.Requests(ctx(), mgmt, c.ID.String(), 0); err == nil {
		t.Fatal("management read what someone's connection was sent")
	}
	health, err := s.Health(ctx(), dana)
	if err != nil {
		t.Fatal(err)
	}
	if h := health[c.ID]; h.Received != 2 || h.Refused != 3 || h.LastReceivedAt == nil {
		t.Fatalf("health = %+v, want 2 taken and 3 refused", h)
	}
}

// One connection takes at most RequestsPerMinute a minute; the next is told
// when to try again.
func TestAnAddressTakesSixtyAMinute(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	c, err := s.Create(ctx(), mgmt, connection.Input{Name: "busy", Kind: connection.KindIncoming})
	if err != nil {
		t.Fatal(err)
	}
	full, err := s.Get(ctx(), mgmt, "busy")
	if err != nil {
		t.Fatal(err)
	}
	if full.Address == "" {
		t.Fatal("management is not shown the address of the instance's own incoming connection")
	}
	secret := secretOf(t, full)
	for i := 0; i < connection.RequestsPerMinute; i++ {
		if got := s.Receive(ctx(), secret, post(`{}`, "application/json")); got.Status != http.StatusAccepted {
			t.Fatalf("request %d: %d %q", i+1, got.Status, got.Reason)
		}
	}
	got := s.Receive(ctx(), secret, post(`{}`, "application/json"))
	if got.Status != http.StatusTooManyRequests || got.RetryAfter < 1 || got.RetryAfter > 60 {
		t.Fatalf("one too many: %d, retry after %d s", got.Status, got.RetryAfter)
	}
	_ = c
}

// A connection that receives can't be posted to, and an automation listens
// only to one that does.
func TestAnIncomingConnectionIsNotPostedTo(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	if _, err := s.Create(ctx(), dana, connection.Input{Name: "form", Kind: connection.KindIncoming}); err != nil {
		t.Fatal(err)
	}
	c, reason := s.Usable(ctx(), dana, "form")
	if reason != "" {
		t.Fatalf("not found to post to: %s", reason)
	}
	if _, why := connection.Body(c.Kind, json.RawMessage(`{"text":"hi"}`)); !strings.Contains(why, "incoming") {
		t.Fatalf("a post to it: %q, want refused as incoming", why)
	}
	if _, why := s.Listenable(ctx(), dana, "form"); why != "" {
		t.Fatalf("listening to it: %s", why)
	}
	stored(t, "ops", connection.KindWebhook, "https://hooks.example.com/x", "", true)
	if _, why := s.Listenable(ctx(), dana, "ops"); !strings.Contains(why, "incoming") {
		t.Fatalf("listening to a webhook: %q, want refused", why)
	}
}

// A connection that checks Stripe's signature refuses what Stripe did not
// sign, keeping why, and knows a retry by its event's id. The signature never
// reaches a script.
func TestASignedConnectionRefusesWhatItsAppDidNotSign(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "payments", Kind: connection.KindIncoming,
		Signature: "stripe", SignatureSecret: "whsec_test"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Signature != "stripe" {
		t.Fatalf("signature = %q", c.Signature)
	}
	secret := secretOf(t, c)
	body := `{"id":"evt_42","type":"invoice.paid"}`
	stripe := func(key string, at time.Time) string {
		m := hmac.New(sha256.New, []byte(key))
		fmt.Fprintf(m, "%d.%s", at.Unix(), body)
		return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(m.Sum(nil)))
	}

	unsigned := s.Receive(ctx(), secret, post(body, "application/json"))
	wrong := s.Receive(ctx(), secret, post(body, "application/json", "Stripe-Signature", stripe("whsec_other", time.Now())))
	stale := s.Receive(ctx(), secret, post(body, "application/json", "Stripe-Signature", stripe("whsec_test", time.Now().Add(-time.Hour))))
	for _, got := range []connection.Received{unsigned, wrong, stale} {
		if got.Status != http.StatusUnauthorized {
			t.Fatalf("answered %d %q, want 401", got.Status, got.Reason)
		}
	}
	good := post(body, "application/json", "Stripe-Signature", stripe("whsec_test", time.Now()))
	if got := s.Receive(ctx(), secret, good); got.Status != http.StatusAccepted {
		t.Fatalf("signed: %d %q", got.Status, got.Reason)
	}
	retry := post(body, "application/json", "Stripe-Signature", stripe("whsec_test", time.Now()))
	if got := s.Receive(ctx(), secret, retry); got.Status != http.StatusOK {
		t.Fatalf("Stripe's retry of evt_42: %d, want 200", got.Status)
	}

	got, err := s.Requests(ctx(), dana, "payments", 0)
	if err != nil || len(got) != 4 {
		t.Fatalf("requests = %d, %v; want three refused and one taken", len(got), err)
	}
	if _, kept := got[0].Headers["stripe-signature"]; kept || got[0].Status != http.StatusAccepted {
		t.Fatalf("the one taken: %d, headers %v", got[0].Status, got[0].Headers)
	}
	if !strings.Contains(got[1].Reason, "replayed") || !strings.Contains(got[2].Reason, "does not match") || !strings.Contains(got[3].Reason, "no Stripe-Signature") {
		t.Fatalf("reasons kept: %q, %q, %q", got[1].Reason, got[2].Reason, got[3].Reason)
	}
}

// On a signed connection, what tells a retry from a new delivery is only
// what the signature covers: a signed request sent again with another id
// header it does not sign is the same delivery, and starts nothing.
func TestARetryIsKnownByWhatItsSignatureCovers(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	gh, err := s.Create(ctx(), dana, connection.Input{Name: "repo", Kind: connection.KindIncoming,
		Signature: "github", SignatureSecret: "gh-secret"})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"action":"opened","number":7}`
	m := hmac.New(sha256.New, []byte("gh-secret"))
	m.Write([]byte(body))
	signed := "sha256=" + hex.EncodeToString(m.Sum(nil))
	ghSecret := secretOf(t, gh)
	if got := s.Receive(ctx(), ghSecret, post(body, "application/json", "X-Hub-Signature-256", signed, "X-GitHub-Delivery", "d-1")); got.Status != http.StatusAccepted {
		t.Fatalf("first delivery: %d %q", got.Status, got.Reason)
	}
	if got := s.Receive(ctx(), ghSecret, post(body, "application/json", "X-Hub-Signature-256", signed, "X-GitHub-Delivery", "d-2")); got.Status != http.StatusOK {
		t.Errorf("the same signed body under another delivery id: %d, want 200 (a retry)", got.Status)
	}

	pay, err := s.Create(ctx(), dana, connection.Input{Name: "payments", Kind: connection.KindIncoming,
		Signature: "stripe", SignatureSecret: "whsec_test"})
	if err != nil {
		t.Fatal(err)
	}
	event := `{"id":"evt_7","type":"invoice.paid"}`
	at := time.Now()
	sm := hmac.New(sha256.New, []byte("whsec_test"))
	fmt.Fprintf(sm, "%d.%s", at.Unix(), event)
	stripeSig := fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(sm.Sum(nil)))
	paySecret := secretOf(t, pay)
	if got := s.Receive(ctx(), paySecret, post(event, "application/json", "Stripe-Signature", stripeSig)); got.Status != http.StatusAccepted {
		t.Fatalf("first event: %d %q", got.Status, got.Reason)
	}
	if got := s.Receive(ctx(), paySecret, post(event, "application/json", "Stripe-Signature", stripeSig, "Idempotency-Key", "fresh")); got.Status != http.StatusOK {
		t.Errorf("the same signed event with an id header added: %d, want 200 (a retry)", got.Status)
	}
}

// What a connection checks is changed by its owner alone: a new scheme needs
// its secret, a secret alone keeps the scheme, and "" checks none.
func TestASignatureCheckIsChangedByItsOwner(t *testing.T) {
	reset(t)
	s := receiving(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "hooks", Kind: connection.KindIncoming})
	if err != nil {
		t.Fatal(err)
	}
	github := "github"
	if _, err := s.Update(ctx(), dana, "hooks", connection.Change{Signature: &github}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a scheme without its secret: %v", err)
	}
	secret := "gh-secret"
	if c, err = s.Update(ctx(), dana, "hooks", connection.Change{Signature: &github, SignatureSecret: &secret}); err != nil || c.Signature != "github" {
		t.Fatalf("set github: %q, %v", c.Signature, err)
	}
	other := "gh-rolled"
	if c, err = s.Update(ctx(), dana, "hooks", connection.Change{SignatureSecret: &other}); err != nil || c.Signature != "github" {
		t.Fatalf("a new secret alone: %q, %v", c.Signature, err)
	}
	if _, err := s.Update(ctx(), mgmt, c.ID.String(), connection.Change{SignatureSecret: &secret}); err == nil {
		t.Fatal("management changed someone's signing secret")
	}
	hmacScheme, header := "hmac-sha256", "X-Shopify-Hmac-Sha256"
	if _, err := s.Update(ctx(), dana, "hooks", connection.Change{Signature: &hmacScheme, SignatureSecret: &secret}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("hmac without its header: %v", err)
	}
	if c, err = s.Update(ctx(), dana, "hooks", connection.Change{Signature: &hmacScheme, SignatureHeader: &header, SignatureSecret: &secret}); err != nil || c.SignatureHeader != header {
		t.Fatalf("hmac: %+v, %v", c, err)
	}
	none := ""
	if c, err = s.Update(ctx(), dana, "hooks", connection.Change{Signature: &none}); err != nil || c.Signature != "" || c.SignatureHeader != "" {
		t.Fatalf("checking none: %+v, %v", c, err)
	}
	if got := s.Receive(ctx(), secretOf(t, c), post(`{}`, "application/json")); got.Status != http.StatusAccepted {
		t.Fatalf("unchecked again, an unsigned request: %d", got.Status)
	}
	stored(t, "ops", connection.KindWebhook, "https://hooks.example.com/x", "", true)
	if _, err := s.Update(ctx(), mgmt, "ops", connection.Change{Signature: &github, SignatureSecret: &secret}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a webhook checking a signature: %v", err)
	}
}
