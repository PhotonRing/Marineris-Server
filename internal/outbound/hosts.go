package outbound

import (
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// Hosts are those of this server, at one moment.
type Hosts struct {
	// Reserved are the hosts of the web interface and of the sign-in portals:
	// nothing is sent there.
	Reserved map[string]bool
	Routes   []*store.Route

	routesRefused bool
}

// RefusingRoutes are the same hosts, for what must not depend on this server:
// the host of any route is then refused, whatever the Place.
func (h Hosts) RefusingRoutes() Hosts {
	h.routesRefused = true
	return h
}

// Place tells of which kind an address is when it is typed; local is the Owner's
// explicit choice. The address is one that package validate accepts. The error
// says what is wrong with it, without repeating it.
func (h Hosts) Place(address string, local bool) (Place, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", errors.New("is not an address")
	}
	host := hostOf(u)
	served := onRoutePort(u) && h.enabled(host)
	switch {
	case h.Reserved[host]:
		return "", errors.New("must not be on the host of the web interface or of a sign-in portal")
	case h.routesRefused && h.has(host):
		return "", errors.New("must not be on a route of this server, which stops with it")
	case local && served:
		return "", errors.New("is on a route of this server, which is not reached through the local network")
	case local:
		return LocalNetwork, nil
	case served:
		return OwnRoute, nil
	}
	return Internet, nil
}

// now tells of which kind a saved address is at this moment, or why nothing may
// be sent there.
func (h Hosts) now(u *url.URL, saved Place) (Place, Reason) {
	host := hostOf(u)
	switch {
	case h.Reserved[host]:
		return saved, ReservedHost
	case h.routesRefused && h.has(host):
		return saved, RouteRefused
	case saved == LocalNetwork:
		return LocalNetwork, ""
	case saved == OwnRoute, onRoutePort(u) && h.enabled(host):
		return OwnRoute, h.whyNot(host, u.Path)
	}
	return Internet, ""
}

// Now tells of which kind an address saved as being of a Place is at this moment,
// to show it.
func (h Hosts) Now(address string, saved Place) Place {
	u, err := url.Parse(address)
	if err != nil {
		return saved
	}
	place, _ := h.now(u, saved)
	return place
}

// whyNot is why a path of a route's host may not be asked; "" when it may. Caddy
// picks the route with the longest path that matches, among those that are on.
func (h Hosts) whyNot(host, requested string) Reason {
	requested = strings.ToLower(path.Clean("/" + requested))
	var serves, off *store.Route
	why := RouteGone
	for _, r := range h.Routes {
		if r.Host != host {
			continue
		}
		if why == RouteGone {
			why = NoRouteForPath
		}
		prefix := strings.ToLower(r.PathPrefix)
		if prefix != "" && requested != prefix && !strings.HasPrefix(requested, prefix+"/") {
			continue
		}
		switch {
		case !r.Enabled:
			off = r
		case serves == nil || len(r.PathPrefix) > len(serves.PathPrefix):
			serves = r
		}
	}
	switch {
	case serves != nil && serves.Auth == store.AuthNone:
		return ""
	case serves != nil:
		return RouteNotPublic
	case off != nil:
		return RouteOff
	}
	return why
}

func (h Hosts) has(host string) bool {
	for _, r := range h.Routes {
		if r.Host == host {
			return true
		}
	}
	return false
}

func (h Hosts) enabled(host string) bool {
	for _, r := range h.Routes {
		if r.Host == host && r.Enabled {
			return true
		}
	}
	return false
}

func hostOf(u *url.URL) string { return strings.ToLower(u.Hostname()) }

// onRoutePort: routes are served on the port of HTTPS only. Another one of the
// same host is something else.
func onRoutePort(u *url.URL) bool {
	return u.Scheme == "https" && (u.Port() == "" || u.Port() == "443")
}
