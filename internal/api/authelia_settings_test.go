package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/store"
)

const autheliaSettingsPath = "/api/config/authelia/settings"

// autheliaConfig is the part of the written configuration.yml the settings
// change.
type autheliaConfig struct {
	Session struct {
		Inactivity string `yaml:"inactivity"`
		Expiration string `yaml:"expiration"`
		RememberMe any    `yaml:"remember_me"`
	} `yaml:"session"`
	Regulation struct {
		MaxRetries int    `yaml:"max_retries"`
		FindTime   string `yaml:"find_time"`
		BanTime    string `yaml:"ban_time"`
	} `yaml:"regulation"`
	PasswordPolicy map[string]map[string]any `yaml:"password_policy"`
}

// autheliaConfig reads back what the last apply wrote.
func (e *env) autheliaConfig() autheliaConfig {
	e.t.Helper()
	e.srv.Wait()
	return e.readAutheliaConfig()
}

// readAutheliaConfig does not wait for background applies: it is also called
// from within one.
func (e *env) readAutheliaConfig() autheliaConfig {
	b, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		e.t.Fatal(err)
	}
	var doc autheliaConfig
	if err := yaml.Unmarshal(b, &doc); err != nil {
		e.t.Fatal(err)
	}
	return doc
}

// autheliaSettings returns a valid payload (the defaults) with changes.
func autheliaSettings(changes map[string]any) map[string]any {
	b := map[string]any{
		"inactivity": 1800, "expiration": 43200, "remember_me": 0,
		"ban_retries": 5, "ban_window": 600, "ban_time": 1800,
		"password_min_length": 12, "password_min_score": 0,
	}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

func TestAutheliaSettingsReachItsConfiguration(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{
		"inactivity": 900, "expiration": 604800, "remember_me": 2592000,
		"ban_retries": 3, "ban_window": 3600, "ban_time": 86400, "password_min_length": 16,
	}))
	if r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
	c := e.autheliaConfig()
	if c.Session.Inactivity != "15m" || c.Session.Expiration != "7d" || c.Session.RememberMe != "30d" {
		t.Errorf("session: %+v", c.Session)
	}
	if c.Regulation.MaxRetries != 3 || c.Regulation.FindTime != "1h" || c.Regulation.BanTime != "1d" {
		t.Errorf("login ban: %+v", c.Regulation)
	}
	if p := c.PasswordPolicy["standard"]; p["enabled"] != true || p["min_length"] != 16 || p["max_length"] != 256 {
		t.Errorf("password policy: %v", c.PasswordPolicy)
	}

	// The settings are read back, and outlive a later change elsewhere.
	st, _ := owner.do("GET", autheliaSettingsPath, nil).Body["settings"].(map[string]any)
	if st["inactivity"] != 900.0 || st["password_min_length"] != 16.0 {
		t.Errorf("read back: %v", st)
	}
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	if got := e.autheliaConfig().Session.Inactivity; got != "15m" {
		t.Errorf("inactivity after another change: %s", got)
	}
}

