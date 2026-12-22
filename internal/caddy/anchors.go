package caddy

import (
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// Anchor kinds.
const (
	AnchorSite   = "site"
	AnchorServer = "server"
	AnchorApp    = "app"
)

// Anchors of Marineris's own two sites.
const (
	AnchorUI     = "marineris-ui"
	AnchorPortal = "authelia-portal"
)

// Anchor is a stable name in the generated configuration (Caddy's "@id"),
// which a Caddy Override targets (docs/adr/0003).
type Anchor struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`    // what it is; a site's route name
	Address string `json:"address"` // a site's host + path prefix, else ""
	// Protected: Marineris's own site, which an Override may not target.
	Protected bool `json:"protected"`
}

// RouteAnchor is the anchor of a route's site. It comes from the address,
// which no other route shares: a route's id is not used because SQLite gives
// the id of a deleted route to a later one.
func RouteAnchor(r *store.Route) string { return "site:" + r.Host + r.PathPrefix }

func serverAnchor(name string) string { return "server:" + name }

func appAnchor(name string) string { return "app:" + name }

// Anchors lists the anchors Build writes for in: sites, servers, then apps.
func Anchors(in Input) []Anchor {
	out := []Anchor{}
	if UIServed(in) {
		out = append(out, Anchor{ID: AnchorUI, Kind: AnchorSite, Name: "Marineris web interface", Address: in.Settings.UIHost, Protected: true})
	}
	if portals := portalHosts(in); len(portals) > 0 {
		out = append(out, Anchor{ID: AnchorPortal, Kind: AnchorSite, Name: "Authelia portal", Address: strings.Join(portals, ", "), Protected: true})
	}
	for _, r := range servedRoutes(in) {
		out = append(out, Anchor{ID: RouteAnchor(r), Kind: AnchorSite, Name: r.Name, Address: r.Host + r.PathPrefix})
	}
	out = append(out, Anchor{ID: serverAnchor("edge"), Kind: AnchorServer, Name: "HTTPS server of every site"})
	if in.Env.ProbeListen != "" {
		out = append(out, Anchor{ID: serverAnchor("probe"), Kind: AnchorServer, Name: "Health check server"})
	}
	out = append(out,
		Anchor{ID: appAnchor("http"), Kind: AnchorApp, Name: "HTTP servers and sites"},
		Anchor{ID: appAnchor("tls"), Kind: AnchorApp, Name: "Certificates"})
	if crowdsecOn(in) {
		out = append(out, Anchor{ID: appAnchor("crowdsec"), Kind: AnchorApp, Name: "CrowdSec"})
	}
	return out
}
