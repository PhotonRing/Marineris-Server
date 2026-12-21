package validate

import (
	"errors"
	"regexp"
)

// Values of a Caddy Override that Marineris passes on to Caddy.

var (
	headerRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	zoneRE   = regexp.MustCompile(`^override_[a-z0-9_]{1,64}$`)
	bcryptRE = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
	caRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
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

// Regexp checks that a regular expression compiles.
func Regexp(s string) error {
	_, err := regexp.Compile(s)
	return err
}