// The ranges are those of the spec; the message names the field and its range.
func TestAutheliaSettingsOutsideTheFloorsAreRefused(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	for _, tc := range []struct {
		field   string
		value   int
		message string
	}{
		{"inactivity", 299, "inactivity: must be between 5m and 1d"},
		{"inactivity", 86401, "inactivity: must be between 5m and 1d"},
		{"expiration", 3599, "expiration: must be between 1h and 30d"},
		{"expiration", 2592001, "expiration: must be between 1h and 30d"},
		{"remember_me", 86399, "remember_me: must be between 1d and 30d, or 0 for off"},
		{"remember_me", 2592001, "remember_me: must be between 1d and 30d, or 0 for off"},
		{"remember_me", -1, "remember_me: must be between 1d and 30d, or 0 for off"},
		{"ban_retries", 0, "ban_retries: must be between 3 and 10"},
		{"ban_retries", 2, "ban_retries: must be between 3 and 10"},
		{"ban_retries", 11, "ban_retries: must be between 3 and 10"},
		{"ban_window", 59, "ban_window: must be between 1m and 1h"},
		{"ban_window", 3601, "ban_window: must be between 1m and 1h"},
		{"ban_time", 0, "ban_time: must be between 5m and 7d"},
		{"ban_time", 299, "ban_time: must be between 5m and 7d"},
		{"ban_time", 604801, "ban_time: must be between 5m and 7d"},
		{"password_min_length", 11, "password_min_length: must be between 12 and 64"},
		{"password_min_length", 65, "password_min_length: must be between 12 and 64"},
		{"password_min_score", 5, "password_min_score: must be between 1 and 4, or 0 for off"},
	} {
		r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{tc.field: tc.value}))
		details, _ := r.Body["details"].(map[string]any)
		if r.Status != 400 || r.code() != "invalid" || details["field"] != tc.field || r.Body["error"] != tc.message {
			t.Errorf("%s=%d: %d %s", tc.field, tc.value, r.Status, r.Raw)
		}
	}
	// Each in its range, but not together.
	for field, changes := range map[string]map[string]any{
		"expiration": {"inactivity": 7200, "expiration": 3600},
		"ban_time":   {"ban_window": 1800, "ban_time": 900},
	} {
		r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(changes))
		if details, _ := r.Body["details"].(map[string]any); r.Status != 400 || details["field"] != field {
			t.Errorf("%v: %d %s", changes, r.Status, r.Raw)
		}
	}
	if st, _ := e.store.GetSettings(context.Background()); st.Authelia != store.DefaultAutheliaSettings() {
		t.Errorf("refused settings were stored: %+v", st.Authelia)
	}

	// The ends of every range are accepted.
	for _, ends := range []map[string]any{
		{"inactivity": 300, "expiration": 3600, "remember_me": 86400, "ban_retries": 3, "ban_window": 60, "ban_time": 300, "password_min_length": 12, "password_min_score": 1},
		{"inactivity": 86400, "expiration": 2592000, "remember_me": 2592000, "ban_retries": 10, "ban_window": 3600, "ban_time": 604800, "password_min_length": 64, "password_min_score": 4},
	} {
		if r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(ends)); r.Status != 200 {
			t.Errorf("%v: %d %s", ends, r.Status, r.Raw)
		}
	}
}

// Authelia takes a strength score or a length rule, not both.
func TestAMinimumScoreReplacesTheLengthRuleInAuthelia(t *testing.T) {
	e := usersEnv(t)
	if r := e.signedIn(testUser).do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"password_min_score": 3})); r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
	p := e.autheliaConfig().PasswordPolicy
	if len(p) != 1 || p["zxcvbn"]["enabled"] != true || p["zxcvbn"]["min_score"] != 3 {
		t.Fatalf("password policy: %v", p)
	}
}

func TestWhoMayChangeTheAutheliaSettings(t *testing.T) {
	e := usersEnv(t)
	e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
	owner, dave := e.signedIn(testUser), e.signedIn("dave")
	save := func(c *client, inactivity int) resp {
		return c.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": inactivity}))
	}
	if r := save(owner, 600); r.Status != 200 {
		t.Errorf("Owner: %d %s", r.Status, r.Raw)
	}
	if r := save(dave, 900); r.Status != 200 {
		t.Errorf("Proxy & SSO Administrator: %d %s", r.Status, r.Raw)
	}
	// Another Administrator reads what dave saved, and changes nothing.
	bob := e.signedIn("bob")
	if r := save(bob, 1200); !refused(r) {
		t.Errorf("Administrator saved: %d %s", r.Status, r.Raw)
	}
	r := bob.do("GET", autheliaSettingsPath, nil)
	if st, _ := r.Body["settings"].(map[string]any); r.Status != 200 || st["inactivity"] != 900.0 {
		t.Errorf("Administrator reads: %d %s", r.Status, r.Raw)
	}
	sum, _ := bob.do("GET", "/api/config/summary", nil).Body["authelia"].(map[string]any)
	if got := fmt.Sprint(sum["session"]); got != "map[expiration:12h inactivity:15m]" {
		t.Errorf("Administrator's overview: %s", got)
	}
	carol := e.signedIn("carol")
	if r := carol.do("GET", autheliaSettingsPath, nil); !refused(r) {
		t.Errorf("User reads: %d %s", r.Status, r.Raw)
	}
	if r := save(carol, 1200); !refused(r) {
		t.Errorf("User saved: %d %s", r.Status, r.Raw)
	}

	// An Authelia sign-in alone is not a step-up.
	fresh := e.autheliaClient(testUser)
	fresh.do("GET", "/api/auth/session", nil)
	if r := save(fresh, 1200); r.code() != "reauth_required" {
		t.Errorf("without step-up: %d %s", r.Status, r.Raw)
	}
}

