package api

import (
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
)

// Connections (docs/adr/0023, docs/adr/0025): where automations may post.
// Management makes the instance's and switches the capabilities on; people
// make their own, when management lets them, and share them for use. A person
// sees what a script of theirs could post to now; nobody, management or the
// owner, sees a connection's URL or the value of its header again.

// connectionView is a connection as its owner or management sees it.
type connectionView struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Host        string    `json:"host"`
	HeaderName  string    `json:"header_name,omitempty"`
	Description string    `json:"description"`
	Example     string    `json:"example"`
	Enabled     bool      `json:"enabled"`
	// Ref is how a script names it, from where whoever asked stands.
	Ref       string    `json:"ref"`
	Call      string    `json:"call"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Owner is whose it is; absent for the instance's.
	Owner *connectionOwnerView `json:"owner,omitempty"`
	// Shared is who else may use it, for its owner and management.
	Shared []connectionGrantView `json:"shared,omitempty"`
	// Deliveries is how its posts have gone, in a list or one read; for an
	// incoming connection, how many requests it took and refused.
	Deliveries *healthView `json:"deliveries,omitempty"`
	// Address is where other apps send to an incoming connection, for its
	// owner alone (adr/0027).
	Address string `json:"address,omitempty"`
	// Signature is what an incoming connection checks requests with, and
	// SignatureHeader its header, for hmac-sha256; never the secret.
	Signature       string `json:"signature,omitempty"`
	SignatureHeader string `json:"signature_header,omitempty"`
	// Methods are what scripts may send an API connection (adr/0028), and
	// PlainHeaders what goes with every read and call.
	Methods      []string          `json:"methods"`
	PlainHeaders map[string]string `json:"plain_headers"`
	// A connection that signs in with OAuth (adr/0032): through which app,
	// for which scopes, as whose account, and why it needs signing in again.
	OAuthApp    string   `json:"oauth_app,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
	SignedInAs  string   `json:"signed_in_as,omitempty"`
	NeedsSignIn string   `json:"needs_sign_in,omitempty"`
}

type connectionOwnerView struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Name  string    `json:"name"`
	// Left is true once they are deactivated: the connection has stopped.
	Left bool `json:"left"`
}

// connectionGrantView is someone a connection is shared with: a person by email, a
// group as group:slug.
type connectionGrantView struct {
	Type     domain.PrincipalType `json:"type"`
	ID       uuid.UUID            `json:"id"`
	Ref      string               `json:"ref"`
	Name     string               `json:"name"`
	Everyone bool                 `json:"everyone,omitempty"`
	// Permission is see, its data in pages, or use, by scripts as well
	// (docs/adr/0038).
	Permission string    `json:"permission"`
	At         time.Time `json:"at"`
}

func viewConnection(c connection.Connection) connectionView {
	v := connectionView{
		ID: c.ID, Name: c.Name, Kind: c.Kind, Host: c.Host, HeaderName: c.HeaderName,
		Description: c.Description, Example: c.Example, Enabled: c.Enabled, Ref: c.Ref, Call: c.Call(),
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Address: c.Address,
		Signature: c.Signature, SignatureHeader: c.SignatureHeader,
		Methods: c.Methods, PlainHeaders: c.PlainHeaders,
		OAuthApp: c.OAuthApp, SignedInAs: c.OAuthAccount, NeedsSignIn: c.NeedsSignIn,
	}
	if c.OAuthAppID != nil {
		v.Scopes = c.OAuthScopes
	}
	if v.Methods == nil {
		v.Methods = []string{}
	}
	if v.PlainHeaders == nil {
		v.PlainHeaders = map[string]string{}
	}
	if c.Owner != nil {
		v.Owner = &connectionOwnerView{ID: c.Owner.ID, Email: c.Owner.Email, Name: c.Owner.Name, Left: !c.Owner.Active}
	}
	if c.Shared != nil {
		v.Shared = make([]connectionGrantView, 0, len(c.Shared))
		for _, g := range c.Shared {
			v.Shared = append(v.Shared, connectionGrantView{
				Type: g.Type, ID: g.ID, Ref: g.Ref(), Name: g.Name, Everyone: g.Everyone, Permission: g.Permission, At: g.At,
			})
		}
	}
	return v
}

// healthView is how a connection's posts have gone: counts since a time, and
// the last that landed and the last that failed. Never what was posted.
type healthView struct {
	Since           time.Time  `json:"since"`
	Delivered       int        `json:"delivered"`
	Failed          int        `json:"failed"`
	Queued          int        `json:"queued"`
	LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty"`
	LastFailedAt    *time.Time `json:"last_failed_at,omitempty"`
	LastFailure     string     `json:"last_failure,omitempty"`
	Failing         bool       `json:"failing"`
	// An incoming connection's: requests taken and refused, and when it
	// last took one.
	Received       int        `json:"received,omitempty"`
	Refused        int        `json:"refused,omitempty"`
	LastReceivedAt *time.Time `json:"last_received_at,omitempty"`
}

