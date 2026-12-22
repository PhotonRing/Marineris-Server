package api

import (
	"cmp"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// What the audit log says of the OIDC clients: their values as it names them.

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

// valueChanges lists the values that differ, for the audit log: "name: old →
// new". Both lists hold the same names in the same order.
func valueChanges(before, after [][2]string) []string {
	var out []string
	for i, v := range before {
		if v != after[i] {
			out = append(out, v[0]+": "+v[1]+" → "+after[i][1])
		}
	}
	return out
}