func TestLosingTheRoleEndsThePowerAtOnce(t *testing.T) {
	for _, group := range []string{store.GroupProxyAdmins, store.GroupAdmins} {
		e := usersEnv(t)
		e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
		dave := e.signedIn("dave")
		if r := dave.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900})); r.Status != 200 {
			t.Fatalf("before: %d %s", r.Status, r.Raw)
		}
		if r := e.signedIn(testUser).do("DELETE", fmt.Sprintf("/api/groups/%s/members/%d", group, e.userID("dave")), nil); r.Status != 200 {
			t.Fatalf("leaving %s: %d %s", group, r.Status, r.Raw)
		}
		if r := dave.do("PUT", autheliaSettingsPath, autheliaSettings(nil)); !refused(r) {
			t.Errorf("out of %s, still saved: %d %s", group, r.Status, r.Raw)
		}
	}
}

// autheliaAudit returns the audit entries of the settings, newest first.
func (e *env) autheliaAudit() []string {
	e.t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, a := range entries {
		if a.Action == "authelia.settings" {
			out = append(out, fmt.Sprintf("%s %v %s", a.Actor, a.Success, a.Details))
		}
	}
	return out
}

func TestAutheliaSettingsChangesAreAudited(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	body := autheliaSettings(map[string]any{"inactivity": 900, "remember_me": 604800, "ban_retries": 4})
	for range 2 { // the second save changes nothing
		if r := owner.do("PUT", autheliaSettingsPath, body); r.Status != 200 {
			t.Fatalf("save: %d %s", r.Status, r.Raw)
		}
	}
	got := strings.Join(e.autheliaAudit(), "\n")
	if want := "admin true inactivity: 30m → 15m; remember_me: off → 7d; ban_retries: 5 → 4"; got != want {
		t.Fatalf("audit:\n%s\nwant:\n%s", got, want)
	}
}

// settingsUnchanged checks that neither the store nor Authelia's files kept
// anything of a failed save.
func (e *env) settingsUnchanged() {
	e.t.Helper()
	if st, _ := e.store.GetSettings(context.Background()); st.Authelia != store.DefaultAutheliaSettings() {
		e.t.Errorf("stored: %+v", st.Authelia)
	}
	if got := e.autheliaConfig().Session.Inactivity; got != "30m" {
		e.t.Errorf("configuration.yml has inactivity %s", got)
	}
}

func TestSettingsAutheliaRefusesAreNotStored(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("first apply: %d %s", r.Status, r.Raw)
	}
	e.docker.invalid = "2026-12-21T10:00:00Z  - session: option 'inactivity' is odd"
	r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900}))
	if r.Status != 400 || r.code() != "invalid_config" || !strings.Contains(string(r.Raw), "option 'inactivity' is odd") {
		t.Fatalf("refused by validate-config: %d %s", r.Status, r.Raw)
	}
	e.settingsUnchanged()
	if got := e.autheliaAudit(); len(got) != 1 || !strings.HasPrefix(got[0], "admin false ") {
		t.Errorf("audit: %v", got)
	}
}

func TestSettingsAutheliaDoesNotStartWithAreRolledBack(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("first apply: %d %s", r.Status, r.Raw)
	}
	// Authelia is healthy only with the previous configuration.
	e.configs.AutheliaHealth = func(context.Context) error {
		if e.readAutheliaConfig().Session.Inactivity != "30m" {
			return errors.New("not answering")
		}
		return nil
	}
	r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900}))
	if r.Status != 502 || r.code() != "apply_failed" || !strings.Contains(string(r.Raw), "previous configuration restored") {
		t.Fatalf("unhealthy: %d %s", r.Status, r.Raw)
	}
	e.settingsUnchanged()
}

