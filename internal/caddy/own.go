package caddy

import (
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// ownServices are the services of the Marineris stack (deploy/compose.yml).
// Docker resolves each one by this name and as marineris-<name>.
// marineris-init has no network.
var ownServices = []string{"marineris", "caddy", "authelia", "valkey", "crowdsec", "socket-proxy"}

// OwnService tells whether a host name is one of Marineris's own containers
// or services: Caddy shares networks with them, so a route could expose what
// is only meant for the stack itself.
func (env Env) OwnService(host string) bool {
	host = strings.ToLower(strings.TrimPrefix(host, "/"))
	// Docker also resolves <container>.<network>.
	if name, network, ok := strings.Cut(host, "."); ok && strings.HasPrefix(network, "marineris") && !strings.Contains(network, ".") {
		host = name
	}
	if slices.Contains(ownServices, strings.TrimPrefix(host, "marineris-")) {
		return true
	}
	crowdsec, _ := url.Parse(env.CrowdSecURL)
	return host != "" && (host == hostOf(env.MarinerisUpstream) || host == hostOf(env.AutheliaUpstream) || crowdsec != nil && host == crowdsec.Hostname())
}

func hostOf(hostport string) string {
	h, _, _ := net.SplitHostPort(hostport)
	return h
}

// TargetsOwnService tells whether a route leads to one of Marineris's own
// services. Checked when a route is saved, not by Validate: a route saved by
// an earlier version must not block every other change.
func (env Env) TargetsOwnService(r *store.Route) bool {
	if r.Kind == store.RouteExternal {
		u, err := url.Parse(r.Target.URL)
		return err == nil && env.OwnService(u.Hostname())
	}
	return env.OwnService(r.Target.Container)
}
