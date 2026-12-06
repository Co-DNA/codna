package connection

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Signatures an incoming connection may check (docs/adr/0027): who sent a
// request, shown by an HMAC made with a secret its app and the owner share.
// Each scheme is the one apps of that kind sign with; the address is still
// the credential, and the signature a second one, which a leaked address
// does not carry.
const (
	// SignatureGitHub is X-Hub-Signature-256: sha256= and the hex HMAC of the
	// body.
	SignatureGitHub = "github"
	// SignatureStripe is Stripe-Signature: t=<unix time>,v1=<hex HMAC of
	// "t.body">, the secret its whsec_ string as it is.
	SignatureStripe = "stripe"
	// SignatureStandard is Standard Webhooks (Resend, Clerk, Svix and
	// others): webhook-id, webhook-timestamp and webhook-signature, which
	// holds v1,<base64 HMAC of "id.timestamp.body">, the secret base64 after
	// whsec_. Svix's own svix-* headers are the same.
	SignatureStandard = "standard-webhooks"
	// SignatureHMAC is the HMAC of the body in a header the owner names, in
	// hex or base64, with or without sha256= (Shopify, Typeform and others).
	SignatureHMAC = "hmac-sha256"
)

// signatureTolerance is how old a signed time may be, where a scheme signs
// one: a request replayed later is refused.
const signatureTolerance = 5 * time.Minute

// maxSignatureSecret is the most a signing secret may be.
const maxSignatureSecret = 4 << 10

// SignatureSchemes names each, as people choose one.
var SignatureSchemes = map[string]string{
	SignatureGitHub:   "GitHub",
	SignatureStripe:   "Stripe",
	SignatureStandard: "Standard Webhooks",
	SignatureHMAC:     "an HMAC-SHA256 header",
}

// checkSignature answers the scheme, header and secret an incoming connection
// is to check, or why they will not do.
func checkSignature(scheme, header, secret string) (string, *string, string, error) {
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	header, secret = strings.TrimSpace(header), strings.TrimSpace(secret)
	if _, ok := SignatureSchemes[scheme]; !ok {
		return "", nil, "", domain.Invalid("%q is not a signature CoDNA checks: github, stripe, standard-webhooks or hmac-sha256", scheme)
	}
	var h *string
	switch {
	case scheme == SignatureHMAC && header == "":
		return "", nil, "", domain.Invalid("an HMAC-SHA256 signature needs the header it comes in, such as X-Shopify-Hmac-Sha256")
	case scheme == SignatureHMAC && !headerRe.MatchString(header):
		return "", nil, "", domain.Invalid("%q is not a header's name", header)
	case scheme == SignatureHMAC:
		h = &header
	case header != "":
		return "", nil, "", domain.Invalid("%s signs in its own header; name one only for hmac-sha256", SignatureSchemes[scheme])
	}
	if secret == "" {
		return "", nil, "", domain.Invalid("a signature is checked with the secret the app gives: paste it")
	}
	if len(secret) > maxSignatureSecret || strings.ContainsAny(secret, "\r\n") {
		return "", nil, "", domain.Invalid("a signing secret is one line of at most %d KB", maxSignatureSecret>>10)
	}
	if scheme == SignatureStandard {
		if _, err := standardKey(secret); err != nil {
			return "", nil, "", domain.Invalid("a Standard Webhooks secret is whsec_ and base64, as the app shows it")
		}
	}
	return scheme, h, secret, nil
}

// signatureHeaders are the headers a scheme signs in, which a script is not
// given.
func signatureHeaders(scheme string, header *string) []string {
	switch scheme {
	case SignatureGitHub:
		return []string{"x-hub-signature-256", "x-hub-signature"}
	case SignatureStripe:
		return []string{"stripe-signature"}
	case SignatureStandard:
		return []string{"webhook-signature", "svix-signature"}
	case SignatureHMAC:
		if header != nil {
			return []string{strings.ToLower(*header)}
		}
	}
	return nil
}

