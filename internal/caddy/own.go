package caddy

import (
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// ownServices are the services of the Marineris stack (deploy/compose.yml).
// Docker resolves each one by this name and as marineris-<name>.
// marineris-init has no network.
var ownServices = []string{"marineris", "caddy", "authelia", "valkey", "crowdsec", "socket-proxy"}

// ownAliases are the names Marineris has on a single network: the one Caddy
// reaches it by, and the one it recognises the CrowdSec network by.
var ownAliases = []string{"marineris-ui", "marineris-crowdsec-side"}

// OwnService tells whether a host name is one of Marineris's own containers
// or services: Caddy shares networks with them, so a route could expose what
// is only meant for the stack itself.
func (env Env) OwnService(host string) bool {
	host = strings.ToLower(strings.TrimPrefix(host, "/"))
	// Docker also resolves <container>.<network>.
	if name, network, ok := strings.Cut(host, "."); ok && strings.HasPrefix(network, "marineris") && !strings.Contains(network, ".") {
		host = name
	}
	if slices.Contains(ownServices, strings.TrimPrefix(host, "marineris-")) || slices.Contains(ownAliases, host) {
		return true
	}
	crowdsec, _ := url.Parse(env.CrowdSecURL)
	return host != "" && (host == hostOf(env.MarinerisUpstream) || host == hostOf(env.AutheliaUpstream) || crowdsec != nil && host == crowdsec.Hostname())
}

func hostOf(hostport string) string {
	h, _, _ := net.SplitHostPort(hostport)
	return h
}

// checkTarget refuses a host that is, or may be, one of Marineris's own
// containers. An IP address passes: it says nothing of what is behind it.
func (env Env) checkTarget(host string) error {
	if env.OwnService(host) {
		return errors.New("is one of Marineris's own services")
	}
	name, network, _ := strings.Cut(strings.TrimPrefix(host, "/"), ".")
	if validate.ContainerID(name) && (network == "" || strings.HasPrefix(network, "marineris")) {
		return errors.New("looks like the ID of a container: give its name")
	}
	return nil
}

// CheckRouteTarget refuses a route that leads to one of Marineris's own
// services. Checked when a route is saved, not by Validate: a route saved by
// an earlier version must not block every other change.
func (env Env) CheckRouteTarget(r *store.Route) error {
	host := r.Target.Container
	if r.Kind == store.RouteExternal {
		host = ""
		if u, err := url.Parse(r.Target.URL); err == nil { // or refused by Validate
			host = u.Hostname()
		}
	}
	return env.checkTarget(host)
}
