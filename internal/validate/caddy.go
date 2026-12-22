package validate

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

// Values of a Caddy Override that Marineris passes on to Caddy.

var (
	headerRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	zoneRE     = regexp.MustCompile(`^override_[a-z0-9_]{1,64}$`)
	bcryptRE   = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
	methodRE   = regexp.MustCompile(`^[A-Z]{1,20}$`)
	labelledRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	commonRE   = regexp.MustCompile(`^[\p{L}\p{N}(]([\p{L}\p{M}\p{N} ._()'’&,-]{0,62}[\p{L}\p{M}\p{N}._)'’])?$`)
	caRE       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

// HeaderName validates the name of an HTTP header. Caddy gives "*" a meaning
// of its own ("Remote*" would remove Authelia's headers).
func HeaderName(n string) error {
	if !headerRE.MatchString(n) {
		return errors.New(`is not a header name (letters, digits, "-" and "_")`)
	}
	return nil
}

// OverrideZone validates the name of an Override's rate limit: Caddy shares
// them by name, so "marineris_login" would change the sign-in limit.
func OverrideZone(n string) error {
	if !zoneRE.MatchString(n) {
		return errors.New(`must be named "override_<name>": the whole server shares rate limits by name`)
	}
	return nil
}

// BcryptHash validates the hash of a password.
func BcryptHash(h string) error {
	if !bcryptRE.MatchString(h) {
		return errors.New(`must be a bcrypt hash (see "caddy hash-password"), never the password itself`)
	}
	return nil
}

// CAName validates the name of a certificate authority of Caddy, which is
// also a folder of its storage.
func CAName(n string) error {
	if !caRE.MatchString(n) {
		return errors.New("must be 1-32 characters: lowercase letters, digits or '-'")
	}
	return nil
}

// HTTPMethod validates the method of a request.
func HTTPMethod(m string) error {
	if !methodRE.MatchString(m) {
		return errors.New(`must be a method in capitals, such as "GET"`)
	}
	return nil
}

// IPRange validates an IP address or a range of them (CIDR).
func IPRange(s string) error {
	if _, err := netip.ParsePrefix(s); err == nil {
		return nil
	}
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return nil
	}
	return errors.New(`must be an IP address or a range such as "192.168.0.0/16"`)
}

// MatcherName validates the name given to a regular expression, by which its
// groups are used afterwards.
func MatcherName(n string) error {
	if !labelledRE.MatchString(n) {
		return errors.New(`must be 1-64 characters: letters, digits, "_" or "-"`)
	}
	return nil
}

// MatchedHost validates a host to compare a request's with: a name, or all
// those one label below it ("*.example.com").
func MatchedHost(h string) error { return Hostname(strings.TrimPrefix(h, "*.")) }

// ServerName validates the name or IP address a server's certificate is
// checked against.
func ServerName(n string) error {
	if a, err := netip.ParseAddr(n); err == nil && a.Zone() == "" {
		return nil
	}
	return upstreamHostname(n)
}

// CommonName validates the name shown for a certificate authority, or for
// the area a password opens.
func CommonName(n string) error {
	if !commonRE.MatchString(n) {
		return errors.New("must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')', '&', ',', '-' or apostrophes")
	}
	return nil
}

// Regexp checks that a regular expression compiles.
func Regexp(s string) error {
	_, err := regexp.Compile(s)
	return err
}
