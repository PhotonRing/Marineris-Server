package authelia

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// ValidateServerEmail checks a Server e-mail before it is saved or tested,
// without its password.
func ValidateServerEmail(e store.ServerEmail) error {
	if err := checkServerEmail(e); err != nil {
		return err
	}
	if err := validate.AccountName(e.Username); err != nil {
		return &SettingsError{"username", err.Error()}
	}
	if a, err := mail.ParseAddress(e.Sender); err == nil && a.Name != "" {
		if err := validate.SenderName(a.Name); err != nil {
			return &SettingsError{"sender", err.Error()}
		}
	}
	return nil
}

// checkServerEmail is what a stored Server e-mail must respect to be written
// to Authelia's configuration. Narrower rules for new ones go above: a stored
// one must not block every other change.
func checkServerEmail(e store.ServerEmail) error {
	if err := validate.Hostname(e.Host); err != nil {
		return &SettingsError{"host", err.Error()}
	}
	if err := validate.Port(e.Port); err != nil {
		return &SettingsError{"port", err.Error()}
	}
	if e.Security != store.EmailTLS && e.Security != store.EmailSTARTTLS {
		return &SettingsError{"security", `must be "tls" or "starttls"`}
	}
	if err := ValidateCredential(e.Username); err != nil {
		return &SettingsError{"username", err.Error()}
	}
	a, err := mail.ParseAddress(e.Sender)
	if err != nil || validate.Email(a.Address) != nil || len(e.Sender) > 320 {
		return &SettingsError{"sender", "must be an address like name@example.com or Name <name@example.com>"}
	}
	return nil
}

// ValidateCredential checks the username or the password of the Server
// e-mail.
func ValidateCredential(v string) error {
	switch {
	case v == "":
		return fmt.Errorf("is required")
	case len(v) > 512:
		return fmt.Errorf("is longer than 512 characters")
	case strings.ContainsFunc(v, unicode.IsControl):
		return fmt.Errorf("must not contain line breaks or control characters")
	}
	return nil
}

// notifierDoc: how Authelia sends its messages. Without a Server e-mail they
// go to a file nobody reads (a notifier is mandatory).
func notifierDoc(e *store.ServerEmail) m {
	if e == nil {
		return m{
			"disable_startup_check": true,
			"filesystem":            m{"filename": NotificationFile},
		}
	}
	// With smtp://, Authelia requires STARTTLS unless told otherwise.
	scheme := "submissions"
	if e.Security == store.EmailSTARTTLS {
		scheme = "smtp"
	}
	return m{
		// An SMTP server that is down must not keep sign-in down.
		"disable_startup_check": true,
		"smtp": m{
			"address":  fmt.Sprintf("%s://%s:%d", scheme, e.Host, e.Port),
			"username": e.Username,
			"sender":   e.Sender,
			"tls":      m{"minimum_version": "TLS1.2"},
		},
	}
}

// UsesSMTP reports whether a rendered configuration sends e-mail, and so
// needs the SMTP password file.
func UsesSMTP(config []byte) bool {
	var doc struct {
		Notifier struct {
			SMTP map[string]any `yaml:"smtp"`
		} `yaml:"notifier"`
	}
	return yaml.Unmarshal(config, &doc) == nil && doc.Notifier.SMTP != nil
}
