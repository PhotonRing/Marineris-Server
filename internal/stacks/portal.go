package stacks

import "context"

// An app that is an OIDC client reaches the sign-in portal by its hosts, on the
// apps network (docs/adr/0005): there, only Caddy answers to them.

// SetPortalHosts gives the source of the current hosts of the sign-in portal,
// before the manager is used.
func (m *Manager) SetPortalHosts(source func(context.Context) (map[string]bool, error)) {
	m.portalHosts = source
}

// currentPortalHosts asks for the portal hosts at each check: they change with
// the domains and the portal's subdomain.
func (m *Manager) currentPortalHosts(ctx context.Context) (map[string]bool, error) {
	if m.portalHosts == nil {
		return nil, nil
	}
	hosts, err := m.portalHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(hosts))
	for h := range hosts {
		out[dnsName(h)] = true
	}
	return out, nil
}
