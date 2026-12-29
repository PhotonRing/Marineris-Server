package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// RateLimit limits requests per client IP. Zero Events disables it.
type RateLimit struct {
	Events int    `json:"events"`
	Window string `json:"window"`
}

// Settings are the global, admin-editable settings.
type Settings struct {
	SetupComplete bool `json:"setup_complete"`

	// ACME / certificates
	ACMEEmail   string `json:"acme_email"`
	ACMEStaging bool   `json:"acme_staging"`
	// ACMEDirectory overrides the CA directory URL (advanced; used for tests
	// against Pebble or for a private ACME CA).
	ACMEDirectory string `json:"acme_directory"`
	// ACMETrustedRootFile is the path, inside the Caddy container, of an
	// extra PEM root to trust when talking to a custom ACME directory.
	ACMETrustedRootFile string `json:"acme_trusted_root_file"`
	// DNSResolvers used by Caddy to check DNS-01 propagation (host:port).
	DNSResolvers []string `json:"dns_resolvers"`
	// DNSPropagationTimeout, as a Go duration, or "-1" to skip the check.
	DNSPropagationTimeout string `json:"dns_propagation_timeout"`

	// Public UI
	UIHost                string `json:"ui_host"`
	UIProtectWithAuthelia bool   `json:"ui_protect_with_authelia"`
	AuthSubdomain         string `json:"auth_subdomain"`

	// Branding: the name shown in the header and the page title, and an
	// accent colour (#rrggbb) replacing the theme's. Empty means default.
	// Images (favicon, logo, background) are stored with SetImage.
	BrandName   string `json:"brand_name"`
	AccentColor string `json:"accent_color"`

	// Home page and hub
	HomePage      string   `json:"home_page"` // "hub" or "dashboard"
	HubTitle      string   `json:"hub_title"`
	HubWidgets    []string `json:"hub_widgets"`
	HubBackground bool     `json:"hub_background"`
	// HubOpenToVisitors shows the Hub to people who are not signed in, with
	// the routes shown to everyone only.
	HubOpenToVisitors bool `json:"hub_open_to_visitors"`

	// Shield
	CrowdSecEnabled bool `json:"crowdsec_enabled"`
	// CrowdSecSharing is whether CrowdSec shares the attacks it detects; nil
	// until an Administrator has chosen (SharesDetections).
	CrowdSecSharing  *bool     `json:"crowdsec_sharing,omitempty"`
	DefaultRateLimit RateLimit `json:"default_rate_limit"`
	LoginRateLimit   RateLimit `json:"login_rate_limit"`

	// The daily check for Updates: whether it runs, and when, as "15:04" in a
	// time zone of the IANA database. No zone, until someone saves one, is UTC.
	UpdateCheckEnabled bool   `json:"update_check_enabled"`
	UpdateCheckTime    string `json:"update_check_time"`
	UpdateCheckZone    string `json:"update_check_zone"`

	// Sign-in, edited on the Proxy & SSO page
	Authelia AutheliaSettings `json:"authelia"`
	// Email is the Server e-mail (nil: none, nothing goes out by e-mail).
	Email *ServerEmail `json:"email,omitempty"`

	// Alerts is edited on the Alerts page.
	Alerts AlertSettings `json:"alerts"`
}

// AlertSettings choose what opens an Alert, and where it is sent.
type AlertSettings struct {
	// Off are the types turned off. One that a later version adds is on.
	Off []string `json:"off"`
	// How full a disk, or the memory, has to be, in percent.
	DiskPercent   int `json:"disk_percent"`
	MemoryPercent int `json:"memory_percent"`
	// LeftOut are the services that open none, as the subjects of their Alerts:
	// "stack/service", or the name of a container that has no service. They follow
	// their stack (moveLeftOut).
	LeftOut []string `json:"left_out"`
	// CriticalTo and WarningTo are the Destinations of the Alerts of each level.
	// Without any, they show in the web interface only.
	CriticalTo []string `json:"critical_to"`
	WarningTo  []string `json:"warning_to"`
}

// Watches tells whether a type of Alert is on.
func (a AlertSettings) Watches(alertType string) bool { return !slices.Contains(a.Off, alertType) }

// SentTo are the Destinations of the Alerts of a level.
func (a AlertSettings) SentTo(level string) []string {
	if level == AlertCritical {
		return a.CriticalTo
	}
	return a.WarningTo
}

// Uses tells whether the Alerts of some level are sent to a Destination.
func (a AlertSettings) Uses(destination string) bool {
	return slices.Contains(a.CriticalTo, destination) || slices.Contains(a.WarningTo, destination)
}

// DefaultAlertSettings turn every type on, and send all of them by e-mail.
func DefaultAlertSettings() AlertSettings {
	return AlertSettings{DiskPercent: 90, MemoryPercent: 95, CriticalTo: []string{DestinationEmail}, WarningTo: []string{DestinationEmail}}
}

// PortalHost is the host of the sign-in portal of a domain.
func (s Settings) PortalHost(domain string) string { return s.AuthSubdomain + "." + domain }

// SharesDetections tells whether the attacks CrowdSec detects are shared: yes
// by default. While nobody has chosen, CrowdSec keeps the setting it has.
func (s Settings) SharesDetections() bool { return s.CrowdSecSharing == nil || *s.CrowdSecSharing }

// EmailOf is the address Marineris itself writes to u at: their own, or the
// certificate address when they have none. Apps get User.AppEmail instead.
func (s Settings) EmailOf(u *User) string {
	if u.Email != "" {
		return u.Email
	}
	return s.ACMEEmail
}