func viewHealth(h connection.Health) *healthView {
	return &healthView{
		Since: h.Since, Delivered: h.Delivered, Failed: h.Failed, Queued: h.Queued,
		LastDeliveredAt: h.LastDeliveredAt, LastFailedAt: h.LastFailedAt, LastFailure: h.LastFailure,
		Failing: h.Failing(), Received: h.Received, Refused: h.Refused, LastReceivedAt: h.LastReceivedAt,
	}
}

// reachView is a connection as a person writing a script sees it: its name
// is how the script names it, and its owner whose it is, when a person's.
type reachView struct {
	Name        string `json:"name"`
	Owner       string `json:"owner,omitempty"`
	Kind        string `json:"kind"`
	Host        string `json:"host"`
	Description string `json:"description"`
	Example     string `json:"example"`
	Call        string `json:"call"`
	// Methods are what a script may send it with actions.call (adr/0028).
	Methods []string `json:"methods,omitempty"`
}

func (s *Server) connectionsOn(w http.ResponseWriter, r *http.Request) bool {
	if s.connections == nil {
		s.fail(w, r, domain.Invalid("connections are not enabled on this server"))
		return false
	}
	return true
}

// handleReach answers what a person's automations may reach: the capabilities
// switched on, and the connections they could post to now.
func (s *Server) handleReach(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	caps, err := s.connections.Capabilities(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.connections.List(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]reachView, 0, len(list))
	for _, c := range list {
		v := reachView{
			Name: c.Ref, Kind: c.Kind, Host: c.Host, Description: c.Description,
			Example: c.Example, Call: c.Call(), Methods: c.Methods,
		}
		if c.Owner != nil {
			v.Owner = c.Owner.Email
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps, "connections": out})
}

