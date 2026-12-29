package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const alertSettingsPath = "/api/alerts/settings"

func alertSettingsOf(t *testing.T, c *client) alertSettingsView {
	t.Helper()
	var v alertSettingsView
	if err := json.Unmarshal(mustDo(t, c, "GET", alertSettingsPath, nil).Raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// choose saves some of the Alert settings.
func (m *measured) choose(change map[string]any) {
	m.t.Helper()
	mustDo(m.t, m.admin, "PUT", alertSettingsPath, change)
}

func only(alertType string, on bool) map[string]any {
	return map[string]any{"types": map[string]bool{alertType: on}}
}

func leftOut(subjects ...string) map[string]any {
	return map[string]any{"left_out": append([]string{}, subjects...)}
}

func TestTheAlertSettingsHaveDefaults(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	v := alertSettingsOf(t, m.admin)
	if v.DiskPercent != 90 || v.MemoryPercent != 95 || v.PercentLimits["min"] != 50 || v.PercentLimits["max"] != 99 || len(v.LeftOut) != 0 {
		t.Errorf("%+v", v)
	}
	var types []string
	for _, a := range v.Types {
		types = append(types, a.ID)
		if !a.On || a.Name == "" || a.Opens == "" {
			t.Errorf("%+v", a)
		}
	}
	if want := []string{"service_stopped", "service_looping", "service_unhealthy", "disk_full", "memory_full", "certificate_late", "component_down", "configuration", "dns_profile", "automatic_update_failed", "sending_fails"}; !slices.Equal(types, want) {
		t.Errorf("types %q, want %q", types, want)
	}
	// The general settings do not have them.
	if raw := string(mustDo(t, m.admin, "GET", "/api/settings", nil).Raw); strings.Contains(raw, "disk_percent") {
		t.Errorf("in the general settings: %s", raw)
	}
}

func TestTheAlertSettingsAreSavedAndAudited(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.runs(job("running"))
	bob := m.admins("bob")
	change := map[string]any{"types": map[string]bool{"dns_profile": false, "disk_full": true}, "disk_percent": 80, "left_out": []string{"job", "job"}}
	mustDo(t, bob, "PUT", alertSettingsPath, change)
	mustDo(t, bob, "PUT", alertSettingsPath, change) // nothing changes
	mustDo(t, bob, "PUT", alertSettingsPath, map[string]any{"memory_percent": 70})
	// The general settings leave them alone.
	mustDo(t, m.admin, "POST", "/api/domains", map[string]any{"name": "example.com"}) // the interface's
	general := mustDo(t, m.admin, "GET", "/api/settings", nil).Body
	delete(general, "setup_complete")
	general["hub_title"] = "Home"
	mustDo(t, m.admin, "PUT", "/api/settings", general)
	v := alertSettingsOf(t, bob)
	if v.DiskPercent != 80 || v.MemoryPercent != 70 || !slices.Equal(v.LeftOut, []string{"job"}) {
		t.Errorf("%+v", v)
	}
	for _, a := range v.Types {
		if a.On != (a.ID != "dns_profile") {
			t.Errorf("%s: %v", a.ID, a.On)
		}
	}
	var got []string
	for _, a := range auditOf(t, m.env, "alert.settings") {
		got = append(got, a.Actor+": "+a.Details)
	}
	if want := []string{"bob: memory threshold: 95 % → 70 %", "bob: DNS profile test failed: on → off; disk threshold: 90 % → 80 %; services left out: none → job"}; !slices.Equal(got, want) {
		t.Errorf("audit log: %q, want %q", got, want)
	}
}

func TestTheAlertSettingsRefuseWhatMakesNoSense(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, c := range []struct {
		field  string
		change map[string]any
	}{
		{"disk_percent", map[string]any{"disk_percent": 49}},
		{"disk_percent", map[string]any{"disk_percent": 100}},
		{"memory_percent", map[string]any{"memory_percent": 49}},
		{"memory_percent", map[string]any{"memory_percent": 100}},
		{"types", only("made_up", false)},
		{"left_out", leftOut("nobody")},
		{"left_out", leftOut("marineris-valkey")},
	} {
		if c.field != "memory_percent" {
			c.change["memory_percent"] = 60 // all or nothing
		}
		r := m.admin.do("PUT", alertSettingsPath, c.change)
		if r.Status != http.StatusBadRequest || !strings.Contains(string(r.Raw), `"field":"`+c.field+`"`) {
			t.Errorf("%v: %d %s", c.change, r.Status, r.Raw)
		}
	}
	if v := alertSettingsOf(t, m.admin); v.MemoryPercent != 95 || v.DiskPercent != 90 || len(auditOf(t, m.env, "alert.settings")) != 0 {
		t.Errorf("something was saved: %+v", v)
	}
}

func TestTheAlertSettingsAskForAStepUp(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.autheliaClient("bob")
	mustDo(t, bob, "GET", "/api/auth/session", nil)
	mustDo(t, bob, "GET", alertSettingsPath, nil)
	if r := bob.do("PUT", alertSettingsPath, map[string]any{"disk_percent": 80}); r.Status != http.StatusForbidden || r.code() != "reauth_required" {
		t.Errorf("without step-up: %d %s", r.Status, r.Raw)
	}
}

func TestTheDiskThresholdIsChosen(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, step := range []struct {
		threshold int
		percent   float64
		want      string
	}{
		{70, 69.9, ""},
		{70, 70, "warning 70"},
		{70, 68.1, "warning 68"},
		{70, 68, ""},
		{70, 95, "critical 95"},
		{90, 50, ""},
		// Above 95 %, it is critical from the start.
		{97, 96.9, ""},
		{97, 97, "critical 97"},
		{97, 95.1, "critical 95"},
		{97, 95, ""},
	} {
		m.choose(map[string]any{"disk_percent": step.threshold})
		m.disk("", step.percent)
		var want []string
		if level, percent, ok := strings.Cut(step.want, " "); ok {
			want = []string{level + " " + dataDisk + " is " + percent + " % full."}
		}
		m.wantAlerts(fmt.Sprintf("at %v %%, threshold %d", step.percent, step.threshold), want...)
	}
}

// remembers makes rounds every ten seconds for this long, with the memory this
// full, in percent.
func (m *measured) remembers(d time.Duration, percent float64) {
	m.t.Helper()
	m.server(1000, 1000, uint64(percent/100*8*gib), 8*gib)
	m.during(d)
}

func memoryIs(percent int) string {
	return fmt.Sprintf("warning The server's memory is %d %% full.", percent)
}

func TestMemoryNearlyFullForTenMinutesIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.remembers(10*time.Minute, 97.5)
	m.wantAlerts("ten seconds short")
	m.remembers(10*time.Second, 97.5)
	m.wantAlerts("ten minutes", memoryIs(97))
	if a := m.openAlerts()[0]; a["link"] != "/dashboard" {
		t.Errorf("leads to %v", a["link"])
	}
	m.remembers(time.Hour, 97.5)
	// The average over five minutes goes under 95 % after two and a half.
	m.remembers(2*time.Minute, 92.5)
	m.wantAlerts("it goes down", memoryIs(95))
	m.remembers(40*time.Second, 92.5)
	m.wantAlerts("below, on average over five minutes")
	m.remembers(20*time.Minute, 92.5)
	if got := m.changes(); got != "opened closed" {
		t.Errorf("told %q", got)
	}
	wantHistory(t, m.admin, "closed", "warning Memory nearly full: The server, ended  /dashboard")
}

func TestAShortPeakOfMemoryIsNoAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.choose(map[string]any{"memory_percent": 75})
	m.remembers(11*time.Minute, 75) // not above
	for range 4 {
		m.remembers(11*time.Minute, 50)
		m.remembers(4*time.Minute, 99)
	}
	if got := m.changes(); got != "" {
		t.Errorf("told %q", got)
	}
}

