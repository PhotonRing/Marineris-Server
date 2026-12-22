package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/store"
)

const crowdsecOnPath, crowdsecOffPath = "/api/crowdsec/enable", "/api/crowdsec/disable"

// provisionCrowdSec writes the bouncer key: Caddy enforces Bans from then on.
func (e *env) provisionCrowdSec() {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.srv.Config.BouncerKeyPath()), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.srv.Config.BouncerKeyPath(), []byte("bouncer-key"), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// switchEnv is caddyEnv with CrowdSec enforced by Caddy, and bob signed in.
func switchEnv(t *testing.T) (e *env, owner, bob *client) {
	t.Helper()
	e, owner = caddyEnv(t)
	e.provisionCrowdSec()
	mustDo(t, owner, "POST", "/api/config/apply", nil)
	if got := e.enforcement(owner); got != "says on, enforced" {
		t.Fatalf("at first: %s", got)
	}
	return e, owner, e.signedIn("bob")
}

// enforcement is what the status says, and what Caddy does.
func (e *env) enforcement(c *client) string {
	e.t.Helper()
	says, does := "off", "not enforced"
	if mustDo(e.t, c, "GET", crowdsecStatusPath, nil).Body["enabled"] == true {
		says = "on"
	}
	if strings.Contains(asJSON(e.loaded()), `"handler":"crowdsec"`) {
		does = "enforced"
	}
	return "says " + says + ", " + does
}

// stale makes the last proof of identity of c too old for a step-up.
func (e *env) stale(c *client) {
	e.t.Helper()
	se, err := e.store.GetSession(context.Background(), auth.HashToken(c.cookie))
	if err == nil {
		err = e.store.MarkSessionAuth(context.Background(), se.IDHash, time.Now().Add(-StepUpWindow-time.Minute).UTC())
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) switchAudit() []string { return e.audited("crowdsec.", "%s %s %s%v %s") }

func TestCrowdSecIsTurnedOffWithAStepUpAndOnWithout(t *testing.T) {
	t.Parallel()
	e, _, bob := switchEnv(t)
	e.crowdsec.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour})
	restarts := e.restarts()

	e.stale(bob)
	if r := bob.do("POST", crowdsecOffPath, nil); r.Status != 403 || r.code() != "reauth_required" {
		t.Fatalf("off without a step-up: %d %s", r.Status, r.Raw)
	}
	if got := e.enforcement(bob); got != "says on, enforced" {
		t.Errorf("after the refusal: %s", got)
	}
	bob = e.signedIn("bob")
	if r := mustDo(t, bob, "POST", crowdsecOffPath, nil); r.Body["enabled"] != false {
		t.Errorf("off: %s", r.Raw)
	}
	if got := e.enforcement(bob); got != "says off, not enforced" {
		t.Errorf("turned off: %s", got)
	}
	if got := listed(t, bob); !strings.Contains(got, "198.51.100.7") {
		t.Errorf("Bans while it is off: %q", got)
	}
	mustDo(t, bob, "POST", crowdsecOffPath, nil) // already off: nothing to do

	e.stale(bob)
	if r := mustDo(t, bob, "POST", crowdsecOnPath, nil); r.Body["enabled"] != true {
		t.Errorf("on: %s", r.Raw)
	}
	if got := e.enforcement(bob); got != "says on, enforced" {
		t.Errorf("turned on: %s", got)
	}
	if got, want := e.switchAudit(), []string{"bob crowdsec.on true ", "bob crowdsec.off true "}; !slices.Equal(got, want) {
		t.Errorf("audit: %q", got)
	}
	if n := e.restarts() - restarts; n != 0 {
		t.Errorf("Authelia restarted %d times", n)
	}
}

func TestASwitchThatFailsIsRolledBackAndSaysSo(t *testing.T) {
	t.Parallel()
	e, _, bob := switchEnv(t)
	for _, tc := range []struct{ path, before, still string }{
		{crowdsecOffPath, "says on, enforced", "CrowdSec stays on"},
		{crowdsecOnPath, "says off, not enforced", "CrowdSec stays off"},
	} {
		e.caddyRefuses("", errors.New("simulated Caddy failure"))
		if r := bob.do("POST", tc.path, nil); r.Status != 502 || r.code() != "apply_failed" || !strings.Contains(fmt.Sprint(r.Body["error"]), tc.still+": caddy: apply failed: simulated Caddy failure") {
			t.Errorf("%s: %d %s", tc.path, r.Status, r.Raw)
		}
		e.caddyRefuses("", nil)
		if got := e.enforcement(bob); got != tc.before {
			t.Errorf("%s failed: %s, want %s", tc.path, got, tc.before)
		}
		if got := e.switchAudit()[0]; !strings.HasSuffix(got, " false not applied: "+tc.still) {
			t.Errorf("audit: %q", got)
		}
		mustDo(t, bob, "POST", crowdsecOffPath, nil) // for the second case
	}
}

