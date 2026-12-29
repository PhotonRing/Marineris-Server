package validate

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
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
// Where the name leads is checked at each connection (internal/publichttp).
func WebhookAddress(raw string) error {
	malformed := errors.New("must be an address like https://hooks.example.com/path")
	outside := errors.New("must be on the internet: not this server nor a local network")
	switch {
	case raw == "":
		return errors.New("is required")
	case len(raw) > 2048:
		return errors.New("is longer than 2048 characters")
	case !strings.HasPrefix(raw, "https:"):
		return errors.New("must start with https://")
	case strings.Contains(raw, "#"):
		return errors.New("must not contain a # part")
	case !webhookAddressRE.MatchString(raw):
		return malformed
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return malformed
	}
	if u.User != nil {
		return errors.New("must not contain a username or a password")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || Port(n) != nil {
			return malformed
		}
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		r, err := ParseAddressRange(ip.Unmap().String())
		if err != nil || r.Special() != "" {
			return outside
		}
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return outside
	}
	if Hostname(host) != nil {
		return malformed
	}
	return nil
}

// WebhookToken validates the token sent with the messages of a webhook, in a
// header: visible ASCII characters, whatever the app makes its tokens of.
func WebhookToken(s string) error {
	if len(s) > 1024 || !webhookTokenRE.MatchString(s) {
		return errors.New("must be 1-1024 characters: letters, digits or punctuation, without spaces or accents")
	}
	return nil
}