func TestAGapInTheMemoryNeitherOpensNorCloses(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.remembers(9*time.Minute, 99)
	m.nothing(10 * time.Second)
	m.during(2 * time.Minute)
	m.wantAlerts("a gap")
	m.remembers(10*time.Minute, 99)
	m.wantAlerts("not ten minutes since the gap")
	m.remembers(10*time.Second, 99)
	m.wantAlerts("ten minutes since the gap", memoryIs(99))

	m.nothing(10 * time.Second)
	m.during(time.Hour)
	m.wantAlerts("nothing is known", memoryIs(99))
	m.remembers(5*time.Minute, 20)
	m.wantAlerts("not five minutes since the gap", memoryIs(99))
	m.restartMarineris()
	m.remembers(5*time.Minute, 20)
	m.wantAlerts("nor since a restart", memoryIs(99))
	m.remembers(10*time.Second, 20)
	m.wantAlerts("five minutes")

	// A round that is late is no gap.
	m.remembers(5*time.Minute, 99)
	m.round(40 * time.Second)
	m.remembers(5*time.Minute, 99)
	m.wantAlerts("one round late", memoryIs(99))
}

func TestTheMemoryThresholdIsChosen(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.remembers(11*time.Minute, 60)
	m.wantAlerts("the default")
	m.choose(map[string]any{"memory_percent": 55})
	m.round(10 * time.Second)
	m.wantAlerts("a lower one", memoryIs(60))
	m.choose(map[string]any{"memory_percent": 61})
	m.round(10 * time.Second)
	m.wantAlerts("a higher one")
}

