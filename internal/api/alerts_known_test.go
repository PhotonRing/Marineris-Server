package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// alertsOf are the open Alerts as c reads them, each "level link: message".
func alertsOf(t *testing.T, c *client) []string {
	t.Helper()
	var out []string
	for _, a := range noticesIn(t, c, "alerts") {
		out = append(out, fmt.Sprintf("%s %s: %s", a["level"], a["link"], a["message"]))
	}
	return out
}

func (m *measured) wantOne(when, want string) {
	m.t.Helper()
	got := alertsOf(m.t, m.admin)
	if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], want)) {
		m.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

func TestAComponentDownForTwoMinutesIsAnAlert(t *testing.T) {
	t.Parallel()
	valkey := func(change func(*docker.Container)) func(*measured, bool) {
		return func(m *measured, down bool) {
			m.setDocker(func(f *fakeDocker) {
				f.valkey = newFakeDocker().valkey
				if down {
					change(&f.valkey)
				}
			})
		}
	}
	for name, tc := range map[string]struct {
		fails func(m *measured, down bool)
		want  string
	}{
		"Docker": {func(m *measured, down bool) {
			m.docker.listErr = nil
			if down {
				m.docker.listErr = errors.New("the daemon does not answer")
			}
		}, "critical /containers: Docker is not reachable"},
		"Caddy": {func(m *measured, down bool) {
			m.caddy.mu.Lock()
			defer m.caddy.mu.Unlock()
			m.caddy.down = nil
			if down {
				m.caddy.down = errors.New("connection refused")
			}
		}, "critical /containers: Caddy does not answer"},
		"Authelia": {func(m *measured, down bool) {
			m.configs.AutheliaHealth = func(context.Context) error {
				if down {
					return errors.New("connection refused")
				}
				return nil
			}
		}, "critical /containers: Authelia does not answer"},
		"Valkey, stopped":   {valkey(func(c *docker.Container) { c.State, c.Health = "exited", "" }), "critical /containers: Valkey does not work"},
		"Valkey, unhealthy": {valkey(func(c *docker.Container) { c.Health = "unhealthy" }), "critical /containers: Valkey does not work"},
		"Valkey, removed":   {valkey(func(c *docker.Container) { *c = docker.Container{} }), "critical /containers: Valkey does not work"},
		"CrowdSec": {func(m *measured, down bool) {
			m.crowdsec.set(func(f *fakeCrowdSec) { f.down = down })
		}, "critical /crowdsec: CrowdSec does not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMeasured(t)
			m.round(10 * time.Second)
			m.wantOne("at first", "")

			// Away for less than two minutes, twice.
			for range 2 {
				tc.fails(m, true)
				m.round(10 * time.Second)
				m.round(110 * time.Second)
				m.wantOne("after 110 seconds", "")
				tc.fails(m, false)
				m.round(10 * time.Second)
			}

			tc.fails(m, true)
			m.round(10 * time.Second)
			m.round(grace)
			m.wantOne("after 2 minutes", tc.want)
			tc.fails(m, false)
			m.round(10 * time.Second)
			m.wantOne("once it answers", "")
			if got := m.changes(); got != "opened closed" {
				t.Errorf("told %q", got)
			}
		})
	}
}

func TestAComponentThatHangsHoldsUpNothing(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.srv.components.wait = time.Minute
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	m.caddy.mu.Lock()
	m.caddy.hangs = true
	m.caddy.mu.Unlock()
	m.spaces.mu.Lock()
	m.spaces.percent[""] = 91
	m.spaces.mu.Unlock()
	start := time.Now()
	for range 3 {
		m.at = m.at.Add(10 * time.Second)
		m.srv.Measurements.Round(ctx, m.at)
	}
	m.wantOne("while Caddy hangs", "warning /storage: "+dataDisk)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("three rounds took %s", took)
	}
	stop()
	m.srv.components.running.Wait()

	// It has its time to answer, and no more.
	m.srv.components.wait = 10 * time.Millisecond
	m.round(10 * time.Second)
	m.round(grace)
	if got := alertsOf(t, m.admin); len(got) != 2 || !strings.HasPrefix(got[0], "critical /containers: Caddy does not answer") {
		t.Errorf("after 2 minutes: %q", got)
	}
}

