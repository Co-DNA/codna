package connection

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Media links (docs/adr/0055): a call may carry links to recordings. Its
// script was given a stand-in for each (codna.mediaLink), and the call is
// kept with the stand-ins. The links are made only as the call is made, each
// with a token of which only a hash is kept, and put in their stand-ins'
// place in what is sent. Nothing kept holds a working link.

// MediaPath is where a media link is answered.
const MediaPath = "/media/"

// MediaLink is one link a call carries: the stand-in its script was given,
// the page whose recording it links to, and for how many seconds, from when
// the call is made.
type MediaLink struct {
	Mark     string    `json:"mark"`
	Document uuid.UUID `json:"document"`
	Address  string    `json:"address"`
	Seconds  int       `json:"seconds"`
}

// HashMediaToken is how a link's token is kept, and looked up.
func HashMediaToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// made are the tokens one attempt at a call made, each with its stand-in.
type made map[string]string

// hide puts the stand-ins in place of the tokens in what an API answered, so
// that an answer that echoes a link, however it writes it, keeps no working
// one in the call's record or its next step. A token is base64url, which no
// JSON or URL escaping changes.
func (m made) hide(raw []byte) []byte {
	for token, mark := range m {
		raw = bytes.ReplaceAll(raw, []byte(token), []byte(mark))
	}
	return raw
}

// withLinks makes the links a call carries, for this attempt at it, and
// answers what it sends with each in its stand-in's place: the body, and the
// query. A call tried again makes new links.
func (d *Deliverer) withLinks(ctx context.Context, c sqlcgen.AutomationDelivery, payload json.RawMessage, path string) (json.RawMessage, string, made, *failure) {
	if len(c.Media) == 0 || string(c.Media) == "null" {
		return payload, path, nil, nil
	}
	var links []MediaLink
	if err := json.Unmarshal(c.Media, &links); err != nil {
		return nil, "", nil, &failure{reason: "its media links could not be read"}
	}
	if len(links) == 0 {
		return payload, path, nil, nil
	}
	base := strings.TrimRight(d.svc.publicURL, "/")
	if base == "" {
		return nil, "", nil, &failure{reason: "this instance has no public address, so it cannot make a media link"}
	}
	out := made{}
	for _, l := range links {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, "", nil, &failure{reason: "could not make a media link", retry: true}
		}
		token := base64.RawURLEncoding.EncodeToString(raw)
		if err := d.store.CreateMediaLink(ctx, sqlcgen.CreateMediaLinkParams{
			ID: domain.NewID(), TokenHash: HashMediaToken(token), DocumentID: l.Document,
			AutomationID: c.AutomationID, RunID: c.RunID, DeliveryID: c.ID, Connection: c.Connection,
			ExpiresAt: time.Now().Add(time.Duration(l.Seconds) * time.Second),
		}); err != nil {
			return nil, "", nil, &failure{reason: fmt.Sprintf("could not make a media link: %v", err), retry: true}
		}
		link := base + MediaPath + token
		out[token] = l.Mark
		payload = bytes.ReplaceAll(payload, []byte(l.Mark), []byte(link))
		// In the query, written as a query writes it.
		if p, query, ok := strings.Cut(path, "?"); ok {
			path = p + "?" + strings.ReplaceAll(query, l.Mark, url.QueryEscape(link))
		}
	}
	return payload, path, out, nil
}

// Linked is what a media link's token is for, once found: the link, so its
// uses are kept, and the page and whose run made it. Usable says it may still
// be used, and Why why not.
type Linked struct {
	ID       uuid.UUID
	Document uuid.UUID
	Owner    uuid.UUID
	Usable   bool
	Why      string
}

// MediaLinkFor finds the link a token is for: domain.ErrNotFound when there
// is none. One that has run out, or whose instance has switched connections
// off since, is found but not Usable.
func (s *Service) MediaLinkFor(ctx context.Context, token string) (Linked, error) {
	if token == "" || len(token) > 128 {
		return Linked{}, domain.ErrNotFound
	}
	row, err := s.store.MediaLinkByHash(ctx, HashMediaToken(token))
	if err != nil {
		return Linked{}, domain.ErrNotFound
	}
	l := Linked{ID: row.ID, Document: row.DocumentID, Owner: row.OwnerID, Usable: true}
	if !time.Now().Before(row.ExpiresAt) {
		l.Usable, l.Why = false, "expired"
		return l, nil
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Linked{}, err
	}
	if !caps.Connections {
		l.Usable, l.Why = false, "connections are switched off"
	}
	return l, nil
}

// UsedMediaLink keeps one use of a link as it arrives, for its run's record:
// which range was asked for and from where. It answers the use's id, for
// AnsweredMediaLink once the answer is given.
func (s *Service) UsedMediaLink(ctx context.Context, link uuid.UUID, rangeAsked string, address string) (uuid.UUID, error) {
	var asked, from *string
	if rangeAsked = strings.TrimSpace(rangeAsked); rangeAsked != "" {
		if len(rangeAsked) > 100 {
			rangeAsked = rangeAsked[:100]
		}
		asked = &rangeAsked
	}
	if address = strings.TrimSpace(address); address != "" {
		if len(address) > 64 {
			address = address[:64]
		}
		from = &address
	}
	id := domain.NewID()
	return id, s.store.AddMediaLinkUse(ctx, sqlcgen.AddMediaLinkUseParams{
		ID: id, LinkID: link, RangeAsked: asked, Status: 0, Address: from,
	})
}

// AnsweredMediaLink says how a use was answered.
func (s *Service) AnsweredMediaLink(ctx context.Context, use uuid.UUID, status int) error {
	return s.store.AnsweredMediaLinkUse(ctx, sqlcgen.AnsweredMediaLinkUseParams{ID: use, Status: int32(status)})
}
