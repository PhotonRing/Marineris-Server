package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// breakHistory makes storing an applied version fail, until repair is called.
func (e *env) breakHistory() (repair func()) {
	e.t.Helper()
	e.srv.Wait()
	db := e.openDB()
	if _, err := db.Exec("CREATE TRIGGER full_history BEFORE INSERT ON config_history WHEN NEW.status = 'applied' BEGIN SELECT RAISE(ABORT, 'disk full'); END"); err != nil {
		e.t.Fatal(err)
	}
	return func() {
		if _, err := db.Exec("DROP TRIGGER full_history"); err != nil {
			e.t.Fatal(err)
		}
	}
}

// Undoing Bob's failed change leaves alone the suspension that the Owner's
// caused while Bob's was waiting for it.
func TestUndoingAChangeKeepsTheSuspensionsOfOthers(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	mustSave(t, owner, "totp: {issuer: Olympus}")
	e.autheliaRefuses("issuer is odd", "Olympus", "inactivity: 15m")
	e.caddyRefuses("bobs.example.com", errors.New("caddy: admin API unreachable"))

	entered, release := make(chan struct{}), make(chan struct{})
	first := true
	e.docker.mu.Lock()
	e.docker.onRun = func() {
		if first {
			first = false
			close(entered)
			<-release
		}
	}
	e.docker.mu.Unlock()
	settings, route := make(chan resp, 1), make(chan resp, 1)
	go func() {
		settings <- owner.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900}))
	}()
	<-entered
	go func() {
		route <- bob.do("POST", "/api/routes", routeTo("bobs", "spa", map[string]any{"folder": "bobs"}))
	}()
	for stored := false; !stored; time.Sleep(5 * time.Millisecond) {
		rs, err := e.store.ListRoutes(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			stored = stored || r.Name == "bobs"
		}
	}
	time.Sleep(100 * time.Millisecond) // his apply waits for the Owner's
	close(release)
	if r := <-settings; r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
	if r := <-route; r.Status != 502 {
		t.Fatalf("route: %d %s", r.Status, r.Raw)
	}
	if len(suspendedOf(t, owner)) != 1 || strings.Contains(e.autheliaFile(), "Olympus") {
		t.Errorf("suspended: %v, Authelia has\n%s", suspendedOf(t, owner), e.autheliaFile())
	}
	if got := e.overrideAudit(); strings.Contains(got, "unsuspend") {
		t.Errorf("audit:\n%s", got)
	}
}

// The component runs a change, but its version cannot be recorded: the change
// is not stored, so the component must not keep it.
func TestAChangeThatCannotBeRecordedIsUndone(t *testing.T) {
	t.Parallel()
	const caddy, authelia = "/api/config/overrides/caddy", "/api/config/overrides/authelia"
	for name, tc := range map[string]struct {
		change func(e *env, owner *client, caddyVersion, autheliaVersion int64) resp
	}{
		"save Caddy's": {func(_ *env, c *client, _, _ int64) resp {
			return c.do("PUT", caddy, text(ops(addSite("new.other.org"))))
		}},
		"save Authelia's":   {func(_ *env, c *client, _, _ int64) resp { return c.do("PUT", authelia, text("theme: grey")) }},
		"delete Caddy's":    {func(_ *env, c *client, _, _ int64) resp { return c.do("DELETE", caddy, nil) }},
		"delete Authelia's": {func(_ *env, c *client, _, _ int64) resp { return c.do("DELETE", authelia, nil) }},
		"settings": {func(_ *env, c *client, _, _ int64) resp {
			return c.do("PUT", autheliaSettingsPath, autheliaSettings(map[string]any{"inactivity": 900}))
		}},
		"restore Caddy":    {func(_ *env, c *client, id, _ int64) resp { return restore(c, id) }},
		"restore Authelia": {func(_ *env, c *client, _, id int64) resp { return restore(c, id) }},
		"restore Caddy before 0.2.3": {func(e *env, c *client, id, _ int64) resp {
			e.forgetInputs(id)
			return restore(c, id)
		}},
		"restore Authelia before 0.2.3": {func(e *env, c *client, _, id int64) resp {
			e.forgetInputs(id)
			return restore(c, id)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner := caddyEnv(t)
			mustSaveCaddy(t, owner, ops(addSite("old.other.org")))
			mustSave(t, owner, "theme: light")
			oldCaddy, oldAuthelia := e.lastVersion("caddy"), e.lastVersion("authelia")
			mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
			mustSave(t, owner, "theme: dark\ntotp: {issuer: Olympus}")
			state := func() string {
				return e.autheliaFile() + asJSON(e.loaded()) + overrideText(owner, "caddy") + overrideText(owner, "authelia")
			}
			before, audit := state(), e.overrideAudit()
			lastCaddy, lastAuthelia := e.lastApplied("caddy"), e.lastApplied("authelia")

			repair := e.breakHistory()
			if r := tc.change(e, owner, oldCaddy, oldAuthelia); r.Status != 500 {
				t.Errorf("change: %d %s", r.Status, r.Raw)
			}
			if state() != before || e.inactivity() != 1800 {
				t.Errorf("not as before: %d\n%s", e.inactivity(), state())
			}
			// Still there to go back to.
			if e.lastApplied("caddy") != lastCaddy || e.lastApplied("authelia") != lastAuthelia {
				t.Error("no version is the applied one any more")
			}
			if got := strings.TrimPrefix(e.overrideAudit(), audit); strings.Contains(got, "suspend") {
				t.Errorf("audit:\n%s", got)
			}
			repair()
			if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 || state() != before {
				t.Errorf("then: %d %s", r.Status, r.Raw)
			}
		})
	}
}