func TestATypeTurnedOffClosesItsAlertsAtOnce(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.disk("", 91)
	const full = "warning " + dataDisk + " is 91 % full."
	m.wantAlerts("both", webStopped+"3.", full)
	m.changes()

	m.choose(only("disk_full", false))
	m.wantAlerts("the disks off", webStopped+"3.")
	if got := bellOf(t, m.admin); got != "1, 1 critical" {
		t.Errorf("the bell: %s", got)
	}
	const past = "warning Disk nearly full: Marineris's data, type_off  /storage"
	wantHistory(t, m.admin, "it says why", past)
	m.disk("", 99)
	m.restartMarineris()
	m.disk("", 98)
	m.wantAlerts("it stays off", webStopped+"3.")
	if got := m.changes(); got != "closed" {
		t.Errorf("told %q", got)
	}
	m.choose(only("disk_full", true))
	m.round(10 * time.Second)
	m.wantAlerts("on again", "critical "+dataDisk+" is 98 % full.", webStopped+"3.")
}

// Every type that is found today can be turned off, whatever finds it.
func TestEveryTypeCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	off := func(t *testing.T, e *env, admin *client, alertType, why string) {
		t.Helper()
		if len(alertsOf(t, admin)) != 1 {
			t.Fatalf("open: %q", alertsOf(t, admin))
		}
		mustDo(t, admin, "PUT", alertSettingsPath, only(alertType, false))
		e.rounds(grace, grace)
		if got := alertsOf(t, admin); len(got) != 0 {
			t.Errorf("still open: %q", got)
		}
		if h := historyOf(t, admin, ""); h.Total != 1 || h.Alerts[0]["why"] != why || h.Alerts[0]["type"] != alertType {
			t.Errorf("history: %v", h)
		}
	}
	t.Run("component", func(t *testing.T) {
		t.Parallel()
		m := newMeasured(t)
		m.docker.listErr = http.ErrServerClosed
		m.rounds(grace)
		off(t, m.env, m.admin, "component_down", store.ClosedTypeOff)
	})
	t.Run("automatic update", func(t *testing.T) {
		t.Parallel()
		n := failedAtNight(t)
		off(t, n.env, n.admin, "automatic_update_failed", store.ClosedTypeOff)
	})
}

