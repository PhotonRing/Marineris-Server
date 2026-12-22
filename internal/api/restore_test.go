package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

// lastVersion is the id of the newest version of a component.
func (e *env) lastVersion(component string) int64 {
	e.t.Helper()
	e.srv.Wait()
	vs, err := e.store.ListConfigVersions(context.Background(), component, 1)
	if err != nil || len(vs) == 0 {
		e.t.Fatalf("no %s version: %v", component, err)
	}
	return vs[0].ID
}

func restore(c *client, id int64) resp {
	return c.do("POST", fmt.Sprintf("/api/config/versions/%d/rollback", id), nil)
}

func mustRestore(t *testing.T, c *client, id int64) resp {
	t.Helper()
	r := restore(c, id)
	if r.Status != 200 {
		t.Fatalf("restore: %d %s", r.Status, r.Raw)
	}
	return r
}

func mustSettings(t *testing.T, c *client, changes map[string]any) {
	t.Helper()
	if r := c.do("PUT", autheliaSettingsPath, autheliaSettings(changes)); r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
}

// overrideText is the stored text of a component's Override, "" for none.
func overrideText(c *client, component string) string {
	s, _ := c.do("GET", "/api/config/overrides/"+component, nil).Body["text"].(string)
	return s
}

func (e *env) inactivity() int {
	e.t.Helper()
	st, err := e.store.GetSettings(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return st.Authelia.Inactivity
}

// rollbackAudit is the audit log of restores, newest first.
func (e *env) rollbackAudit() string {
	e.t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 200)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range entries {
		if a.Action == "config.rollback" {
			out = append(out, fmt.Sprintf("%s %s %v: %s", a.Actor, a.Target, a.Success, a.Details))
		}
	}
	return strings.Join(out, "\n")
}

func TestARestoredAutheliaVersionLasts(t *testing.T) {
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	mustSettings(t, owner, map[string]any{"inactivity": 900})
	mustSave(t, owner, "theme: light")
	old := e.lastVersion("authelia")
	mustSettings(t, owner, map[string]any{"inactivity": 1200})
	mustSave(t, owner, "theme: grey")
	mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
	route := func(name string) {
		r := routeTo(name, "spa", map[string]any{"folder": name})
		r["auth"] = "authelia"
		mustRoute(t, bob, "POST", "/api/routes", r)
	}
	route("new")
	e.addUser("zoe")
	loads := e.settledLoads()

	r := mustRestore(t, owner, old)
	if r.Body["override"] != "restored" || r.Body["settings_changed"] != true {
		t.Errorf("answer: %s", r.Raw)
	}
	check := func(when string) {
		t.Helper()
		f := e.autheliaFile()
		if !strings.Contains(f, "theme: light") || !strings.Contains(f, "inactivity: 15m") || !strings.Contains(f, "new.example.com") {
			t.Errorf("%s: Authelia has\n%s", when, f)
		}
		if got := overrideText(owner, "authelia"); got != "theme: light" || e.inactivity() != 900 {
			t.Errorf("%s: stored %q, %d", when, got, e.inactivity())
		}
	}
	check("restored")
	// Caddy has nothing to do with it.
	if e.settledLoads() != loads || !strings.Contains(overrideText(owner, "caddy"), "a.other.org") {
		t.Error("the restore touched Caddy")
	}
	if users, err := e.store.ListUsers(context.Background()); err != nil || !strings.Contains(fmt.Sprint(names(users)), "zoe") {
		t.Errorf("Users: %v %v", names(users), err)
	}
	route("newer")
	check("after the next change")
	if got, want := e.rollbackAudit(), fmt.Sprintf("admin authelia true: version %d; inactivity: 20m → 15m; Override restored", old); got != want {
		t.Errorf("audit: %s\nwant:  %s", got, want)
	}
}

func names(users []*store.User) (out []string) {
	for _, u := range users {
		out = append(out, u.Username)
	}
	return out
}

