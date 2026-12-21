package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	autheliaOverridePath = "/api/config/overrides/authelia"
	autheliaPreviewPath  = "/api/config/components/authelia/preview"
)

func text(s string) map[string]any { return map[string]any{"text": s} }

// overrideEnv is usersEnv with Authelia's configuration applied once.
func overrideEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("first apply: %d %s", r.Status, r.Raw)
	}
	return e, owner
}

// autheliaFile is the whole configuration.yml, as written.
func (e *env) autheliaFile() string {
	e.t.Helper()
	e.srv.Wait()
	b, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) autheliaDoc() map[string]any {
	e.t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(e.autheliaFile()), &doc); err != nil {
		e.t.Fatal(err)
	}
	return doc
}

func mustSave(t *testing.T, c *client, override string) {
	t.Helper()
	if r := c.do("PUT", autheliaOverridePath, text(override)); r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
}

func TestAutheliaOverrideIsMergedAndKept(t *testing.T) {
	e, owner := overrideEnv(t)
	const override = `# my options
theme: light
totp: {issuer: Olympus, skew: 2, allowed_periods: [30, 60]}
webauthn:
  selection_criteria: {user_verification: required}
definitions:
  network: {home: [192.168.1.0/24]}
`
	mustSave(t, owner, override)
	doc := e.autheliaDoc()
	totp := doc["totp"].(map[string]any)
	if doc["theme"] != "light" || totp["issuer"] != "Olympus" || totp["skew"] != 2 || totp["digits"] != 6 || fmt.Sprint(totp["allowed_periods"]) != "[30 60]" {
		t.Errorf("merged: theme %v, totp %v", doc["theme"], totp)
	}
	wa := doc["webauthn"].(map[string]any)
	if got := fmt.Sprint(wa["selection_criteria"]); got != "map[discoverability:required user_verification:required]" || wa["enable_passkey_login"] != true {
		t.Errorf("webauthn: %v", wa)
	}
	if got := fmt.Sprint(doc["definitions"]); got != "map[network:map[home:[192.168.1.0/24]]]" {
		t.Errorf("definitions: %s", got)
	}

	// A list replaces the one before it, and nothing of the last text stays.
	mustSave(t, owner, "totp: {allowed_periods: [30]}")
	doc = e.autheliaDoc()
	if got := fmt.Sprint(doc["totp"].(map[string]any)["allowed_periods"]); got != "[30]" || doc["theme"] != "dark" {
		t.Errorf("second text: %s, theme %v", got, doc["theme"])
	}

	// Kept through a change elsewhere.
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900})); r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
	if f := e.autheliaFile(); !strings.Contains(f, "allowed_periods") || !strings.Contains(f, "inactivity: 15m") || !strings.Contains(f, "auth.example.com") {
		t.Errorf("after other changes:\n%s", f)
	}

	// Read back as written, and deleted.
	r := owner.do("GET", autheliaOverridePath, nil)
	if r.Body["text"] != "totp: {allowed_periods: [30]}" || r.Body["set"] != true || r.Body["updated_by"] != testUser || r.Body["updated_at"] == nil {
		t.Errorf("read: %s", r.Raw)
	}
	owner.do("PUT", autheliaSettingsPath, autheliaSettings(nil))
	if r := owner.do("DELETE", autheliaOverridePath, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	in, err := e.configs.AutheliaInput(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	generated, _, err := authelia.Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if f := e.autheliaFile(); f != string(generated) || strings.Contains(f, "allowed_periods") {
		t.Errorf("after the delete:\n%s", f)
	}
	if r := owner.do("GET", autheliaOverridePath, nil); r.Status != 200 || r.Body["set"] != false {
		t.Errorf("read after the delete: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("DELETE", autheliaOverridePath, nil); r.Status != 404 {
		t.Errorf("second delete: %d %s", r.Status, r.Raw)
	}
}

// The refused keys are listed in internal/authelia's tests; here, what the
// editor is told.
func TestARefusedAutheliaOverrideNamesItsKey(t *testing.T) {
	e, owner := overrideEnv(t)
	generated := e.autheliaFile()
	for _, tc := range []struct{ override, key string }{
		{"access_control: {default_policy: bypass}", "access_control.default_policy"},
		{"regulation: {max_retries: 0}", "regulation.max_retries"},
		{"totp: &t {name: x}\nsession: {<<: *t}", "session.name"},
		{"totp: {skew: 3}", "totp.skew"},
		{"log: {level: debug}", "log.level"},
		{"theme: [", ""},
		{" \n", ""},
	} {
		r := owner.do("PUT", autheliaOverridePath, text(tc.override))
		details, _ := r.Body["details"].(map[string]any)
		message, _ := r.Body["error"].(string)
		if r.Status != 400 || r.code() != "override_refused" || details["key"] != tc.key || !strings.HasPrefix(message, tc.key) || message == "" {
			t.Errorf("%.80q: %d %s", tc.override, r.Status, r.Raw)
		}
		// Preview refuses the same, with the same words.
		p := owner.do("POST", autheliaPreviewPath, map[string]any{"override": tc.override})
		if p.Status != 200 || p.Body["valid"] != false || fmt.Sprint(p.Body["errors"]) != "["+message+"]" {
			t.Errorf("preview of %.80q: %d %s", tc.override, p.Status, p.Raw)
		}
	}
	if r := owner.do("GET", autheliaOverridePath, nil); r.Body["set"] != false {
		t.Errorf("a refused Override was stored: %s", r.Raw)
	}
	if e.autheliaFile() != generated {
		t.Error("a refused Override reached Authelia")
	}
	// One second factor may go, and the log may say less.
	mustSave(t, owner, "totp: {disable: true}\nlog: {level: warn}")
}

func TestAnOverrideAutheliaRefusesIsNotStored(t *testing.T) {
	e, owner := overrideEnv(t)
	generated := e.autheliaFile()
	e.docker.invalid = "2026-12-21T10:00:00Z  - totp: option 'algorithm' must be one of"
	r := owner.do("PUT", autheliaOverridePath, text("totp: {algorithm: md5}"))
	if r.Status != 400 || r.code() != "invalid_config" || !strings.Contains(string(r.Raw), "option 'algorithm'") {
		t.Fatalf("refused by validate-config: %d %s", r.Status, r.Raw)
	}
	e.docker.invalid = ""

	// Authelia is healthy only without the Override.
	e.configs.AutheliaHealth = func(context.Context) error {
		if e.readAutheliaConfig(); strings.Contains(mustRead(t, e), "Olympus") {
			return errors.New("not answering")
		}
		return nil
	}
	r = owner.do("PUT", autheliaOverridePath, text("totp: {issuer: Olympus}"))
	if r.Status != 502 || !strings.Contains(string(r.Raw), "not answering") || !strings.Contains(string(r.Raw), "previous configuration restored") {
		t.Fatalf("unhealthy: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", autheliaOverridePath, nil); r.Body["set"] != false {
		t.Errorf("stored: %s", r.Raw)
	}
	if e.autheliaFile() != generated {
		t.Error("configuration.yml changed")
	}
}

// mustRead reads configuration.yml without waiting for background applies.
func mustRead(t *testing.T, e *env) string {
	b, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func TestPreviewShowsTheDiffAndAppliesNothing(t *testing.T) {
	e, owner := overrideEnv(t)
	mustSave(t, owner, "totp: {issuer: Olympus}")
	state := func() string {
		e.docker.mu.Lock()
		defer e.docker.mu.Unlock()
		st, _ := e.store.GetSettings(context.Background())
		vs, _ := e.store.ListConfigVersions(context.Background(), "authelia", 100)
		o, _ := e.store.GetOverride(context.Background(), "authelia")
		return fmt.Sprint(mustRead(t, e), st.Authelia, len(vs), o.UpdatedAt, len(e.docker.actions))
	}
	before := state()
	preview := func(body map[string]any) (bool, string, string) {
		t.Helper()
		r := owner.do("POST", autheliaPreviewPath, body)
		if r.Status != 200 {
			t.Fatalf("preview: %d %s", r.Status, r.Raw)
		}
		return r.Body["valid"].(bool), fmt.Sprint(r.Body["errors"]), r.Body["diff"].(string)
	}

	// Against the generated configuration, not the Override in place.
	valid, errs, diff := preview(map[string]any{"override": "theme: light"})
	if !valid || errs != "[]" || !strings.Contains(diff, "\n-theme: dark\n+theme: light\n") || strings.Contains(diff, "Olympus") {
		t.Errorf("Override: %v %s\n%s", valid, errs, diff)
	}
	// Settings: against the present configuration, the Override included.
	valid, _, diff = preview(map[string]any{"settings": autheliaSettings(map[string]any{"inactivity": 900})})
	if !valid || !strings.Contains(diff, "\n-    inactivity: 30m\n+    inactivity: 15m\n") || strings.Contains(diff, "-    issuer") || strings.Contains(diff, "+    issuer") {
		t.Errorf("settings: %v\n%s", valid, diff)
	}
	if valid, errs, _ = preview(map[string]any{"settings": autheliaSettings(map[string]any{"inactivity": 1})}); valid || !strings.Contains(errs, "inactivity: must be between 5m and 1d") {
		t.Errorf("settings out of range: %v %s", valid, errs)
	}
	if valid, _, diff = preview(map[string]any{"override": "theme: dark"}); !valid || diff != "" {
		t.Errorf("no change: %v %q", valid, diff)
	}
	e.docker.invalid = "2026-12-21T10:00:00Z  - option 'theme' must be one of"
	if valid, errs, diff = preview(map[string]any{"override": "theme: pink"}); valid || !strings.Contains(errs, "option 'theme'") || !strings.Contains(diff, "+theme: pink") {
		t.Errorf("refused by Authelia: %v %s\n%s", valid, errs, diff)
	}
	for _, body := range []map[string]any{{}, {"override": "theme: light", "settings": autheliaSettings(nil)}} {
		if r := owner.do("POST", autheliaPreviewPath, body); r.Status != 400 {
			t.Errorf("%v: %d %s", body, r.Status, r.Raw)
		}
	}
	if after := state(); after != before {
		t.Errorf("Preview changed something:\n%s\nwas:\n%s", after, before)
	}
}

func TestWhoMayReadAndChangeTheOverride(t *testing.T) {
	e, owner := overrideEnv(t)
	e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
	dave := e.signedIn("dave")
	mustSave(t, owner, "theme: light")
	mustSave(t, dave, "theme: grey")
	if r := owner.do("GET", autheliaOverridePath, nil); r.Body["text"] != "theme: grey" || r.Body["updated_by"] != "dave" {
		t.Errorf("Owner reads: %s", r.Raw)
	}

	calls := func(c *client) map[string]resp {
		return map[string]resp{
			"read":    c.do("GET", autheliaOverridePath, nil),
			"save":    c.do("PUT", autheliaOverridePath, text("theme: dark")),
			"preview": c.do("POST", autheliaPreviewPath, map[string]any{"override": "theme: dark"}),
			"delete":  c.do("DELETE", autheliaOverridePath, nil),
		}
	}
	for _, name := range []string{"bob", "carol"} { // an Administrator, a User
		for what, r := range calls(e.signedIn(name)) {
			if !refused(r) {
				t.Errorf("%s may %s: %d %s", name, what, r.Status, r.Raw)
			}
		}
	}
	// Writes need a step-up.
	fresh := e.autheliaClient(testUser)
	fresh.do("GET", "/api/auth/session", nil)
	for what, r := range calls(fresh) {
		if want := what == "save" || what == "delete"; (r.code() == "reauth_required") != want {
			t.Errorf("without step-up, %s: %d %s", what, r.Status, r.Raw)
		}
	}
	// Out of proxy-admins: over at once.
	if r := owner.do("DELETE", fmt.Sprintf("/api/groups/%s/members/%d", store.GroupProxyAdmins, e.userID("dave")), nil); r.Status != 200 {
		t.Fatalf("leaving: %d %s", r.Status, r.Raw)
	}
	for what, r := range calls(dave) {
		if !refused(r) {
			t.Errorf("former Proxy & SSO Administrator may %s: %d %s", what, r.Status, r.Raw)
		}
	}
	// Caddy has none yet.
	if r := owner.do("PUT", "/api/config/overrides/caddy", text("[]")); r.Status != 404 {
		t.Errorf("Caddy Override: %d %s", r.Status, r.Raw)
	}
}

// Another Administrator knows of the Override but meets its text nowhere: not
// in the configuration, its history, an error, the audit log or the log of
// the server's container.
func TestOverrideTextNeverReachesOtherAdministrators(t *testing.T) {
	const marker = "Olympus-Marker"
	e, owner := overrideEnv(t)
	bob := e.signedIn("bob")
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	mustSave(t, owner, "totp: {issuer: "+marker+"}")

	check := func(step string) {
		t.Helper()
		e.srv.Wait()
		seen := func(what string, raw []byte) {
			if strings.Contains(string(raw), marker) || strings.Contains(string(raw), base64.StdEncoding.EncodeToString([]byte(marker))[:12]) {
				t.Errorf("%s: %s shows the Override: %s", step, what, raw)
			}
		}
		for _, rt := range e.srv.Routes() {
			if rt.Method != "GET" {
				continue
			}
			path := strings.ReplaceAll(rt.Pattern, "{component}", "authelia")
			if !strings.Contains(path, "{") {
				seen(path, bob.do("GET", path, nil).Raw)
			}
		}
		shownToOwner := false
		for _, component := range []string{"authelia", "caddy"} {
			for _, v := range bob.do("GET", "/api/config/components/"+component+"/history", nil).array() {
				path := fmt.Sprintf("/api/config/versions/%v", v["id"])
				r := bob.do("GET", path, nil)
				if r.Status != 200 || r.Body["content"] == "" {
					t.Errorf("%s: %d %s", path, r.Status, r.Raw)
				}
				seen(path, r.Raw)
				if strings.Contains(string(r.Raw), "$argon2id$") || strings.Contains(string(r.Raw), "JGFyZ29uMmlk") {
					t.Errorf("%s shows a password hash", path)
				}
				shownToOwner = shownToOwner || strings.Contains(string(owner.do("GET", path, nil).Raw), marker)
			}
		}
		if !shownToOwner {
			t.Errorf("%s: the Owner does not see the Override in the history", step)
		}
		seen("the server log", []byte(e.log.String()))
	}
	check("applied")
	cur := bob.do("GET", "/api/config/components/authelia/current", nil).Body["content"].(string)
	if !strings.Contains(cur, "issuer: Marineris") || !strings.Contains(cur, "bob:") {
		t.Errorf("generated configuration:\n%s", cur)
	}
	if s := string(owner.do("GET", "/api/config/components/authelia/current", nil).Raw); !strings.Contains(s, marker) {
		t.Error("the Owner does not see the merged configuration")
	}
	sum, _ := bob.do("GET", "/api/config/summary", nil).Body["overrides"].(map[string]any)
	if o, _ := sum["authelia"].(map[string]any); o["set"] != true || o["updated_by"] != testUser || o["suspended"] != false || len(o) != 4 {
		t.Errorf("what bob knows of it: %v", sum)
	}

	// A change of bob's that Authelia refuses with and without the Override:
	// he reads why it refuses the generated configuration.
	route := map[string]any{"name": "ops", "host": "ops.example.com", "kind": "external", "target": map[string]any{"url": "http://10.0.0.9"}, "auth": "authelia", "enabled": true}
	e.autheliaRefuses("storage: broken")
	r := bob.do("POST", "/api/routes", route)
	if r.Status != 502 || r.code() != "apply_failed" || !strings.Contains(string(r.Raw), "storage: broken") {
		t.Errorf("refused route: %d %s", r.Status, r.Raw)
	}
	check("refused by validation")
	alerts := func(c *client) string { return fmt.Sprint(c.do("GET", "/api/overview", nil).Body["alerts"]) }
	if !strings.Contains(alerts(owner), "configuration change failed") || !strings.Contains(alerts(bob), "configuration change failed") {
		t.Errorf("Dashboard: Owner %s, bob %s", alerts(owner), alerts(bob))
	}
	e.autheliaRefuses("")

	// And one Authelia does not start with, whatever its files.
	health := e.configs.AutheliaHealth
	e.configs.AutheliaHealth = func(context.Context) error {
		if strings.Contains(mustRead(t, e), marker) {
			return errors.New("issuer " + marker)
		}
		return errors.New("not answering")
	}
	r = bob.do("POST", "/api/routes", route)
	if r.Status != 502 || strings.Contains(string(r.Raw), marker) {
		t.Errorf("unhealthy route: %d %s", r.Status, r.Raw)
	}
	e.configs.AutheliaHealth = health
	check("not healthy")

	// Deleted, then an old version restored: the file has it, the store not.
	var id any
	for _, v := range owner.do("GET", "/api/config/components/authelia/history", nil).array() {
		if v["reason"] == "Override saved" {
			id = v["id"]
		}
	}
	if r := owner.do("DELETE", autheliaOverridePath, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("POST", fmt.Sprintf("/api/config/versions/%v/rollback", id), nil); r.Status != 200 {
		t.Fatalf("restore: %d %s", r.Status, r.Raw)
	}
	if !strings.Contains(e.autheliaFile(), marker) {
		t.Fatal("the restored version has no Override")
	}
	check("restored")

	db, err := os.ReadFile(e.srv.Config.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(db), "issuer: "+marker) {
		t.Error("the Override is stored in clear")
	}
}

func TestOverrideChangesAreAuditedWithoutTheirText(t *testing.T) {
	e, owner := overrideEnv(t)
	mustSave(t, owner, "theme: light")
	e.docker.invalid = "2026-12-21T10:00:00Z  - option 'theme' cannot be 'grey'"
	owner.do("PUT", autheliaOverridePath, text("theme: grey"))
	e.docker.invalid = ""
	owner.do("DELETE", autheliaOverridePath, nil)
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range entries {
		if strings.HasPrefix(a.Action, "override.") {
			got = append(got, fmt.Sprintf("%s %s %s %v %q", a.Actor, a.Action, a.Target, a.Success, a.Details))
		}
	}
	want := `admin override.delete authelia true ""
admin override.save authelia false ""
admin override.save authelia true ""`
	if strings.Join(got, "\n") != want {
		t.Errorf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
}

// Each version of both components says what it was made from (restored by a
// later rollback).
func TestVersionsRecordTheirInputs(t *testing.T) {
	e, owner := overrideEnv(t)
	inputs := func(component string) string {
		t.Helper()
		v, err := e.store.LastAppliedConfig(context.Background(), component)
		if err != nil {
			t.Fatal(err)
		}
		b, err := testBox().Open(v.Inputs, "config-history-inputs:"+component)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mustSave(t, owner, "theme: light # one")
	if r := owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900})); r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
	if got := inputs("authelia"); !strings.Contains(got, `"inactivity":900`) || !strings.Contains(got, `"overrides":{"authelia":"theme: light # one"}`) {
		t.Errorf("Authelia: %s", got)
	}
	// Same result, other text: recorded, without a restart.
	restarts := len(e.docker.actions)
	mustSave(t, owner, "theme: light # two")
	if got := inputs("authelia"); !strings.Contains(got, "# two") || len(e.docker.actions) != restarts {
		t.Errorf("comment changed: %s, %d restarts", got, len(e.docker.actions)-restarts)
	}
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	if got := inputs("caddy"); !strings.Contains(got, `"inactivity":900`) || !strings.Contains(got, "# two") {
		t.Errorf("Caddy: %s", got)
	}
}