func TestCertificatesAreCheckedAsSoonAsTheirTypeIsOnAgain(t *testing.T) {
	t.Parallel()
	const app = "app.example.com"
	m := newCertified(t, app)
	m.tls.has(app, 90*day, m.at.Add(10*day), app)
	m.check(0)
	late := says("warning", app, shouldBe+m.at.Add(10*day).Format("2 January 2006"))
	m.wantAlerts("late", late)
	m.choose(only("certificate_late", false))
	asked := m.tls.handshakes()
	m.check(2 * time.Hour)
	m.wantAlerts("off")
	if got := m.tls.handshakes(); got != asked {
		t.Errorf("%d handshakes while it is off", got-asked)
	}
	m.choose(only("certificate_late", true))
	m.check(10 * time.Second)
	m.wantAlerts("on again", late)
}

func TestAServiceLeftOut(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.runs(job("running"))
	m.round(0)
	m.crashApp()
	m.ends("crash")
	m.during(3 * time.Minute)
	m.wantAlerts("both", appStopped+"3.", webStopped+"3.")
	m.choose(leftOut("blog/app"))
	m.wantAlerts("the app left out", webStopped+"3.")
	const past = "critical Service stopped: app of blog, left_out  /stacks/blog"
	wantHistory(t, m.admin, "it says why", past)
	m.during(10 * time.Minute)
	m.wantAlerts("it stays out", webStopped+"3.")

	// The choice follows the stack, and it is kept over a restart.
	m.rename("blog", "journal")
	m.during(time.Minute)
	m.happens(m.engine.containerOf("journal", "app"), "crash")
	m.engine.halt("journal", "exited", "app")
	m.restartMarineris()
	m.during(5 * time.Minute)
	m.wantAlerts("renamed", webStopped+"3.")
	if v := alertSettingsOf(t, m.admin); !slices.Equal(v.LeftOut, []string{"journal/app"}) {
		t.Errorf("left out: %q", v.LeftOut)
	}
	// A page opened before the new name.
	if r := m.admin.do("PUT", alertSettingsPath, leftOut("blog/app")); r.Status != http.StatusBadRequest {
		t.Errorf("under the former name: %d %s", r.Status, r.Raw)
	}

	// It goes with the stack: another one of that name is another one.
	m.choose(leftOut("job", "journal/app"))
	mustDo(t, m.admin, "DELETE", "/api/stacks/journal", nil)
	if v := alertSettingsOf(t, m.admin); !slices.Equal(v.LeftOut, []string{"job"}) {
		t.Errorf("once deleted: %q", v.LeftOut)
	}
}

func TestTheServicesThatCanBeLeftOut(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.runs(job("running"))
	list := func() string {
		t.Helper()
		v := alertSettingsOf(t, m.admin)
		out := []string{fmt.Sprint(v.ServicesKnown)}
		for _, s := range v.Services {
			out = append(out, fmt.Sprintf("%s (%s, %s) %v", s.ID, s.Stack, s.Name, s.Gone))
		}
		return strings.Join(out, "; ")
	}
	all := list()
	if !strings.HasPrefix(all, "true; blog/app (blog, app) false; ") || !strings.Contains(all, "; job (, job) false") || strings.Contains(all, "marineris") {
		t.Errorf("all: %s", all)
	}
	m.choose(leftOut("job"))
	m.docker.counters.gone("job")
	if got := list(); !strings.Contains(got, "; job (, job) true") {
		t.Errorf("one is gone: %s", got)
	}
	m.docker.listErr = http.ErrServerClosed
	if got := list(); got != "false; job (, job) false" {
		t.Errorf("without Docker: %s", got)
	}
	// What needs no list can be saved.
	m.choose(map[string]any{"disk_percent": 80, "left_out": []string{"job"}})
	m.choose(leftOut())
	if r := m.admin.do("PUT", alertSettingsPath, leftOut("blog/app")); r.Status < 500 {
		t.Errorf("a new one, without Docker: %d %s", r.Status, r.Raw)
	}
}