// Refused before anything is saved: the whole configuration would be invalid.
func TestASwitchThatIsRefusedIsAudited(t *testing.T) {
	t.Parallel()
	e, _, bob := switchEnv(t)
	if _, err := e.store.UpdateSettings(context.Background(), func(s *store.Settings) error { s.ACMEDirectory = "http://ca.example.com"; return nil }); err != nil {
		t.Fatal(err)
	}
	if r := bob.do("POST", crowdsecOffPath, nil); r.Status != 400 || r.code() != "invalid_config" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if got := e.enforcement(bob); got != "says on, enforced" {
		t.Error(got)
	}
	if got, want := e.switchAudit(), []string{"bob crowdsec.off false not applied: CrowdSec stays on"}; !slices.Equal(got, want) {
		t.Errorf("audit: %q", got)
	}
}

func TestTheGeneralSettingsLeaveCrowdSecAlone(t *testing.T) {
	t.Parallel()
	e, _, bob := switchEnv(t)
	put := func(value any) resp {
		t.Helper()
		st := mustDo(t, bob, "GET", "/api/settings", nil).Body
		delete(st, "setup_complete")
		if st["crowdsec_enabled"] = value; value == nil {
			delete(st, "crowdsec_enabled")
		}
		return bob.do("PUT", "/api/settings", st)
	}
	for _, on := range []bool{true, false} {
		if !on {
			mustDo(t, bob, "POST", crowdsecOffPath, nil)
		}
		before := e.enforcement(bob)
		r := put(!on)
		if r.Status != 400 || r.field() != "crowdsec_enabled" || !strings.Contains(fmt.Sprint(r.Body["error"]), "on the CrowdSec page") {
			t.Errorf("on=%v, another value: %d %s", on, r.Status, r.Raw)
		}
		if got := e.audited("settings.update", "%s %s %s %v %s")[0]; got != "bob settings.update crowdsec false crowdsec_enabled: invalid" {
			t.Errorf("audit: %q", got)
		}
		for _, same := range []any{on, nil} {
			if r := put(same); r.Status != 200 {
				t.Errorf("on=%v, sent %v: %d %s", on, same, r.Status, r.Raw)
			}
		}
		if got := e.enforcement(bob); got != before {
			t.Errorf("the general settings changed it: %s, was %s", got, before)
		}
	}
}

func TestOnlyAdministratorsTurnCrowdSecOnAndOff(t *testing.T) {
	t.Parallel()
	e, owner, _ := switchEnv(t)
	carol := e.signedIn("carol")
	for _, path := range []string{crowdsecOffPath, crowdsecOnPath} {
		if r := carol.do("POST", path, nil); !refused(r) {
			t.Errorf("%s as a User who is not an Administrator: %d %s", path, r.Status, r.Raw)
		}
	}
	if got := e.enforcement(owner); got != "says on, enforced" {
		t.Error(got)
	}
	mustDo(t, owner, "POST", crowdsecOffPath, nil)
	if got := e.enforcement(owner); got != "says off, not enforced" {
		t.Errorf("turned off by the Owner: %s", got)
	}
}

// Upgrading from 0.2.5, whose Settings held the switch.
func TestUpgradeFrom025KeepsTheCrowdSecSwitch(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		e := newEnvWith(t, func(path string) {
			seed01x(t, path)
			db, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', ?)`,
				fmt.Sprintf(`{"setup_complete":true,"acme_email":"ops@example.com","ui_host":%q,"ui_protect_with_authelia":true,"auth_subdomain":"auth","crowdsec_enabled":%v}`, uiHost, on)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO domains(name, wildcard, created_at, updated_at) VALUES ('example.com', 0, ?, ?)`, time.Now().UTC(), time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		})
		e.provisionCrowdSec()
		bob := e.signedIn("bob")
		mustDo(t, bob, "POST", "/api/config/apply", nil)
		want := map[bool]string{true: "says on, enforced", false: "says off, not enforced"}[on]
		if got := e.enforcement(bob); got != want {
			t.Errorf("0.2.5 with it on=%v: %s", on, got)
		}
	}
}
