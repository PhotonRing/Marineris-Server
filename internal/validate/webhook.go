package validate

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// The characters of an address (RFC 3986), without the "#" part, which
	// is never sent.
	webhookAddressRE = regexp.MustCompile(`^[A-Za-z0-9._~:/?\[\]@!$&'()*+,;=%-]+$`)
	webhookTokenRE   = regexp.MustCompile(`^[!-~]+$`)
)

// WebhookAddress validates the address of a webhook on the internet: HTTPS, to
// a full host name or a public IP address. An address often holds a secret, so
// the reasons never repeat a part of it.
//
// Where the name leads is checked at each connection (internal/outbound).
func WebhookAddress(raw string) error {
	malformed := errors.New("must be an address like https://hooks.example.com/path")
	outside := errors.New("must be on the internet: not this server nor a local network")
	if raw != "" && len(raw) <= maxWebhookAddress && !strings.HasPrefix(raw, "https:") {
		return errors.New("must start with https://")
	}
	host, err := webhookHost(raw, malformed)
	if err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		r, err := ParseAddressRange(ip.Unmap().String())
		if err != nil || r.Special() != "" {
			return outside
		}
		return nil
	}
	if isLocalhost(host) {
		return outside
	}
	if Hostname(host) != nil {
		return malformed
	}
	return nil
}

// LocalWebhookAddress validates the address of a webhook on the local network:
// HTTP too, and any host name, as "nas".
func LocalWebhookAddress(raw string) error {
	malformed := errors.New("must be an address like http://192.168.1.10/path")
	outside := errors.New("must be on the local network: not this server nor the internet")
	if raw != "" && len(raw) <= maxWebhookAddress && !strings.HasPrefix(raw, "https:") && !strings.HasPrefix(raw, "http:") {
		return errors.New("must start with http:// or https://")
	}
	host, err := webhookHost(raw, malformed)
	if err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsLocalNetwork(ip) {
			return outside
		}
		return nil
	}
	if isLocalhost(host) {
		return outside
	}
	if upstreamHostname(host) != nil {
		return malformed
	}
	return nil
}

// localNetworks are the ranges of home and office networks, and the one VPNs
// give their addresses in.
var localNetworks = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fc00::/7"),
}

// IsLocalNetwork tells whether an address can be one of the local network or of
// a VPN. Docker's networks have such addresses too: see internal/outbound.
func IsLocalNetwork(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && slices.ContainsFunc(localNetworks, func(p netip.Prefix) bool { return p.Contains(ip) })
}

const maxWebhookAddress = 2048

func isLocalhost(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// webhookHost returns the host of an address, in lower case, once everything
// around it is checked.
func webhookHost(raw string, malformed error) (string, error) {
	switch {
	case raw == "":
		return "", errors.New("is required")
	case len(raw) > maxWebhookAddress:
		return "", errors.New("is longer than 2048 characters")
	case strings.Contains(raw, "#"):
		return "", errors.New("must not contain a # part")
	case !webhookAddressRE.MatchString(raw):
		return "", malformed
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", malformed
	}
	if u.User != nil {
		return "", errors.New("must not contain a username or a password")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || Port(n) != nil {
			return "", malformed
		}
	}
	return strings.ToLower(u.Hostname()), nil
}

// WebhookToken validates the token sent with the messages of a webhook, in a
// header: visible ASCII characters, whatever the app makes its tokens of.
func WebhookToken(s string) error {
	if len(s) > 1024 || !webhookTokenRE.MatchString(s) {
		return errors.New("must be 1-1024 characters: letters, digits or punctuation, without spaces or accents")
	}
	return nil
}
