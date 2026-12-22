package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// OIDC clients: the apps that sign their users in through Authelia. Every
// Administrator manages them. The Client secret is only ever in the answer that
// made it: what is stored is its hash.

// maxCallbacks is far above what an app needs (Immich: 3).
const maxCallbacks = 20

type oidcClientView struct {
	*store.OIDCClient
	Domain string `json:"domain"` // "" once the domain is removed
	// Issuer is the address the app finds the portal at.
	Issuer   string        `json:"issuer"`
	Warnings []oidcWarning `json:"warnings"`
}

// oidcClientViews describes clients as the API returns them.
func (s *Server) oidcClientViews(ctx context.Context, rc *reqCtx, clients ...*store.OIDCClient) ([]oidcClientView, error) {
	domains, err := s.Store.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	warnings, err := s.newOIDCWarner(ctx)
	if err != nil {
		return nil, err
	}
	out := []oidcClientView{}
	for _, c := range clients {
		v := oidcClientView{OIDCClient: c, Warnings: warnings.of(c)}
		for _, d := range domains {
			if c.DomainID != nil && *c.DomainID == d.ID {
				v.Domain, v.Issuer = d.Name, "https://"+rc.settings.AuthSubdomain+"."+d.Name
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) handleOIDCClientList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	clients, err := s.Store.ListOIDCClients(r.Context())
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(r.Context(), rc, clients...)
	if err != nil {
		return err
	}
	return ok(w, views)
}

func (s *Server) handleOIDCClientGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	c, err := s.Store.GetOIDCClient(r.Context(), id)
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(r.Context(), rc, c)
	if err != nil {
		return err
	}
	return ok(w, views[0])
}

// callbackAddresses checks the Callback addresses of a request.
func callbackAddresses(in []string) ([]string, error) {
	const field = "callback_addresses"
	var out []string
	for _, a := range in {
		a = strings.TrimSpace(a)
		if err := validate.CallbackAddress(a); err != nil {
			return nil, fieldError(field, strconv.Quote(a)+" "+err.Error())
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	switch {
	case len(out) == 0:
		return nil, fieldError(field, "at least one is required")
	case len(out) > maxCallbacks:
		return nil, fieldError(field, "at most "+strconv.Itoa(maxCallbacks)+" are accepted")
	}
	return out, nil
}

// oidcClientFields are what the creation of a client and its general update
// both set. An option left out stays as it is. A field added here is also added
// to applyTo, which checks it, and to oidcClientValues, for the audit log.
type oidcClientFields struct {
	Name string `json:"name"`
	// DomainID: a new client without one gets that of its route.
	DomainID *int64 `json:"domain_id"`
	// RouteID is the route that serves the app; null for none. An update without
	// it keeps the link.
	RouteID optionalID `json:"route_id"`
	// Auth and AllowList are who may sign in: any User ("authelia"), or
	// "restricted" to an Allow-list, as for a route. An update without them keeps
	// the access.
	Auth      string            `json:"auth"`
	AllowList *allowListRequest `json:"allow_list"`
	oidcOptionFields
}

type oidcOptionFields struct {
	PKCE          *bool   `json:"pkce"`
	IDTokenClaims *bool   `json:"id_token_claims"`
	RefreshTokens *bool   `json:"refresh_tokens"`
	SecretMethod  *string `json:"secret_method"`
}

// defaultOptions are those of a new client.
func defaultOptions(public bool) store.OIDCClientOptions {
	if public {
		return store.OIDCClientOptions{PKCE: true}
	}
	return store.OIDCClientOptions{PKCE: true, SecretMethod: authelia.SecretMethods[0]}
}

// setIf sets *to when the request has a value.
func setIf[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}

// applyTo sets the options on c, once checked. A Public client has no secret
// to send and always uses PKCE, whatever is asked.
func (f oidcOptionFields) applyTo(c *store.OIDCClient) error {
	setIf(&c.IDTokenClaims, f.IDTokenClaims)
	setIf(&c.RefreshTokens, f.RefreshTokens)
	if c.Public {
		return nil
	}
	if f.SecretMethod != nil && !slices.Contains(authelia.SecretMethods, *f.SecretMethod) {
		return fieldError("secret_method", "must be "+strings.Join(authelia.SecretMethods, " or "))
	}
	setIf(&c.PKCE, f.PKCE)
	setIf(&c.SecretMethod, f.SecretMethod)
	return nil
}

// optionalID tells an id that is null from one that is not given.
type optionalID struct {
	given bool
	id    *int64
}

func (o *optionalID) UnmarshalJSON(b []byte) error {
	o.given = true
	return json.Unmarshal(b, &o.id)
}

// linkableRoute is the route a request links c to: one that exists and has no
// other client, or none.
func (s *Server) linkableRoute(ctx context.Context, c *store.OIDCClient, id *int64) (*store.Route, error) {
	const field = "route_id"
	if id == nil {
		return nil, nil
	}
	rt, err := s.Store.GetRoute(ctx, *id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fieldError(field, "no such route")
	}
	if err != nil {
		return nil, err
	}
	linked, err := s.Store.OIDCClientsByRoute(ctx)
	if err != nil {
		return nil, err
	}
	if o := linked[rt.ID]; o != nil && o.ID != c.ID {
		return nil, fieldError(field, "this route already has a client: "+o.Name)
	}
	return rt, nil
}

// applyTo sets the fields on c, once checked.
func (f oidcClientFields) applyTo(ctx context.Context, s *Server, c *store.OIDCClient, domains []*store.Domain) error {
	name := strings.TrimSpace(f.Name)
	if err := validate.DisplayName(name); err != nil {
		return fieldError("name", err.Error())
	}
	domainID := f.DomainID
	if f.RouteID.given {
		c.Route = nil
		rt, err := s.linkableRoute(ctx, c, f.RouteID.id)
		if err != nil {
			return err
		}
		if rt != nil {
			c.Route = &store.LinkedRoute{ID: rt.ID, Name: rt.Name}
			if c.ID == 0 && domainID == nil {
				domainID = domainOf(domains, rt.Host)
			}
		}
	}
	// A client whose domain was removed may stay without one.
	if (domainID != nil || c.DomainID != nil || c.ID == 0) && domainName(domains, domainID) == "" {
		return fieldError("domain_id", "choose one of your domains")
	}
	access := c.Access
	if c.ID == 0 || f.Auth != "" || f.AllowList != nil {
		if !store.UsesAuthelia(f.Auth) {
			return fieldError("auth", "must be authelia (any User) or restricted")
		}
		var err error
		if access, err = s.resolveAccess(ctx, "client", f.Auth, f.AllowList); err != nil {
			return err
		}
	}
	if err := f.oidcOptionFields.applyTo(c); err != nil {
		return err
	}
	c.Name, c.DomainID, c.Access = name, domainID, access
	return nil
}

// clientAccessText describes who may sign in to a client in the audit log. A
// Group and a User may have the same name: it says which one is meant.
func clientAccessText(a store.Access) string {
	if a.Auth != store.AuthRestricted {
		return "any User"
	}
	var names []string
	for _, g := range a.AllowList.Groups {
		names = append(names, "Group "+g.Name)
	}
	for _, u := range a.AllowList.Users {
		names = append(names, "User "+u.Username)
	}
	return "Restricted to " + cmp.Or(strings.Join(names, ", "), "no one")
}

// domainName is "" when the domain does not exist (any more).
func domainName(domains []*store.Domain, id *int64) string {
	for _, d := range domains {
		if id != nil && d.ID == *id {
			return d.Name
		}
	}
	return ""
}

// domainOf is the id of the domain a host is in, or nil.
func domainOf(domains []*store.Domain, host string) *int64 {
	for _, d := range domains {
		if validate.HostInZone(host, d.Name) {
			return &d.ID
		}
	}
	return nil
}

// routeName is the name of the route c is linked to, for the audit log.
func routeName(c *store.OIDCClient) string {
	if c.Route == nil {
		return "none"
	}
	return c.Route.Name
}

// oidcClientValues are the values of a client that can change, as the audit
// log names them; never its secret nor the hash.
func oidcClientValues(c *store.OIDCClient, domains []*store.Domain) [][2]string {
	return append([][2]string{
		{"name", c.Name},
		{"domain", cmp.Or(domainName(domains, c.DomainID), "none")},
		{"route", routeName(c)},
		{"access", clientAccessText(c.Access)},
		{"Callback addresses", strings.Join(c.Callbacks, ", ")},
		{"state", onOff(c.Enabled)},
	}, oidcOptionValues(c.OIDCClientOptions)...)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func oidcOptionValues(o store.OIDCClientOptions) [][2]string {
	return [][2]string{
		{"PKCE", onOff(o.PKCE)},
		{"claims in the ID token", onOff(o.IDTokenClaims)},
		{"refresh tokens", onOff(o.RefreshTokens)},
		{"secret sent with", o.SecretMethod},
	}
}

// oidcClientCreated is the audit entry of a creation. It names the options that
// are not the default ones.
func oidcClientCreated(c *store.OIDCClient, domains []*store.Domain) string {
	parts := []string{"client ID " + c.ClientID}
	if c.Public {
		parts = append(parts, "Public client")
	}
	if c.Preset != "" {
		parts = append(parts, "preset "+c.Preset)
	}
	parts = append(parts, "domain "+domainName(domains, c.DomainID))
	if c.Route != nil {
		parts = append(parts, "route "+c.Route.Name)
	}
	parts = append(parts, "Callback addresses: "+strings.Join(c.Callbacks, ", "), "access: "+clientAccessText(c.Access))
	usual := oidcOptionValues(defaultOptions(c.Public))
	for i, v := range oidcOptionValues(c.OIDCClientOptions) {
		if v != usual[i] {
			parts = append(parts, v[0]+": "+v[1])
		}
	}
	return strings.Join(parts, "; ")
}

func (s *Server) handleOIDCClientCreate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		oidcClientFields
		ClientID  string   `json:"client_id"`
		Public    bool     `json:"public"`
		Preset    string   `json:"preset"`
		Callbacks []string `json:"callback_addresses"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	domains, err := s.Store.ListDomains(ctx)
	if err != nil {
		return err
	}
	c := &store.OIDCClient{ClientID: strings.TrimSpace(req.ClientID), Public: req.Public, OIDCClientOptions: defaultOptions(req.Public), Enabled: true}
	if err := applyPreset(c, req.Preset); err != nil {
		return err
	}
	if err := req.applyTo(ctx, s, c, domains); err != nil {
		return err
	}
	if err := validate.ClientID(c.ClientID); err != nil {
		return fieldError("client_id", err.Error())
	}
	if c.Callbacks, err = callbackAddresses(req.Callbacks); err != nil {
		return err
	}
	secret := ""
	if !c.Public {
		if secret, c.SecretHash, err = authelia.NewClientSecret(); err != nil {
			return err
		}
	}

	taken := fieldError("client_id", "another client already has this ID")
	err = s.Configs.ChangeOIDCClients(ctx, rc.actor(), "OIDC client "+c.Name+" added", func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		if slices.ContainsFunc(all, func(o *store.OIDCClient) bool { return strings.EqualFold(o.ClientID, c.ClientID) }) {
			return nil, taken
		}
		return append(slices.Clone(all), c), nil
	}, func(ctx context.Context) error { return s.Store.CreateOIDCClient(ctx, c) })
	s.audit(r, rc, "oidc_client.create", c.Name, err == nil, oidcClientCreated(c, domains))
	if err != nil {
		return err
	}
	return s.answerWithSecret(ctx, w, rc, c, secret)
}

// answerWithSecret describes a client with its new Client secret, shown this
// once; a Public client has none.
func (s *Server) answerWithSecret(ctx context.Context, w http.ResponseWriter, rc *reqCtx, c *store.OIDCClient, secret string) error {
	views, err := s.oidcClientViews(ctx, rc, c)
	if err != nil {
		return err
	}
	return ok(w, struct {
		oidcClientView
		ClientSecret string `json:"client_secret,omitempty"`
	}{views[0], secret})
}

var errPublicClient = &Error{Status: http.StatusConflict, Code: "public_client", Message: "a Public client has no secret"}

// errUnchanged stops a change that changes nothing.
var errUnchanged = errors.New("nothing to change")

// changeOIDCClient changes the client of the request with edit and returns it
// as it is stored, once Authelia runs with it. edit works on a copy; its error
// refuses the change. The audit entry (oidc_client.<action>) has the old and new
// values; a change that changes nothing has none. done says what happened, for
// the history.
func (s *Server) changeOIDCClient(r *http.Request, rc *reqCtx, action, done string,
	edit func(c *store.OIDCClient, domains []*store.Domain) error) (*store.OIDCClient, error) {
	id, err := idParam(r)
	if err != nil {
		return nil, err
	}
	ctx := context.WithoutCancel(r.Context())
	old, err := s.Store.GetOIDCClient(ctx, id)
	if err != nil {
		return nil, err
	}
	var c *store.OIDCClient
	details := ""
	err = s.Configs.ChangeOIDCClients(ctx, rc.actor(), "OIDC client "+old.Name+" "+done, func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		i := slices.IndexFunc(all, func(o *store.OIDCClient) bool { return o.ID == id })
		if i < 0 {
			return nil, store.ErrNotFound
		}
		domains, err := s.Store.ListDomains(ctx)
		if err != nil {
			return nil, err
		}
		old = all[i]
		next := *old
		if err := edit(&next, domains); err != nil {
			return nil, err
		}
		c = &next
		changes := valueChanges(oidcClientValues(old, domains), oidcClientValues(c, domains))
		if len(changes) == 0 && c.SecretHash == old.SecretHash {
			return nil, errUnchanged
		}
		details = strings.Join(append([]string{"client ID " + c.ClientID}, changes...), "; ")
		all = slices.Clone(all)
		all[i] = c
		return all, nil
	}, func(ctx context.Context) error { return s.Store.UpdateOIDCClient(ctx, c) })
	if errors.Is(err, errUnchanged) {
		return c, nil
	}
	if details != "" { // else it was refused before anything was tried
		s.audit(r, rc, "oidc_client."+action, old.Name, err == nil, details)
	}
	return c, err
}

// answerChanged describes the client that changeOIDCClient returns.
func (s *Server) answerChanged(w http.ResponseWriter, r *http.Request, rc *reqCtx, c *store.OIDCClient, err error) error {
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(r.Context(), rc, c)
	if err != nil {
		return err
	}
	return ok(w, views[0])
}

// handleOIDCClientUpdate is the general update. What it does not know, it
// refuses: the client ID, the type, the preset, and the Callback addresses, which need a
// step-up.
func (s *Server) handleOIDCClientUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req oidcClientFields
	if err := decode(r, &req); err != nil {
		return err
	}
	c, err := s.changeOIDCClient(r, rc, "update", "changed", func(c *store.OIDCClient, domains []*store.Domain) error {
		return req.applyTo(r.Context(), s, c, domains)
	})
	return s.answerChanged(w, r, rc, c, err)
}

func (s *Server) handleOIDCClientCallbacks(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		Callbacks []string `json:"callback_addresses"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	callbacks, err := callbackAddresses(req.Callbacks)
	if err != nil {
		return err
	}
	c, err := s.changeOIDCClient(r, rc, "callbacks", "has other Callback addresses", func(c *store.OIDCClient, _ []*store.Domain) error {
		c.Callbacks = callbacks
		return nil
	})
	return s.answerChanged(w, r, rc, c, err)
}

// handleOIDCClientSecret replaces the Client secret: the app cannot sign anyone
// in until it is given the new one. A Public client has none to replace.
func (s *Server) handleOIDCClientSecret(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	secret, hash, err := authelia.NewClientSecret()
	if err != nil {
		return err
	}
	c, err := s.changeOIDCClient(r, rc, "secret", "has a new secret", func(c *store.OIDCClient, _ []*store.Domain) error {
		if c.Public {
			return errPublicClient
		}
		c.SecretHash = hash
		return nil
	})
	if err != nil {
		return err
	}
	return s.answerWithSecret(context.WithoutCancel(r.Context()), w, rc, c, secret)
}

func (s *Server) handleOIDCClientEnable(on bool) func(http.ResponseWriter, *http.Request, *reqCtx) error {
	action, done := "disable", "turned off"
	if on {
		action, done = "enable", "turned on"
	}
	return func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
		c, err := s.changeOIDCClient(r, rc, action, done, func(c *store.OIDCClient, _ []*store.Domain) error {
			c.Enabled = on
			return nil
		})
		return s.answerChanged(w, r, rc, c, err)
	}
}

func (s *Server) handleOIDCClientDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	c, err := s.Store.GetOIDCClient(ctx, id)
	if err != nil {
		return err
	}
	err = s.Configs.ChangeOIDCClients(ctx, rc.actor(), "OIDC client "+c.Name+" deleted", func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		return slices.DeleteFunc(slices.Clone(all), func(o *store.OIDCClient) bool { return o.ID == id }), nil
	}, func(ctx context.Context) error { return s.Store.DeleteOIDCClient(ctx, id) })
	s.audit(r, rc, "oidc_client.delete", c.Name, err == nil, "client ID "+c.ClientID)
	if err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}