func (s *Server) handleAutomationCapabilities(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	caps, err := s.connections.Capabilities(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}

// handleSetAutomationCapabilities switches each capability given, and leaves
// the rest.
func (s *Server) handleSetAutomationCapabilities(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		Connections *bool `json:"connections"`
		Email       *bool `json:"email"`
		Model       *bool `json:"model"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	var caps connection.Capabilities
	set := func(name string, on *bool) error {
		if on == nil {
			return nil
		}
		var err error
		caps, err = s.connections.SetCapability(r.Context(), actor, name, *on)
		return err
	}
	for _, c := range []struct {
		name string
		on   *bool
	}{{connection.CapConnections, req.Connections}, {connection.CapEmail, req.Email}, {connection.CapModel, req.Model}} {
		if err := set(c.name, c.on); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.Connections == nil && req.Email == nil && req.Model == nil {
		s.fail(w, r, domain.Invalid("say which to switch: connections, email or model"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}

func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	list, err := s.connections.List(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	health, err := s.connections.Health(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]connectionView, 0, len(list))
	for _, c := range list {
		v := viewConnection(c)
		v.Deliveries = viewHealth(health[c.ID])
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": out})
}

func (s *Server) handleCreateConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		URL         string `json:"url"`
		HeaderName  string `json:"header_name"`
		HeaderValue string `json:"header_value"`
		Description string `json:"description"`
		Example     string `json:"example"`
		Enabled     *bool  `json:"enabled"`
		// An incoming connection's signature check (adr/0027).
		Signature       string `json:"signature"`
		SignatureHeader string `json:"signature_header"`
		SignatureSecret string `json:"signature_secret"`
		// An API connection's (adr/0028).
		Methods      []string          `json:"methods"`
		PlainHeaders map[string]string `json:"plain_headers"`
		// One that signs in through an app, asking for scopes (adr/0032).
		OAuthApp string   `json:"oauth_app"`
		Scopes   []string `json:"scopes"`
		// A Jira connection's account and API token (adr/0047); its url
		// is the site.
		Email string `json:"email"`
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.connections.Create(r.Context(), ActorFrom(r.Context()), connection.Input{
		Name: req.Name, Kind: req.Kind, URL: req.URL, HeaderName: req.HeaderName,
		HeaderValue: req.HeaderValue, Description: req.Description, Example: req.Example,
		Enabled: req.Enabled, Signature: req.Signature, SignatureHeader: req.SignatureHeader,
		SignatureSecret: req.SignatureSecret, Methods: req.Methods, PlainHeaders: req.PlainHeaders,
		OAuthApp: req.OAuthApp, Scopes: req.Scopes, Email: req.Email, Token: req.Token,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"connection": viewConnection(c)})
}

func (s *Server) handleGetConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	c, err := s.connections.Get(r.Context(), actor, r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	health, err := s.connections.Health(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := viewConnection(c)
	v.Deliveries = viewHealth(health[c.ID])
	writeJSON(w, http.StatusOK, map[string]any{"connection": v})
}

func (s *Server) handleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		URL         *string `json:"url"`
		HeaderName  *string `json:"header_name"`
		HeaderValue *string `json:"header_value"`
		NoHeader    bool    `json:"no_header"`
		Description *string `json:"description"`
		Example     *string `json:"example"`
		Enabled     *bool   `json:"enabled"`
		// An incoming connection's signature check: "" checks none.
		Signature       *string `json:"signature"`
		SignatureHeader *string `json:"signature_header"`
		SignatureSecret *string `json:"signature_secret"`
		// An API connection's: given, each replaces what it has.
		Methods      *[]string          `json:"methods"`
		PlainHeaders *map[string]string `json:"plain_headers"`
		// A signed-in one's scopes; it then needs signing in again.
		Scopes *[]string `json:"scopes"`
		// A Jira connection's account or API token; either alone keeps
		// the other.
		Email *string `json:"email"`
		Token *string `json:"token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.connections.Update(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"), connection.Change{
		URL: req.URL, HeaderName: req.HeaderName, HeaderValue: req.HeaderValue, NoHeader: req.NoHeader,
		Description: req.Description, Example: req.Example, Enabled: req.Enabled,
		Signature: req.Signature, SignatureHeader: req.SignatureHeader, SignatureSecret: req.SignatureSecret,
		Methods: req.Methods, PlainHeaders: req.PlainHeaders, Scopes: req.Scopes,
		Email: req.Email, Token: req.Token,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": viewConnection(c)})
}

func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	if err := s.connections.Delete(r.Context(), ActorFrom(r.Context()), r.PathValue("ref")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTestConnection sends one post to a connection now, and answers
// whether it landed and what was sent, and for a Claude routine the run it
// started.
func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	res, err := s.connections.Test(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"delivered": res.Delivered, "reason": res.Reason, "sent": res.Sent}
	if res.Link != "" {
		out["link"] = res.Link
	}
	if res.SignedInAs != "" {
		out["signed_in_as"] = res.SignedInAs
	}
	writeJSON(w, http.StatusOK, out)
}

// handleConnectionUses answers what uses a connection -- how many automations,
// how many switched on, and whose -- so whoever removes it knows who will be
// refused. Never what the automations are called or say.
func (s *Server) handleConnectionUses(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	u, err := s.connections.Uses(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type ownerView struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		Email       string    `json:"email"`
		Automations int       `json:"automations"`
		Enabled     int       `json:"enabled"`
	}
	owners := make([]ownerView, 0, len(u.Owners))
	for _, o := range u.Owners {
		owners = append(owners, ownerView{ID: o.ID, Name: o.Name, Email: o.Email, Automations: o.Automations, Enabled: o.Enabled})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"since": u.Since, "automations": u.Automations, "enabled": u.Enabled, "owners": owners,
		// How many pages hold its data (docs/adr/0038).
		"pages": u.Pages,
	})
}