// Only Docker tells how Valkey does.
func TestValkeyIsNotJudgedWithoutDocker(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.setDocker(func(f *fakeDocker) { f.valkey.State = "exited" })
	m.round(10 * time.Second)
	m.round(grace)
	m.docker.listErr = errors.New("the daemon does not answer")
	m.round(10 * time.Second)
	m.wantOne("Docker is away", "critical /containers: Valkey does not work")
	m.docker.listErr = nil
	m.round(10 * time.Second)
	m.wantOne("Docker is back", "critical /containers: Valkey does not work")
	if got := m.changes(); got != "opened" {
		t.Errorf("told %q", got)
	}
}

func TestNoComponentIsDownBeforeTheFirstRunSetup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.caddy.down = errors.New("nothing to run yet")
	e.rounds(grace, grace)
	if strings.Contains(e.log.String(), "Alert opened") {
		t.Error(e.log.String())
	}
}

func TestAFailedChangeIsAnAlertUntilOneGoesThrough(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	e.rounds()
	e.caddyRefuses("", errors.New("no such module: mirror"))
	apply := func() { owner.do("POST", "/api/config/apply", nil) }
	apply()
	e.rounds()
	const want = "warning /proxy: The last caddy configuration change failed: no such module: mirror"
	if got := alertsOf(t, owner); !slices.Equal(got, []string{want}) {
		t.Errorf("at once: %q", got)
	}
	// Its reason is the last one.
	e.caddyRefuses("", errors.New("no such module: echo"))
	apply()
	if got := alertsOf(t, owner); len(got) != 1 || !strings.HasSuffix(got[0], "echo") {
		t.Errorf("failed again: %q", got)
	}
	e.caddyRefuses("", nil)
	apply()
	if got := alertsOf(t, owner); !slices.Equal(got, []string{"warning /proxy: The last caddy configuration change failed."}) {
		t.Errorf("before the next round: %q", got)
	}
	e.rounds()
	if got := alertsOf(t, owner); got != nil {
		t.Errorf("once one went through: %q", got)
	}
}

func TestASuspendedOverrideIsAnAlertThatDoesNotSayWhy(t *testing.T) {
	t.Parallel()
	const marker = "olympus-marker"
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	mustSaveCaddy(t, owner, ops(op("add_handlers", "site:docs.example.com", strings.ReplaceAll(noindex, "noindex", marker))))
	mustDo(t, bob, "DELETE", "/api/routes/"+e.routeID("docs"), nil)
	e.rounds()
	want := []string{"warning /proxy: The Caddy Override is suspended: Caddy runs without it."}
	for _, c := range []*client{owner, bob} {
		if got := alertsOf(t, c); !slices.Equal(got, want) {
			t.Errorf("told %q, want %q", got, want)
		}
	}
	mustDo(t, owner, "DELETE", caddyOverridePath, nil)
	e.rounds()
	if got := alertsOf(t, owner); got != nil {
		t.Errorf("once deleted: %q", got)
	}
}

func TestADNSProfileThatFailsItsTestIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	mustDo(t, m.admin, "POST", "/api/dns/profiles", map[string]any{"name": "CF", "provider": "cloudflare", "config": map[string]string{"api_token": "cf-token-secret"}})
	tested := func(ok bool) {
		t.Helper()
		if err := m.store.RecordDNSTest(t.Context(), 1, ok, "refused: cf-account"); err != nil {
			t.Fatal(err)
		}
		m.round(10 * time.Second)
	}
	const want = `warning /dns: DNS profile "CF" failed its last test.`
	m.round(10 * time.Second)
	m.wantOne("never tested", "")
	tested(false)
	m.wantOne("failed", want)
	tested(true)
	m.wantOne("succeeded", "")
	tested(false)
	if err := m.store.DeleteDNSProfile(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	m.round(10 * time.Second)
	m.wantOne("deleted", "")
	if got := m.changes(); got != "opened closed opened closed" {
		t.Errorf("told %q", got)
	}
}