// How the connection to the SMTP server is encrypted; there is no other way.
const (
	EmailTLS      = "tls"      // from the first byte
	EmailSTARTTLS = "starttls" // upgraded before signing in
)

// ServerEmail is the SMTP account the server sends e-mail from.
type ServerEmail struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	// Password is sealed (package email).
	Password string `json:"password"`
	Sender   string `json:"sender"`
}

// AutheliaSettings tune how Authelia signs Users in. Durations are in
// seconds. Package authelia holds their ranges (ValidateSettings).
type AutheliaSettings struct {
	// Sessions: the longest time without activity, the longest in all, and
	// how long "remember me" lasts (0: not offered).
	Inactivity int `json:"inactivity"`
	Expiration int `json:"expiration"`
	RememberMe int `json:"remember_me"`

	// Login ban: BanRetries failed sign-ins within BanWindow block the
	// Username for BanTime.
	BanRetries int `json:"ban_retries"`
	BanWindow  int `json:"ban_window"`
	BanTime    int `json:"ban_time"`

	// Password policy: a minimum length, and a minimum zxcvbn score (0: none).
	PasswordMinLength int `json:"password_min_length"`
	PasswordMinScore  int `json:"password_min_score"`
}

// DefaultAutheliaSettings are the values Marineris used before they could be
// changed.
func DefaultAutheliaSettings() AutheliaSettings {
	return AutheliaSettings{
		Inactivity: 30 * 60, Expiration: 12 * 3600,
		BanRetries: 5, BanWindow: 10 * 60, BanTime: 30 * 60,
		PasswordMinLength: 12,
	}
}

// DefaultSettings returns the settings of a fresh installation. Certificates
// come from the Let's Encrypt staging CA until the admin switches to
// production deliberately.
func DefaultSettings() Settings {
	return Settings{
		ACMEStaging:           true,
		DNSPropagationTimeout: "2m",
		UIProtectWithAuthelia: true,
		AuthSubdomain:         "auth",
		CrowdSecEnabled:       true,
		LoginRateLimit:        RateLimit{Events: 20, Window: "1m"},
		HomePage:              "hub",
		HubTitle:              "Marineris",
		HubWidgets:            []string{"clock", "cpu", "memory", "disk", "network", "uptime"},
		UpdateCheckEnabled:    true,
		UpdateCheckTime:       "04:00",
		Authelia:              DefaultAutheliaSettings(),
		Alerts:                DefaultAlertSettings(),
	}
}

const settingsKey = "global"

// GetSettings returns the global settings (defaults when never saved).
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	return readSettings(ctx, s.db)
}

func readSettings(ctx context.Context, from interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (Settings, error) {
	var raw string
	err := from.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	st := DefaultSettings()
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return Settings{}, err
	}
	return st, nil
}

// UpdateSettings applies fn to the current settings and stores the result.
func (s *Store) UpdateSettings(ctx context.Context, fn func(*Settings) error) (Settings, error) {
	var out Settings
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = updateSettings(ctx, tx, fn)
		return err
	})
	return out, err
}

func updateSettings(ctx context.Context, tx *sql.Tx, fn func(*Settings) error) (Settings, error) {
	st, err := readSettings(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	if err := fn(&st); err != nil {
		return Settings{}, err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return Settings{}, err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		settingsKey, string(b))
	return st, err
}

// moveLeftOut gives the services of a stack left out of the Alerts to its new
// name, or forgets them when it has none.
func moveLeftOut(ctx context.Context, tx *sql.Tx, stack, to string) error {
	st, err := readSettings(ctx, tx)
	if err != nil {
		return err
	}
	var next []string
	for _, subject := range st.Alerts.LeftOut {
		if service, ok := strings.CutPrefix(subject, stack+"/"); ok {
			if to == "" {
				continue
			}
			subject = to + "/" + service
		}
		next = append(next, subject)
	}
	slices.Sort(next)
	next = slices.Compact(next)
	if slices.Equal(next, st.Alerts.LeftOut) {
		return nil
	}
	_, err = updateSettings(ctx, tx, func(st *Settings) error {
		st.Alerts.LeftOut = next
		return nil
	})
	return err
}

// emailSuccessKey is the settings row of the last message that the Server e-mail
// took. It is kept out of Settings, which are saved by people.
const emailSuccessKey = "server_email_success"

type emailSuccess struct {
	At time.Time `json:"at"`
	// Account is the fingerprint of the one that worked: another one has not yet.
	Account string `json:"account"`
}

func (e ServerEmail) fingerprint() string {
	b, _ := json.Marshal(e) //nolint:gosec // only its hash is kept, and the password is sealed
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// RecordEmailSuccess notes that a message sent through e was taken now.
func (s *Store) RecordEmailSuccess(ctx context.Context, e ServerEmail) error {
	b, err := json.Marshal(emailSuccess{s.now(), e.fingerprint()})
	if err != nil {
		return err
	}
	return saveText(ctx, s.db, emailSuccessKey, string(b))
}

// EmailSuccess is when e, as it is now, last took a message; nil if it never did.
func (s *Store) EmailSuccess(ctx context.Context, e ServerEmail) (*time.Time, error) {
	text, err := s.savedText(ctx, emailSuccessKey)
	if err != nil || text == "" {
		return nil, err
	}
	var last emailSuccess
	if err := json.Unmarshal([]byte(text), &last); err != nil {
		return nil, err
	}
	if last.Account != e.fingerprint() {
		return nil, nil
	}
	return &last.At, nil
}