// The general settings, open to every Administrator, neither show nor touch
// the Authelia settings.
func TestGeneralSettingsLeaveTheAutheliaSettingsAlone(t *testing.T) {
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900})); r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
	bob := e.signedIn("bob")
	st := bob.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["hub_title"] = "Home"
	if r := bob.do("PUT", "/api/settings", st); r.Status != 200 || r.Body["authelia"] != nil {
		t.Fatalf("general settings: %d %s", r.Status, r.Raw)
	}
	if got := e.autheliaConfig().Session.Inactivity; got != "15m" {
		t.Errorf("inactivity after the general settings: %s", got)
	}
	st["authelia"] = autheliaSettings(nil)
	if r := bob.do("PUT", "/api/settings", st); r.Status != 400 {
		t.Errorf("Authelia settings through the general ones: %d %s", r.Status, r.Raw)
	}
}

// Marineris's own password pages apply the policy Authelia is given, and tell
// the page about it.
func TestThePasswordPolicyAppliesWhereverAPasswordIsChosen(t *testing.T) {
	const (
		short = "Valles-Red-26!"        // 14 characters, strong
		weak  = "qwertyuiop1234567890"  // 20 characters, easily guessed
		good  = "Noctis-Olympus-Dust-7" // 21 characters, strong
	)
	for name, tc := range map[string]struct {
		settings map[string]any
		refused  string
		reason   string
	}{
		"length": {map[string]any{"password_min_length": 16}, short, "must be at least 16 characters"},
		"score":  {map[string]any{"password_min_score": 3}, weak, "is too easy to guess"},
		// With a score, Authelia no longer checks the length: Marineris does.
		"both": {map[string]any{"password_min_length": 16, "password_min_score": 3}, short, "must be at least 16 characters"},
	} {
		t.Run(name, func(t *testing.T) {
			e := inviteEnv(t)
			owner := e.signedIn(testUser)
			if r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(tc.settings)); r.Status != 200 {
				t.Fatalf("save: %d %s", r.Status, r.Raw)
			}
			policy := map[string]any{"min_length": 12.0, "min_score": 0.0}
			for k, v := range tc.settings {
				policy[strings.TrimPrefix(k, "password_")] = float64(v.(int))
			}

			_, token := invite(t, owner, map[string]any{"username": "dave", "groups": []string{}})
			if got := e.linkPage(token).do("POST", "/marineris-link/api/read", nil).Body["password_policy"]; fmt.Sprint(got) != fmt.Sprint(policy) {
				t.Errorf("link page: %v, want %v", got, policy)
			}
			if r, _ := e.accept(token, tc.refused); r.Status != 400 || !strings.Contains(string(r.Raw), tc.reason) {
				t.Errorf("Invite: %d %s", r.Status, r.Raw)
			}
			if r, _ := e.accept(token, good); r.Status != 200 {
				t.Errorf("Invite, good password: %d %s", r.Status, r.Raw)
			}

			_, token = resetLink(t, owner, e.userID("bob"), "password")
			if r, _ := e.useReset(token, tc.refused, false); r.Status != 400 || !strings.Contains(string(r.Raw), tc.reason) {
				t.Errorf("Reset link: %d %s", r.Status, r.Raw)
			}
			if r, _ := e.useReset(token, good, false); r.Status != 200 {
				t.Errorf("Reset link, good password: %d %s", r.Status, r.Raw)
			}

			carol := e.signedIn("carol")
			if got := carol.do("GET", "/api/auth/session", nil).Body["password_policy"]; fmt.Sprint(got) != fmt.Sprint(policy) {
				t.Errorf("session: %v, want %v", got, policy)
			}
			change := func(pw string) resp {
				return carol.do("POST", "/api/account/password", map[string]string{"current_password": testPassword, "new_password": pw})
			}
			if r := change(tc.refused); r.Status != 400 || !strings.Contains(string(r.Raw), tc.reason) {
				t.Errorf("Account: %d %s", r.Status, r.Raw)
			}
			if r := change(good); r.Status != 200 {
				t.Errorf("Account, good password: %d %s", r.Status, r.Raw)
			}
		})
	}
}
