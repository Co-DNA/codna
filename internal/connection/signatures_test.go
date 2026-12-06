package connection

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func headers(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

// GitHub's own example, from "Validating webhook deliveries".
func TestGitHubsSignature(t *testing.T) {
	secret, body := "It's a Secret to Everybody", []byte("Hello, World!")
	good := "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	if why := verify(SignatureGitHub, nil, secret, headers("X-Hub-Signature-256", good), body, time.Now()); why != "" {
		t.Fatalf("GitHub's example was refused: %s", why)
	}
	for _, bad := range []http.Header{
		headers(),
		headers("X-Hub-Signature-256", strings.Replace(good, "757", "758", 1)),
		headers("X-Hub-Signature-256", strings.TrimPrefix(good, "sha256=")),
	} {
		if why := verify(SignatureGitHub, nil, secret, bad, body, time.Now()); why == "" {
			t.Fatalf("%v was taken", bad)
		}
	}
	if why := verify(SignatureGitHub, nil, secret, headers("X-Hub-Signature-256", good), []byte("Hello, World?"), time.Now()); why == "" {
		t.Fatal("a changed body was taken")
	}
}

// The Standard Webhooks example, from its specification's reference
// libraries; Svix's own headers carry the same.
func TestStandardWebhooksSignature(t *testing.T) {
	secret := "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	id, ts, body := "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330", []byte(`{"test": 2432232314}`)
	sig := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
	at := time.Unix(1614265330, 0)
	for _, prefix := range []string{"Webhook", "Svix"} {
		h := headers(prefix+"-Id", id, prefix+"-Timestamp", ts, prefix+"-Signature", "v1,bm9wZQ== "+sig)
		if why := verify(SignatureStandard, nil, secret, h, body, at); why != "" {
			t.Fatalf("the specification's example, as %s-*, was refused: %s", prefix, why)
		}
	}
	h := headers("Webhook-Id", id, "Webhook-Timestamp", ts, "Webhook-Signature", sig)
	if why := verify(SignatureStandard, nil, secret, h, body, at.Add(6*time.Minute)); !strings.Contains(why, "replayed") {
		t.Fatalf("six minutes late: %q, want refused as old", why)
	}
	if why := verify(SignatureStandard, nil, secret, headers("Webhook-Id", "msg_other", "Webhook-Timestamp", ts, "Webhook-Signature", sig), body, at); why == "" {
		t.Fatal("another message's id was taken")
	}
}

// Stripe signs "t.body" and may send several v1 signatures while a secret is
// rolled; a v0 is never checked.
func TestStripesSignature(t *testing.T) {
	secret, body := "whsec_test_secret", []byte(`{"id":"evt_1","type":"payment_intent.succeeded"}`)
	now := time.Unix(1_800_000_000, 0)
	sign := func(key string, at time.Time) string {
		m := hmac.New(sha256.New, []byte(key))
		fmt.Fprintf(m, "%d.%s", at.Unix(), body)
		return hex.EncodeToString(m.Sum(nil))
	}
	header := fmt.Sprintf("t=%d,v1=%s,v1=%s,v0=%s", now.Unix(), sign("whsec_old", now), sign(secret, now), sign(secret, now))
	if why := verify(SignatureStripe, nil, secret, headers("Stripe-Signature", header), body, now.Add(time.Minute)); why != "" {
		t.Fatalf("a good signature was refused: %s", why)
	}
	onlyV0 := fmt.Sprintf("t=%d,v0=%s", now.Unix(), sign(secret, now))
	if why := verify(SignatureStripe, nil, secret, headers("Stripe-Signature", onlyV0), body, now); why == "" {
		t.Fatal("a v0 signature was taken")
	}
	old := fmt.Sprintf("t=%d,v1=%s", now.Add(-10*time.Minute).Unix(), sign(secret, now.Add(-10*time.Minute)))
	if why := verify(SignatureStripe, nil, secret, headers("Stripe-Signature", old), body, now); !strings.Contains(why, "replayed") {
		t.Fatalf("ten minutes old: %q", why)
	}
	if got := stripeEventID(body); got != "evt_1" {
		t.Fatalf("event id = %q", got)
	}
}

// An HMAC in a header the owner names comes hex or base64, with sha256= or
// without, as Shopify and Typeform send it.
func TestAnHMACInANamedHeader(t *testing.T) {
	secret, body := "shpss_secret", []byte(`{"order":1}`)
	sum := mac([]byte(secret), body)
	shopify, typeform := "X-Shopify-Hmac-Sha256", "Typeform-Signature"
	for header, value := range map[string]string{
		shopify:  base64.StdEncoding.EncodeToString(sum),
		typeform: "sha256=" + base64.StdEncoding.EncodeToString(sum),
		"X-Sig":  hex.EncodeToString(sum),
	} {
		name := header
		if why := verify(SignatureHMAC, &name, secret, headers(header, value), body, time.Now()); why != "" {
			t.Fatalf("%s: %s", header, why)
		}
		if why := verify(SignatureHMAC, &name, "other", headers(header, value), body, time.Now()); why == "" {
			t.Fatalf("%s took another secret's signature", header)
		}
	}
}

// What a signature check is made with is checked when it is set.
func TestASignatureCheckIsRefusedWhatCannotWork(t *testing.T) {
	for name, c := range map[string][3]string{
		"unknown scheme":          {"slack", "", "s"},
		"hmac without a header":   {"hmac-sha256", "", "s"},
		"a header for github":     {"github", "X-Sig", "s"},
		"no secret":               {"stripe", "", ""},
		"a standard secret wrong": {"standard-webhooks", "", "whsec_not base64!"},
		"two lines":               {"github", "", "a\nb"},
	} {
		if _, _, _, err := checkSignature(c[0], c[1], c[2]); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if scheme, h, _, err := checkSignature(" HMAC-SHA256 ", "X-Shopify-Hmac-Sha256", "s"); err != nil || scheme != SignatureHMAC || h == nil {
		t.Fatalf("a good hmac check: %v", err)
	}
}