func TestARestoredCaddyVersionLastsAndLeavesAutheliaAlone(t *testing.T) {
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	none := e.lastVersion("caddy")
	mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
	old := e.lastVersion("caddy")
	mustSaveCaddy(t, owner, ops(addSite("b.other.org")))
	mustSettings(t, owner, map[string]any{"inactivity": 900})
	mustSave(t, owner, "theme: light")
	mustRoute(t, bob, "POST", "/api/routes", routeTo("new", "spa", map[string]any{"folder": "new"}))
	file, restarts := e.autheliaFile(), len(e.docker.actions)

	mustRestore(t, owner, old)
	check := func(when string, has bool) {
		t.Helper()
		cfg := asJSON(e.loaded())
		if strings.Contains(cfg, "a.other.org") != has || strings.Contains(cfg, "b.other.org") || !strings.Contains(cfg, "new.example.com") {
			t.Errorf("%s: Caddy runs %s", when, cfg)
		}
		if strings.Contains(overrideText(owner, "caddy"), "a.other.org") != has {
			t.Errorf("%s: stored %q", when, overrideText(owner, "caddy"))
		}
	}
	check("restored", true)
	if e.autheliaFile() != file || len(e.docker.actions) != restarts || e.inactivity() != 900 || overrideText(owner, "authelia") != "theme: light" {
		t.Error("the restore touched Authelia")
	}
	mustRoute(t, bob, "POST", "/api/routes", routeTo("newer", "spa", map[string]any{"folder": "newer"}))
	check("after the next change", true)

	// One made without an Override.
	if r := mustRestore(t, owner, none); r.Body["override"] != "removed" || r.Body["settings_changed"] != false {
		t.Errorf("answer: %s", r.Raw)
	}
	check("without", false)
	mustRestore(t, owner, none)
	want := fmt.Sprintf(`admin caddy true: version %d; Override unchanged
admin caddy true: version %d; Override removed
admin caddy true: version %d; Override restored`, none, none, old)
	if got := e.rollbackAudit(); got != want {
		t.Errorf("audit:\n%s\nwant:\n%s", got, want)
	}
}

// oldVersion adds a superseded version made from the given settings and
// Override, as an older Marineris with other rules could have left; nil
// settings for one made before inputs were recorded.
func (e *env) oldVersion(component, content string, settings map[string]any, override string) int64 {
	e.t.Helper()
	seal := func(b []byte, ctx string) string {
		s, err := testBox().Seal(b, ctx)
		if err != nil {
			e.t.Fatal(err)
		}
		return s
	}
	v := &store.ConfigVersion{Component: component, Actor: "admin", Reason: "old", Status: store.ConfigSuperseded,
		Content: seal([]byte(content), "config-history:"+component), Overridden: override != ""}
	if settings != nil {
		overrides := map[string]string{}
		if override != "" {
			overrides[component] = override
		}
		b, err := json.Marshal(map[string]any{"authelia": settings, "overrides": overrides, "generated": []byte("{}")})
		if err != nil {
			e.t.Fatal(err)
		}
		v.Inputs = seal(b, "config-history-inputs:"+component)
	}
	if err := e.store.AddConfigVersion(context.Background(), v); err != nil {
		e.t.Fatal(err)
	}
	return v.ID
}

// suspendNow suspends a component's Override and applies without it.
func (e *env) suspendNow(owner *client, component string) {
	e.t.Helper()
	why, err := testBox().Seal([]byte("the first reason"), "override-suspended:"+component)
	if err == nil {
		err = e.store.SuspendOverride(context.Background(), component, why)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		e.t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
}

func TestARestoreThatFailsChangesNothing(t *testing.T) {
	const marker = "olympus-marker"
	good := autheliaSettings(nil)
	for name, tc := range map[string]struct {
		component string
		settings  map[string]any
		override  string
		breakIt   func(*env)
		status    int
		says      string
	}{
		"setting under its floor": {"authelia", autheliaSettings(map[string]any{"ban_retries": 1}), "", nil, 400, "ban_retries: must be between 3 and 10"},
		"key now refused":         {"authelia", good, "server: {address: " + marker + "}", nil, 400, "server"},
		"site gone":               {"caddy", good, ops(op("add_handlers", "site:"+marker+".example.com", noindex)), nil, 400, "no such site"},
		"refused by Authelia": {"authelia", good, "totp: {issuer: " + marker + "}", func(e *env) {
			e.autheliaRefuses("issuer '"+marker+"' is odd", marker)
		}, 400, "is odd"},
		"Authelia does not start": {"authelia", good, "totp: {issuer: " + marker + "}", func(e *env) {
			e.configs.AutheliaHealth = func(context.Context) error {
				if strings.Contains(mustRead(e.t, e), marker) {
					return errors.New("no answer from " + marker)
				}
				return nil
			}
		}, 502, "no answer"},
		"refused by Caddy": {"caddy", good, ops(addSite(marker + ".test")), func(e *env) {
			e.caddyRefuses(marker, &caddy.LoadError{Status: 400, Message: "bad host " + marker})
		}, 400, "bad host"},
		"Caddy unreachable": {"caddy", good, ops(addSite(marker + ".test")), func(e *env) {
			e.caddyRefuses("", errors.New("caddy: admin API unreachable"))
		}, 502, "unreachable"},
	} {
		for _, suspended := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, suspended=%v", name, suspended), func(t *testing.T) {
				t.Parallel()
				e, owner := caddyEnv(t)
				bob := e.signedIn("bob")
				mustSettings(t, owner, map[string]any{"inactivity": 900})
				mustSave(t, owner, "theme: light")
				mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
				if suspended {
					e.suspendNow(owner, tc.component)
				}
				id := e.oldVersion(tc.component, "{}", tc.settings, tc.override)
				state := func() string {
					e.srv.Wait()
					return fmt.Sprint(e.autheliaFile(), asJSON(e.loaded()), e.inactivity(), overrideText(owner, "caddy"), overrideText(owner, "authelia"), suspendedOf(t, owner))
				}
				before, audit := state(), e.overrideAudit()
				if tc.breakIt != nil {
					tc.breakIt(e)
				}
				r := restore(owner, id)
				if r.Status != tc.status || !strings.Contains(string(r.Raw), tc.says) {
					t.Errorf("%d %s", r.Status, r.Raw)
				}
				if state() != before || e.overrideAudit() != audit {
					t.Error("something changed")
				}
				if got, want := e.rollbackAudit(), fmt.Sprintf("admin %s false: version %d", tc.component, id); got != want {
					t.Errorf("audit: %s", got)
				}
				// The others learn nothing of the Override.
				for _, path := range []string{"/api/config/components/" + tc.component + "/history", "/api/overview", "/api/audit", "/api/config/summary"} {
					if raw := string(bob.do("GET", path, nil).Raw); strings.Contains(raw, marker) {
						t.Errorf("%s: %s", path, raw)
					}
				}
				if strings.Contains(e.log.String(), marker) {
					t.Error("in the server log")
				}
			})
		}
	}
}