// handleYourConnections answers a person's Connections page: their own, with
// who each is shared with and how its posts went; those shared with them; the
// instance's; and what management lets them make.
func (s *Server) handleYourConnections(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	yours, err := s.connections.Yours(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	health, err := s.connections.Health(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views := func(list []connection.Connection, withHealth bool) []connectionView {
		out := make([]connectionView, 0, len(list))
		for _, c := range list {
			v := viewConnection(c)
			if withHealth {
				v.Deliveries = viewHealth(health[c.ID])
			}
			out = append(out, v)
		}
		return out
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"own": views(yours.Own, true), "shared": views(yours.Shared, false), "instance": views(yours.Instance, false),
		"policy": policyView(yours.Policy), "posting": yours.Posting,
	})
}

// handleShareConnection lets a person or a group see the data of one of the
// caller's connections, or use it as well (docs/adr/0038).
func (s *Server) handleShareConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		With string `json:"with"`
		// Permission is see or use; use when not given.
		Permission string `json:"permission"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	if _, err := s.connections.Share(r.Context(), actor, r.PathValue("ref"), req.With, req.Permission); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.connections.Get(r.Context(), actor, r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": viewConnection(c)})
}

// handleUnshareConnection stops a person or a group using one.
func (s *Server) handleUnshareConnection(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		With string `json:"with"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	if err := s.connections.Unshare(r.Context(), actor, r.PathValue("ref"), req.With); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.connections.Get(r.Context(), actor, r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": viewConnection(c)})
}

type connectionPolicyView struct {
	Members bool     `json:"members"`
	Hosts   []string `json:"hosts"`
}

func policyView(p connection.Policy) connectionPolicyView {
	return connectionPolicyView{Members: p.Members, Hosts: p.Hosts}
}

func (s *Server) handleConnectionPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	p, err := s.connections.Policy(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": policyView(p)})
}

// handleSetConnectionPolicy says whether members make their own connections,
// and which hosts theirs may point at.
func (s *Server) handleSetConnectionPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req struct {
		Members *bool     `json:"members"`
		Hosts   *[]string `json:"hosts"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.connections.SetPolicy(r.Context(), ActorFrom(r.Context()), connection.PolicyChange{
		Members: req.Members, Hosts: req.Hosts,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": policyView(p)})
}

// handleNewAddress gives an incoming connection a new address; the old one
// stops at once (adr/0027).
func (s *Server) handleNewAddress(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	c, err := s.connections.NewAddress(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": viewConnection(c)})
}

// handleConnectionRequests answers what an incoming connection was sent
// lately, for its owner (adr/0027).
func (s *Server) handleConnectionRequests(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	list, err := s.connections.Requests(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"), int(intParam(r, "limit", connection.MaxRequestsShown)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": list, "kept_days": int(connection.RequestsKept.Hours() / 24)})
}

/* --------------------------------------------- signing in with OAuth (0032) -- */

// handleOAuthApps answers the instance's sign-in apps: in full for
// management, with the redirect address to register; for a person, what
// they may sign in with.
func (s *Server) handleOAuthApps(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	apps, err := s.connections.Apps(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps, "redirect_url": s.connections.RedirectURL()})
}

type oauthAppRequest struct {
	Name         string    `json:"name"`
	Provider     string    `json:"provider"`
	ClientID     *string   `json:"client_id"`
	Secret       *string   `json:"secret"`
	Tenant       *string   `json:"tenant"`
	AuthorizeURL *string   `json:"authorize_url"`
	TokenURL     *string   `json:"token_url"`
	RevokeURL    *string   `json:"revoke_url"`
	Scopes       *[]string `json:"scopes"`
}

func (s *Server) handleCreateOAuthApp(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req oauthAppRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	in := connection.AppInput{Name: req.Name, Provider: req.Provider, ClientID: deref(req.ClientID), Secret: deref(req.Secret),
		Tenant: deref(req.Tenant), AuthorizeURL: deref(req.AuthorizeURL), TokenURL: deref(req.TokenURL), RevokeURL: deref(req.RevokeURL)}
	if req.Scopes != nil {
		in.Scopes = *req.Scopes
	}
	app, err := s.connections.CreateApp(r.Context(), ActorFrom(r.Context()), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"app": app, "redirect_url": s.connections.RedirectURL()})
}

func (s *Server) handleUpdateOAuthApp(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	var req oauthAppRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	app, err := s.connections.UpdateApp(r.Context(), ActorFrom(r.Context()), r.PathValue("name"), connection.AppChange{
		ClientID: req.ClientID, Secret: req.Secret, Tenant: req.Tenant, AuthorizeURL: req.AuthorizeURL,
		TokenURL: req.TokenURL, RevokeURL: req.RevokeURL, Scopes: req.Scopes,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
}

func (s *Server) handleDeleteOAuthApp(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	if err := s.connections.DeleteApp(r.Context(), ActorFrom(r.Context()), r.PathValue("name")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleStartSignIn sends the person to the provider to sign a connection of
// theirs in: the web UI navigates here.
func (s *Server) handleStartSignIn(w http.ResponseWriter, r *http.Request) {
	if !s.connectionsOn(w, r) {
		return
	}
	to, err := s.connections.StartSignIn(r.Context(), ActorFrom(r.Context()), r.PathValue("ref"))
	if err != nil {
		http.Redirect(w, r, "/connections?oauth_error="+url.QueryEscape(domain.Message(err)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// OAuthRoutes answers where a provider sends a person back,
// connection.CallbackPath, outside /api: it is the address registered with
// the provider. Signed in by their session, as the web UI is.
func (s *Server) OAuthRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+connection.CallbackPath, s.handleOAuthCallback)
	return chain(mux, recoverPanic(s.log), requestID, requestLogger(s.log), s.authenticate)
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	actor := ActorFrom(r.Context())
	if actor.ID == (domain.Actor{}).ID || s.connections == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	back := func(key, value string) {
		http.Redirect(w, r, "/connections?"+key+"="+url.QueryEscape(value), http.StatusSeeOther)
	}
	if e := q.Get("error"); e != "" {
		why := e
		if d := q.Get("error_description"); d != "" {
			why += ": " + d
		}
		back("oauth_error", "the provider did not sign it in: "+why)
		return
	}
	c, err := s.connections.FinishSignIn(r.Context(), actor, q.Get("state"), q.Get("code"))
	if err != nil {
		back("oauth_error", domain.Message(err))
		return
	}
	back("signed_in", c.Name)
}
