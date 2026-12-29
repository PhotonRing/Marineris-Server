package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// noticesIn are the Alerts, the Suggestions, or both, of the Status dashboard,
// as one reading gives them, each with its "kind".
func noticesIn(t *testing.T, c *client, kinds ...string) []map[string]any {
	t.Helper()
	overview := mustDo(t, c, "GET", "/api/overview", nil).Body
	var out []map[string]any
	for _, kind := range kinds {
		list, ok := overview[kind].([]any)
		if !ok {
			t.Fatalf("the overview has no list of %s", kind)
		}
		for _, n := range list {
			n := n.(map[string]any)
			n["kind"] = kind
			out = append(out, n)
		}
	}
	return out
}

// toldOf are the Alerts and Suggestions whose message contains part, one line
// each: kind, level, link, code, message.
func toldOf(t *testing.T, c *client, part string) string {
	t.Helper()
	var out []string
	for _, n := range noticesIn(t, c, "alerts", "suggestions") {
		if m := n["message"].(string); strings.Contains(m, part) {
			code, _ := n["code"].(string)
			out = append(out, fmt.Sprintf("%s %s %s %s: %s", n["kind"], n["level"], n["link"], code, m))
		}
	}
	return strings.Join(out, "\n")
}

// autheliaChangeFails makes Authelia refuse a change of its configuration.
func autheliaChangeFails(e *env, c *client) {
	e.t.Helper()
	e.autheliaRefuses("storage: broken")
	r := c.do("POST", "/api/routes", map[string]any{"name": "ops", "host": "ops.example.com", "kind": "external",
		"target": map[string]any{"url": "http://10.0.0.9"}, "auth": "authelia", "enabled": true})
	if r.code() != "apply_failed" {
		e.t.Fatalf("the change: %d %s", r.Status, r.Raw)
	}
}

// Each notice of the Status dashboard: an Alert when something is wrong, a
// Suggestion when the setup could be better, and where to act.
func TestEachNoticeIsAnAlertOrASuggestion(t *testing.T) {
	t.Parallel()
	settings := func(change func(*store.Settings)) func(*env, *client) {
		return func(e *env, _ *client) {
			if _, err := e.store.UpdateSettings(context.Background(), func(s *store.Settings) error { change(s); return nil }); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	profile := func(e *env, c *client) {
		mustDo(e.t, c, "POST", "/api/dns/profiles", map[string]any{"name": "CF", "provider": "cloudflare", "config": map[string]string{"api_token": "cf-token-secret"}})
	}
	for name, tc := range map[string]struct {
		breaks     func(*env, *client)
		part, want string
	}{
		"Docker": {func(e *env, _ *client) { e.docker.listErr = errors.New("the daemon does not answer") },
			"Docker", "alerts critical /containers : Docker is not reachable"},
		"Docker, hanging": {func(e *env, _ *client) { e.docker.listHangs.Store(true) },
			"Docker", "alerts critical /containers : Docker is not reachable"},
		"CrowdSec": {func(e *env, _ *client) { e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true }) },
			"CrowdSec", "alerts critical /crowdsec : CrowdSec does not answer. Your routes still work"},
		"Caddy's configuration": {func(e *env, c *client) {
			e.caddyRefuses("", errors.New("broken"))
			c.do("POST", "/api/config/apply", nil)
		}, "configuration change failed", "alerts warning /proxy : The last caddy configuration change failed: "},
		"Authelia's configuration": {func(e *env, c *client) {
			mustDo(e.t, c, "POST", "/api/domains", map[string]any{"name": "example.com"})
			autheliaChangeFails(e, c)
		}, "configuration change failed", "alerts warning /proxy : The last authelia configuration change failed: "},
		"a DNS profile that failed": {func(e *env, c *client) {
			profile(e, c)
			if err := e.store.RecordDNSTest(context.Background(), 1, false, "refused"); err != nil {
				e.t.Fatal(err)
			}
		}, "DNS profile", `alerts warning /dns : DNS profile "CF" failed its last test.`},
		"a DNS profile never tested": {profile, "DNS profile", `suggestions info /dns : DNS profile "CF" has never been tested.`},
		"staging certificates": {settings(func(s *store.Settings) { s.ACMEStaging, s.ACMEDirectory = true, "" }),
			"staging CA", "suggestions info /settings : Certificates come from"},
		"no domain": {func(*env, *client) {}, "first domain", "suggestions info /domains : Add your first domain"},
		"only through SSH": {settings(func(s *store.Settings) { s.UIHost = "" }),
			"SSH tunnel", "suggestions info /settings : The Marineris web interface is only reachable"},
		"its host is not served": {func(*env, *client) {}, "not served yet", "suggestions info /domains : The public UI host " + uiHost},
		"not protected by Authelia": {settings(func(s *store.Settings) { s.UIProtectWithAuthelia = false }),
			"protected by Authelia", "suggestions info /settings : The public Marineris web interface"},
		"an older compose.yml": {func(e *env, _ *client) { e.srv.CrowdSec = noCrowdSec{} },
			"compose.yml", "suggestions info /crowdsec old_compose: compose.yml is older than this version"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner := appliedEnv(t)
			e.rounds(grace)
			for _, n := range noticesIn(t, owner, "alerts") {
				t.Errorf("at first: %v", n)
			}
			tc.breaks(e, owner)
			e.rounds(grace)
			if got := toldOf(t, owner, tc.part); !strings.HasPrefix(got, tc.want) || strings.Contains(got, "\n") {
				t.Errorf("told %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheCriticalAlertsComeFirst(t *testing.T) {
	t.Parallel()
	e, owner, _ := oidcEnv(t)
	autheliaChangeFails(e, owner)
	e.docker.listErr = errors.New("the daemon does not answer")
	e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true })
	e.rounds(grace)
	var levels []string
	for _, n := range noticesIn(t, owner, "alerts") {
		levels = append(levels, n["level"].(string))
	}
	if want := []string{"critical", "critical", "warning"}; !slices.Equal(levels, want) {
		t.Errorf("levels %q, want %q", levels, want)
	}
}

// It carries what its notice shows and what closing it takes.
func TestAFailedAutomaticUpdateIsAnAlert(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	n.newer("app", unhealthy)
	n.night()
	n.rounds()
	const want = "alerts warning /stacks/blog automatic_update_failed: The last Automatic update of the stack blog failed."
	if got := toldOf(t, n.admin, "Automatic update"); got != want {
		t.Errorf("told %q, want %q", got, want)
	}
}

func TestANewVersionIsASuggestion(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.published("v0.2.8")
	d.nextDay()
	const want = "suggestions info https://github.com/PhotonRing/Marineris-Server/blob/v0.2.8/docs/runbooks/upgrade.md new_version: " +
		"Marineris 0.2.8 is available. This server runs 0.2.7."
	if got := toldOf(t, d.admin, "is available"); got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	d.hide(d.admin, "0.2.8")
	if got := toldOf(t, d.admin, "is available"); got != "" {
		t.Errorf("once hidden: %q", got)
	}
}
