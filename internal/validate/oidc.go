package validate

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	clientIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}[a-z0-9]$`)
	// What RFC 3986 allows in an address, and "*" and "#" to say why they are
	// refused.
	callbackRE = regexp.MustCompile(`^[A-Za-z0-9:/?\[\]@!$&'()*+,;=._~%#-]*$`)
	schemeRE   = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
	// 16 bytes of salt and 64 of key, in base64 with "." for "+".
	secretHashRE = regexp.MustCompile(`^\$pbkdf2-sha512\$[1-9][0-9]{5,6}\$[./A-Za-z0-9]{22}\$[./A-Za-z0-9]{86}$`)
	escapesRE    = regexp.MustCompile(`^([^%]|%[0-9A-Fa-f]{2})*$`)
)

// ClientID validates the ID of an OIDC client: characters every app can store
// and send as they are.
func ClientID(id string) error {
	if !clientIDRE.MatchString(id) {
		return errors.New("must be 2-64 characters: lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit")
	}
	return nil
}

// ClientSecretHash validates the hash of a Client secret, in the form Authelia
// reads.
func ClientSecretHash(h string) error {
	if !secretHashRE.MatchString(h) {
		return errors.New("must be a PBKDF2-SHA512 hash, never the secret itself")
	}
	return nil
}

// refusedSchemes are those a browser runs, reads locally or hands to any
// program: never an app's own.
var refusedSchemes = []string{
	"about", "blob", "chrome", "chrome-extension", "content", "data", "file", "filesystem", "ftp", "intent",
	"jar", "javascript", "mailto", "moz-extension", "resource", "vbscript", "view-source", "ws", "wss",
}

// CallbackAddress validates a Callback address of an OIDC client: a whole
// https address, one with the app's own scheme (app.immich:///callback), or
// http on the User's own computer. Authelia accepts more, wildcards included;
// a User must only ever be sent back to the exact addresses of the app. It also
// accepts any port for http://127.0.0.1 and http://[::1] (RFC 8252).
func CallbackAddress(raw string) error {
	const whole = "must be a whole address, like https://app.example.com/callback"
	switch {
	case raw == "":
		return errors.New("is required")
	case len(raw) > 1024:
		return errors.New("is longer than 1024 characters")
	case !callbackRE.MatchString(raw):
		return errors.New("has a character that is not allowed in an address (encode it, like %20 for a space)")
	}
	scheme, rest, found := strings.Cut(raw, ":")
	if !found || scheme == "" || strings.ContainsAny(scheme, "/?#[") {
		return errors.New(whole)
	}
	if !schemeRE.MatchString(scheme) {
		return fmt.Errorf("must start with a scheme in lowercase, not %q", scheme)
	}
	if slices.Contains(refusedSchemes, scheme) {
		return fmt.Errorf("must not use the scheme %q: it is not an app's own", scheme)
	}
	switch {
	case !strings.HasPrefix(rest, "/"):
		return errors.New(whole)
	case strings.Contains(raw, "*"):
		return errors.New("must be an exact address: wildcards (*) are refused")
	case strings.Contains(raw, "#"):
		return errors.New(`must not have a fragment (what follows "#")`)
	case !escapesRE.MatchString(raw):
		return errors.New(`has a "%" that is not followed by two hexadecimal digits`)
	}
	if authority, ok := strings.CutPrefix(rest, "//"); ok {
		if i := strings.IndexAny(authority, "/?"); i >= 0 {
			authority = authority[:i]
		}
		if strings.Contains(authority, "@") {
			return errors.New("must not contain a username or password")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a valid address: check its host and port")
	}
	switch scheme {
	case "https":
		return callbackHost(u)
	case "http":
		if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
			return errors.New("must use https: http is accepted for localhost, 127.0.0.1 and [::1] only")
		}
		return callbackHost(u)
	}
	return nil
}

func callbackHost(u *url.URL) error {
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return errors.New("has an invalid host")
		}
	} else if upstreamHostname(strings.ToLower(host)) != nil {
		return errors.New("has a missing or invalid host")
	}
	port := u.Port()
	if port == "" {
		if strings.HasSuffix(u.Host, ":") {
			return errors.New("has an invalid port")
		}
		return nil
	}
	if n, err := strconv.Atoi(port); err != nil || Port(n) != nil {
		return errors.New("has an invalid port")
	}
	return nil
}