func TestRestoringAroundASuspension(t *testing.T) {
	for _, tc := range []struct{ component, text string }{
		{"authelia", "theme: light"},
		{"caddy", ops(addSite("a.other.org"))},
	} {
		t.Run(tc.component, func(t *testing.T) {
			t.Parallel()
			e, owner := caddyEnv(t)
			c := tc.component
			save := func(s string) {
				t.Helper()
				if r := owner.do("PUT", "/api/config/overrides/"+c, text(s)); r.Status != 200 {
					t.Fatalf("save: %d %s", r.Status, r.Raw)
				}
			}
			runs := func() bool {
				return strings.Contains(e.autheliaFile()+asJSON(e.loaded()), map[string]string{"authelia": "theme: light", "caddy": "a.other.org"}[c])
			}
			none := e.lastVersion(c)
			save(tc.text)
			applied := e.lastVersion(c)
			e.suspendNow(owner, c)
			without := e.lastVersion(c)

			// Suspended then and now: nothing to change, the reason stays.
			if r := mustRestore(t, owner, without); r.Body["override"] != "suspended" || suspendedOf(t, owner)[c] != "the first reason" {
				t.Errorf("same: %s, %v", r.Raw, suspendedOf(t, owner))
			}
			// Applied then.
			if r := mustRestore(t, owner, applied); r.Body["override"] != "restored" || len(suspendedOf(t, owner)) != 0 || !runs() {
				t.Errorf("applied: %s, %v", r.Raw, suspendedOf(t, owner))
			}
			// Suspended then only.
			if r := mustRestore(t, owner, without); r.Body["override"] != "suspended" || runs() || overrideText(owner, c) != tc.text ||
				suspendedOf(t, owner)[c] != fmt.Sprintf("it was already suspended in version %d, which was restored", without) {
				t.Errorf("suspended: %s, %v", r.Raw, suspendedOf(t, owner))
			}
			// None then.
			if r := mustRestore(t, owner, none); r.Body["override"] != "removed" || overrideText(owner, c) != "" || len(suspendedOf(t, owner)) != 0 {
				t.Errorf("none: %s, %v", r.Raw, suspendedOf(t, owner))
			}
			want := fmt.Sprintf(`admin override.unsuspend %[1]s: version %[2]d restored
admin override.suspend %[1]s: version %[3]d restored
admin override.unsuspend %[1]s: version %[4]d restored
admin override.save %[1]s: `, c, none, without, applied)
			if got := e.overrideAudit(); got != want {
				t.Errorf("audit:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// Made before 0.2.3, without inputs: put back as it was, until the next
// change; what is stored stays.
func TestRestoringAVersionWithoutInputs(t *testing.T) {
	e, owner := caddyEnv(t)
	mustSettings(t, owner, map[string]any{"inactivity": 900})
	mustSave(t, owner, "theme: light")
	mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
	bundle, err := json.Marshal(map[string][]byte{"config": []byte("theme: dark\n"), "users": []byte("users: {}\n")})
	if err != nil {
		t.Fatal(err)
	}
	authelia := e.oldVersion("authelia", string(bundle), nil, "")
	proxy := e.oldVersion("caddy", `{"old": true}`, nil, "")
	inputs := func(component string) (out []any) {
		for _, v := range owner.do("GET", "/api/config/components/"+component+"/history", nil).array() {
			out = append(out, v["has_inputs"])
		}
		return out
	}
	if got := inputs("caddy"); got[0] != false || got[1] != true {
		t.Errorf("has_inputs: %v", got)
	}
	kept := func(when string) {
		t.Helper()
		if e.inactivity() != 900 || overrideText(owner, "authelia") != "theme: light" || !strings.Contains(overrideText(owner, "caddy"), "a.other.org") {
			t.Errorf("%s: the stored inputs changed", when)
		}
	}
	for _, id := range []int64{authelia, proxy} {
		if r := mustRestore(t, owner, id); r.Body["override"] != "unchanged" || r.Body["settings_changed"] != false {
			t.Errorf("answer: %s", r.Raw)
		}
	}
	if e.autheliaFile() != "theme: dark\n" || asJSON(e.loaded()) != `{"old":true}` {
		t.Errorf("Authelia:\n%s\nCaddy: %s", e.autheliaFile(), asJSON(e.loaded()))
	}
	kept("restored")
	// The version this makes has no inputs either.
	if got := inputs("caddy"); got[0] != false {
		t.Errorf("has_inputs of the new one: %v", got)
	}
	want := fmt.Sprintf("admin caddy true: version %d, made before 0.2.3: settings and Override kept\nadmin authelia true: version %d, made before 0.2.3: settings and Override kept", proxy, authelia)
	if got := e.rollbackAudit(); got != want {
		t.Errorf("audit:\n%s", got)
	}
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	kept("applied again")
	if !strings.Contains(e.autheliaFile(), "theme: light") || !strings.Contains(asJSON(e.loaded()), "a.other.org") {
		t.Error("the next change does not come from what is stored")
	}
}

// A version that failed goes through the same checks as any other.
func TestRestoringAVersionThatFailed(t *testing.T) {
	e, owner := caddyEnv(t)
	e.caddyRefuses("a.other.org", errors.New("caddy: admin API unreachable"))
	if r := owner.do("PUT", caddyOverridePath, text(ops(addSite("a.other.org")))); r.Status != 502 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
	failed := e.lastVersion("caddy")
	if r := restore(owner, failed); r.Status != 502 || overrideText(owner, "caddy") != "" {
		t.Errorf("still down: %d %s", r.Status, r.Raw)
	}
	e.caddyRefuses("", nil)
	mustRestore(t, owner, failed)
	if !strings.Contains(asJSON(e.loaded()), "a.other.org") || overrideText(owner, "caddy") == "" {
		t.Error("not restored")
	}
	if r := restore(owner, 9999); r.Status != 404 {
		t.Errorf("no such version: %d", r.Status)
	}
	db, err := os.ReadFile(e.srv.Config.DBPath())
	if err != nil || strings.Contains(string(db), "a.other.org") {
		t.Errorf("the restored Override is stored in clear (%v)", err)
	}
}

// The component already runs the restored version when storing it fails.
func TestARestoreThatCannotBeStoredIsUndone(t *testing.T) {
	for component, override := range map[string]string{"caddy": ops(addSite("a.other.org")), "authelia": "theme: light"} {
		t.Run(component, func(t *testing.T) {
			t.Parallel()
			e, owner := caddyEnv(t)
			if r := owner.do("PUT", "/api/config/overrides/"+component, text(override)); r.Status != 200 {
				t.Fatalf("save: %d %s", r.Status, r.Raw)
			}
			old := e.lastVersion(component)
			e.suspendNow(owner, component)
			mustSettings(t, owner, map[string]any{"inactivity": 900})
			before, audit := e.autheliaFile()+asJSON(e.loaded()), e.overrideAudit()

			// The Authelia settings are written after the Override: neither
			// may be stored alone.
			db, err := sql.Open("sqlite", "file:"+e.srv.Config.DBPath()+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			table := map[string]string{"caddy": "overrides", "authelia": "settings"}[component]
			for _, on := range []string{"INSERT", "UPDATE"} {
				if _, err := db.Exec("CREATE TRIGGER full_" + on + " BEFORE " + on + " ON " + table + " BEGIN SELECT RAISE(ABORT, 'disk full'); END"); err != nil {
					t.Fatal(err)
				}
			}
			if r := restore(owner, old); r.Status != 500 {
				t.Errorf("restore: %d %s", r.Status, r.Raw)
			}
			if e.autheliaFile()+asJSON(e.loaded()) != before {
				t.Error("the restored version still runs")
			}
			if suspendedOf(t, owner)[component] != "the first reason" || e.inactivity() != 900 || e.overrideAudit() != audit {
				t.Errorf("stored: %v, %d\n%s", suspendedOf(t, owner), e.inactivity(), e.overrideAudit())
			}
		})
	}
}