// verify says why a request's signature does not show it came from the app
// holding secret, or "" when it does.
func verify(scheme string, header *string, secret string, h http.Header, body []byte, now time.Time) string {
	switch scheme {
	case SignatureGitHub:
		got := strings.TrimSpace(h.Get("X-Hub-Signature-256"))
		if got == "" {
			return "no X-Hub-Signature-256 header: give the webhook its secret in GitHub"
		}
		sig, ok := strings.CutPrefix(got, "sha256=")
		want := mac([]byte(secret), body)
		if decoded, err := hex.DecodeString(sig); ok && err == nil && hmac.Equal(decoded, want) {
			return ""
		}
		return "its X-Hub-Signature-256 does not match the secret"

	case SignatureStripe:
		got := h.Get("Stripe-Signature")
		if got == "" {
			return "no Stripe-Signature header"
		}
		var t string
		var sigs []string
		for _, part := range strings.Split(got, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch k {
			case "t":
				t = v
			case "v1":
				sigs = append(sigs, v)
			}
		}
		if reason := fresh(t, now); reason != "" {
			return reason
		}
		want := mac([]byte(secret), append([]byte(t+"."), body...))
		for _, sig := range sigs {
			if decoded, err := hex.DecodeString(sig); err == nil && hmac.Equal(decoded, want) {
				return ""
			}
		}
		return "its Stripe-Signature does not match the secret"

	case SignatureStandard:
		id, ts, sigs := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp"), h.Get("Webhook-Signature")
		if sigs == "" {
			id, ts, sigs = h.Get("Svix-Id"), h.Get("Svix-Timestamp"), h.Get("Svix-Signature")
		}
		if sigs == "" || id == "" {
			return "no webhook-id and webhook-signature headers"
		}
		if reason := fresh(ts, now); reason != "" {
			return reason
		}
		key, err := standardKey(secret)
		if err != nil {
			return "its secret is not a Standard Webhooks secret"
		}
		want := mac(key, append([]byte(id+"."+ts+"."), body...))
		for _, sig := range strings.Fields(sigs) {
			version, value, _ := strings.Cut(sig, ",")
			if version != "v1" {
				continue
			}
			if decoded, err := base64.StdEncoding.DecodeString(value); err == nil && hmac.Equal(decoded, want) {
				return ""
			}
		}
		return "its webhook-signature does not match the secret"

	case SignatureHMAC:
		if header == nil {
			return "no header is named to check"
		}
		got := strings.TrimSpace(h.Get(*header))
		if got == "" {
			return fmt.Sprintf("no %s header", *header)
		}
		if len(got) > 7 && strings.EqualFold(got[:7], "sha256=") {
			got = got[7:]
		}
		want := mac([]byte(secret), body)
		for _, decode := range []func(string) ([]byte, error){
			hex.DecodeString, base64.StdEncoding.DecodeString, base64.RawStdEncoding.DecodeString,
			base64.URLEncoding.DecodeString, base64.RawURLEncoding.DecodeString,
		} {
			if decoded, err := decode(got); err == nil && hmac.Equal(decoded, want) {
				return ""
			}
		}
		return fmt.Sprintf("its %s does not match the secret", *header)
	}
	return "it checks a signature CoDNA does not know"
}

// fresh says why a signed unix time is too far from now, or "".
func fresh(unix string, now time.Time) string {
	t, err := strconv.ParseInt(strings.TrimSpace(unix), 10, 64)
	if err != nil {
		return "its signature has no time"
	}
	off := now.Sub(time.Unix(t, 0))
	if math.Abs(off.Seconds()) > signatureTolerance.Seconds() {
		return fmt.Sprintf("signed %s from now: more than %d minutes, so it may be replayed", off.Round(time.Second).Abs(), int(signatureTolerance.Minutes()))
	}
	return ""
}

