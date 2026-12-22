package api

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// What an Administrator should know about an OIDC client: every read of a client
// lists its warnings, and the web interface puts them into words. A new one is a
// code here and a case in one of the methods oidcWarner.of calls.

const (
	// warnNoDomain: its domain was removed, so the app has no portal to go to
	// until another is chosen.
	warnNoDomain = "no_domain"
	// warnEmptyAllowList: it is Restricted to nobody any more.
	warnEmptyAllowList = "empty_allow_list"
	// warnAddressMismatch: these Callback addresses are not at the address of the
	// linked route, which may have moved.
	warnAddressMismatch = "address_mismatch"
	// warnRouteAccess: the linked route is not Public, so Users pass the portal
	// before the app's own sign-in, and its mobile and desktop apps usually cannot.
	warnRouteAccess = "route_access"
	// warnNoEmail: the app needs an e-mail address, and it gets none for these
	// admitted Users: they have none, or share it with another User. Those who
	// cannot sign in anyway are left out.
	warnNoEmail = "no_email"
)

type oidcWarning struct {
	Code string `json:"code"`
	// Values are what it is about, when it is not the client as a whole.
	Values []string `json:"values"`
}

// oidcWarner holds what the warnings of any client depend on.
type oidcWarner struct {
	routes map[int64]*store.Route
	users  []*store.User
}

func (s *Server) newOIDCWarner(ctx context.Context) (*oidcWarner, error) {
	routes, err := s.Store.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	w := &oidcWarner{routes: map[int64]*store.Route{}, users: users}
	for _, rt := range routes {
		w.routes[rt.ID] = rt
	}
	return w, nil
}

// of lists the warnings about c.
func (w *oidcWarner) of(c *store.OIDCClient) []oidcWarning {
	out := []oidcWarning{} // never null in the answer
	for _, list := range [][]oidcWarning{w.ofClient(c), w.ofRoute(c), w.ofEmails(c)} {
		out = append(out, list...)
	}
	return out
}

// ofClient lists those about its own settings.
func (w *oidcWarner) ofClient(c *store.OIDCClient) []oidcWarning {
	var out []oidcWarning
	if c.DomainID == nil {
		out = append(out, oidcWarning{warnNoDomain, []string{}})
	}
	if c.Auth == store.AuthRestricted && len(c.AllowList.Names()) == 0 {
		out = append(out, oidcWarning{warnEmptyAllowList, []string{}})
	}
	return out
}

// ofRoute lists those about the linked route.
func (w *oidcWarner) ofRoute(c *store.OIDCClient) []oidcWarning {
	if c.Route == nil {
		return nil
	}
	rt := w.routes[c.Route.ID]
	if rt == nil { // deleted meanwhile
		return nil
	}
	var out []oidcWarning
	var elsewhere []string
	for _, a := range c.Callbacks {
		if !atRoute(rt, a) {
			elsewhere = append(elsewhere, a)
		}
	}
	if len(elsewhere) > 0 {
		out = append(out, oidcWarning{warnAddressMismatch, elsewhere})
	}
	if store.UsesAuthelia(rt.Auth) {
		out = append(out, oidcWarning{warnRouteAccess, []string{}})
	}
	return out
}

// ofEmails lists those about the e-mail addresses of the Users c admits.
func (w *oidcWarner) ofEmails(c *store.OIDCClient) []oidcWarning {
	if p := presetByID(c.Preset); p == nil || !p.NeedsEmail {
		return nil
	}
	var without []string
	for _, u := range w.users {
		if u.AppEmail() == "" && signInRefused(u) == nil && c.Admits(u) {
			without = append(without, u.Username)
		}
	}
	if len(without) == 0 {
		return nil
	}
	slices.Sort(without)
	return []oidcWarning{{warnNoEmail, without}}
}

// atRoute reports whether a Callback address, already checked by
// validate.CallbackAddress, is at the address of the route. One that never goes
// through a route is not judged: the app's own scheme, or the User's own computer.
func atRoute(rt *store.Route, callback string) bool {
	u, err := url.Parse(callback)
	if err != nil {
		return false
	}
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return true
	case u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1":
		return true
	}
	return strings.EqualFold(u.Hostname(), rt.Host) && (u.Port() == "" || u.Port() == "443") &&
		strings.HasPrefix(u.Path+"/", rt.PathPrefix+"/")
}
