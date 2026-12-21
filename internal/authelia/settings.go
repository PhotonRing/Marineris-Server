package authelia

import (
	"fmt"
	"strconv"

	"github.com/photonring/marineris-server/internal/store"
)

const (
	minute = 60
	hour   = 60 * minute
	day    = 24 * hour
)

// Limit is the range a setting may take. Off settings may also be 0.
type Limit struct {
	Min      int  `json:"min"`
	Max      int  `json:"max"`
	Duration bool `json:"duration"` // in seconds
	Off      bool `json:"off"`
}

func (l Limit) text() string {
	lo, hi := strconv.Itoa(l.Min), strconv.Itoa(l.Max)
	if l.Duration {
		lo, hi = duration(l.Min), duration(l.Max)
	}
	s := "must be between " + lo + " and " + hi
	if l.Off {
		s += ", or 0 for off"
	}
	return s
}

// Limits are the secure floors (and ceilings) of the Authelia settings, by
// field name. The Login ban has no "off".
func Limits() map[string]Limit {
	return map[string]Limit{
		"inactivity":          {Min: 5 * minute, Max: day, Duration: true},
		"expiration":          {Min: hour, Max: 30 * day, Duration: true},
		"remember_me":         {Min: day, Max: 30 * day, Duration: true, Off: true},
		"ban_retries":         {Min: 3, Max: 10},
		"ban_window":          {Min: minute, Max: hour, Duration: true},
		"ban_time":            {Min: 5 * minute, Max: 7 * day, Duration: true},
		"password_min_length": {Min: 12, Max: 64},
		"password_min_score":  {Min: 1, Max: 4, Off: true},
	}
}

// SettingsError reports a refused setting.
type SettingsError struct{ Field, Reason string }

func (e *SettingsError) Error() string { return e.Field + ": " + e.Reason }

// SettingValue is one setting, by field name, as people read it.
type SettingValue struct {
	Field string
	Value int
}

// SettingValues lists the settings in the order they are shown.
func SettingValues(st store.AutheliaSettings) []SettingValue {
	return []SettingValue{
		{"inactivity", st.Inactivity},
		{"expiration", st.Expiration},
		{"remember_me", st.RememberMe},
		{"ban_retries", st.BanRetries},
		{"ban_window", st.BanWindow},
		{"ban_time", st.BanTime},
		{"password_min_length", st.PasswordMinLength},
		{"password_min_score", st.PasswordMinScore},
	}
}

func (v SettingValue) String() string {
	l := Limits()[v.Field]
	switch {
	case l.Off && v.Value == 0:
		return "off"
	case l.Duration:
		return duration(v.Value)
	}
	return strconv.Itoa(v.Value)
}

// ValidateSettings checks the Authelia settings. It is the only place that
// does: the API refuses what it refuses, and Render never renders it.
func ValidateSettings(st store.AutheliaSettings) error {
	limits := Limits()
	for _, v := range SettingValues(st) {
		l := limits[v.Field]
		if (v.Value < l.Min || v.Value > l.Max) && (!l.Off || v.Value != 0) {
			return &SettingsError{v.Field, l.text()}
		}
	}
	if st.Expiration < st.Inactivity {
		return &SettingsError{"expiration", "must be at least the inactivity (" + duration(st.Inactivity) + ")"}
	}
	// Authelia refuses a shorter ban (ValidateRegulation).
	if st.BanTime < st.BanWindow {
		return &SettingsError{"ban_time", "must be at least the window failed sign-ins are counted in (" + duration(st.BanWindow) + ")"}
	}
	return nil
}

// duration writes seconds in Authelia's notation, in the largest unit that
// divides them: "30m", "12h", "7d".
func duration(seconds int) string {
	for _, u := range []struct {
		size int
		name string
	}{{day, "d"}, {hour, "h"}, {minute, "m"}} {
		if seconds != 0 && seconds%u.size == 0 {
			return fmt.Sprintf("%d%s", seconds/u.size, u.name)
		}
	}
	return fmt.Sprintf("%ds", seconds)
}

func sessionDoc(st store.AutheliaSettings, cookies []m) m {
	var rememberMe any = -1 // no "remember me" on the sign-in page
	if st.RememberMe != 0 {
		rememberMe = duration(st.RememberMe)
	}
	return m{
		"name":        "marineris_auth_session",
		"same_site":   "lax",
		"inactivity":  duration(st.Inactivity),
		"expiration":  duration(st.Expiration),
		"remember_me": rememberMe,
		"cookies":     cookies,
		// Sessions live in Valkey, not in Authelia's memory: restarting
		// Authelia (every configuration change, upgrades) keeps everyone
		// signed in.
		"redis": m{"host": SessionStoreHost, "port": 6379},
	}
}

// passwordPolicyDoc: Authelia accepts a length rule or a strength score, not
// both. Marineris's own password pages, the only ones that can change a
// password (the users file is read-only to Authelia), enforce both.
func passwordPolicyDoc(st store.AutheliaSettings) m {
	if st.PasswordMinScore != 0 {
		return m{"zxcvbn": m{"enabled": true, "min_score": st.PasswordMinScore}}
	}
	return m{"standard": m{"enabled": true, "min_length": st.PasswordMinLength, "max_length": 256}}
}