// standardKey is a Standard Webhooks secret's key: the base64 after whsec_.
func standardKey(secret string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err == nil && len(key) == 0 {
		err = fmt.Errorf("empty key")
	}
	return key, err
}

func mac(key, message []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(message)
	return m.Sum(nil)
}

// stripeEventID is a Stripe event's id, which its every retry carries: the
// delivery id of a request to a connection that checks Stripe's signature.
// deliveryID is what tells a retry of a delivery from a new one, or nil when
// nothing does. On a signed connection it is only what the signature covers:
// the id Standard Webhooks sign, Stripe's event id in the body, and for
// GitHub and a plain HMAC, which sign the body alone, the body itself. An id
// header the signature leaves out could be changed by whoever replays a
// signed request, to have it taken again. An unsigned connection takes the
// first delivery header it is sent.
func deliveryID(scheme string, h http.Header, body []byte) *string {
	id := ""
	switch scheme {
	case SignatureStandard:
		if h.Get("Webhook-Signature") != "" {
			id = h.Get("Webhook-Id")
		} else {
			id = h.Get("Svix-Id")
		}
	case SignatureStripe:
		id = stripeEventID(body)
		if id == "" {
			id = bodyID(body)
		}
	case SignatureGitHub, SignatureHMAC:
		id = bodyID(body)
	case "":
		for _, name := range deliveryHeaders {
			if id = h.Get(name); strings.TrimSpace(id) != "" {
				break
			}
		}
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil
	}
	id = domain.CutText(id, 200)
	return &id
}

// bodyID names a delivery by its body.
func bodyID(body []byte) string {
	sum := sha256.Sum256(body)
	return "body:" + hex.EncodeToString(sum[:])
}

func stripeEventID(body []byte) string {
	var event struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &event) != nil || !strings.HasPrefix(event.ID, "evt_") {
		return ""
	}
	return event.ID
}

// signing is what a change makes an incoming connection check: the scheme,
// header and secret given over the ones it has.
func (s *Service) signing(row sqlcgen.Connection, ch Change) (sqlcgen.SetConnectionSignatureParams, error) {
	out := sqlcgen.SetConnectionSignatureParams{ID: row.ID}
	if ch.Signature != nil && strings.TrimSpace(*ch.Signature) == "" {
		if ch.SignatureHeader != nil || ch.SignatureSecret != nil {
			return out, domain.Invalid("a header or secret is for a signature it checks; it is being told to check none")
		}
		return out, nil // checks none
	}
	scheme, header := "", ""
	if row.Signature != nil {
		scheme = *row.Signature
	}
	if row.SignatureHeader != nil {
		header = *row.SignatureHeader
	}
	changedScheme := ch.Signature != nil && strings.ToLower(strings.TrimSpace(*ch.Signature)) != scheme
	if ch.Signature != nil {
		scheme = *ch.Signature
	}
	if ch.SignatureHeader != nil {
		header = *ch.SignatureHeader
	}
	if scheme == "" {
		return out, domain.Invalid("say which signature it checks: github, stripe, standard-webhooks or hmac-sha256")
	}
	if ch.SignatureSecret == nil {
		if changedScheme || row.SignatureSealed == nil {
			return out, domain.Invalid("a signature is checked with the secret the app gives: paste it")
		}
		// The secret it has, checked with the scheme and header given.
		next, h, _, err := checkSignature(scheme, header, "kept")
		if err != nil {
			return out, err
		}
		out.Signature, out.SignatureHeader, out.SignatureSealed = &next, h, row.SignatureSealed
		return out, nil
	}
	next, h, secret, err := checkSignature(scheme, header, *ch.SignatureSecret)
	if err != nil {
		return out, err
	}
	sealed, err := s.seal(secret)
	if err != nil {
		return out, err
	}
	out.Signature, out.SignatureHeader, out.SignatureSealed = &next, h, sealed
	return out, nil
}