// Before the first check of Caddy's place after a start, nothing is known of it.
func TestTheAlertOnTheAppsNetworkSurvivesARestart(t *testing.T) {
	t.Parallel()
	e, owner, _ := aliasEnv(t)
	e.caddyHas(recreated)
	e.docker.failJoins = -1
	e.configs.CheckPortalAliases(t.Context())
	before := e.networkAlerts(owner)
	if !strings.Contains(before, "the daemon is busy") {
		t.Fatalf("alert: %q", before)
	}
	e.srv.Configs = configmgr.New(e.srv.Config, e.store, testBox(), e.caddy, e.docker, e.srv.Log)
	e.rounds()
	if got := alertsOf(t, owner); !slices.Equal(got, []string{"warning /proxy: Caddy is not on the apps network as it should be."}) {
		t.Errorf("not checked yet: %q", got)
	}
	if n := strings.Count(e.log.String(), "Alert closed"); n != 0 {
		t.Errorf("closed %d times", n)
	}
}

// marksOfAlerts is what the list then the page of a stack say of its Alerts.
func marksOfAlerts(t *testing.T, c *client, stack string) string {
	t.Helper()
	var listed any
	for _, s := range mustDo(t, c, "GET", "/api/stacks", nil).array() {
		if s["name"] == stack {
			listed = s["alerts"]
		} else if s["alerts"] != nil {
			t.Errorf("%s has a mark too: %v", s["name"], s["alerts"])
		}
	}
	page := mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["alerts"]
	if fmt.Sprint(listed) != fmt.Sprint(page) {
		t.Errorf("the list says %v, the page %v", listed, page)
	}
	if page == nil {
		return ""
	}
	mark := page.(map[string]any)
	return fmt.Sprintf("%v %v", mark["count"], mark["level"])
}

func TestAStackHasTheMarkOfItsAlerts(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.another("z-last")
	n.choose("app")
	n.newer("app", unhealthy)
	n.rounds()
	if got := marksOfAlerts(t, n.admin, "blog"); got != "" {
		t.Errorf("at first: %s", got)
	}
	n.night()
	n.rounds()
	if got := marksOfAlerts(t, n.admin, "blog"); got != "1 warning" {
		t.Errorf("after a failure: %q", got)
	}
	open := func() map[string]any { return noticesIn(t, n.admin, "alerts")[0] }
	before := open()
	mustDo(t, n.admin, "POST", "/api/stacks/blog/rename", map[string]any{"name": "diary"})
	for _, when := range []string{"at once", "after a round"} {
		if got := marksOfAlerts(t, n.admin, "diary"); got != "1 warning" {
			t.Errorf("renamed, %s: %q", when, got)
		}
		if now := open(); now["id"] != before["id"] || now["stack"] != "diary" || now["update"] == nil {
			t.Errorf("renamed, %s: %v, was %v", when, now, before)
		}
		n.rounds()
	}

	// One action closes both, without waiting for a round.
	started := n.stack("diary")["automatic_failure"].(map[string]any)["started_at"]
	n.closeNotice(n.admin, "diary", started)
	if got := marksOfAlerts(t, n.admin, "diary"); got != "" || len(noticesIn(t, n.admin, "alerts")) != 0 || n.stack("diary")["automatic_failure"] != nil {
		t.Errorf("once closed: %q", got)
	}
}

// Any Alert that names a stack gives it a mark, with the most serious level.
func TestTheMarkCountsEveryAlertOfAStack(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	at := time.Now().UTC()
	if err := n.store.SaveAlerts(t.Context(), []store.Alert{
		{ID: "one", Kind: "made_up", Subject: "blog/app", Type: "made_up", Level: store.AlertWarning, Figures: store.AlertFigures{Stack: "blog"}, OpenedAt: at},
		{ID: "two", Kind: "made_up", Subject: "blog/db", Type: "made_up", Level: store.AlertCritical, Figures: store.AlertFigures{Stack: "blog"}, OpenedAt: at.Add(-time.Hour)},
		{ID: "three", Kind: "made_up", Subject: "elsewhere", Type: "made_up", Level: store.AlertWarning, OpenedAt: at},
	}); err != nil {
		t.Fatal(err)
	}
	if got := marksOfAlerts(t, n.admin, "blog"); got != "2 critical" {
		t.Errorf("mark: %q", got)
	}
}
