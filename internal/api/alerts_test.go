package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	dataDisk  = "The disk of Marineris's data"
	filmsDisk = `The disk "films"`
)

// disk makes a round where a disk is this full: "" is the one of the data.
func (m *measured) disk(name string, percent float64) {
	m.t.Helper()
	m.spaces.mu.Lock()
	m.spaces.percent[name] = percent
	m.spaces.mu.Unlock()
	m.round(10 * time.Second)
}

// openAlerts reads the open Alerts, and checks that the Status dashboard has the
// same ones.
func (m *measured) openAlerts() []map[string]any {
	m.t.Helper()
	var page struct{ Alerts []map[string]any }
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/alerts", nil).Raw, &page); err != nil || page.Alerts == nil {
		m.t.Fatalf("no list of Alerts: %v", err)
	}
	var dashboard []map[string]any
	for _, n := range noticesIn(m.t, m.admin, "alerts") {
		delete(n, "kind")
		if n["id"] != nil {
			dashboard = append(dashboard, n)
		}
	}
	if fmt.Sprint(page.Alerts) != fmt.Sprint(dashboard) && len(page.Alerts)+len(dashboard) > 0 {
		m.t.Errorf("the pages disagree:\n%v\n%v", page.Alerts, dashboard)
	}
	return page.Alerts
}

// wantAlerts compares the open Alerts, each as "level message".
func (m *measured) wantAlerts(what string, want ...string) {
	m.t.Helper()
	var got []string
	for _, a := range m.openAlerts() {
		got = append(got, fmt.Sprintf("%s %s", a["level"], a["message"]))
	}
	if !slices.Equal(got, want) {
		m.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// changes are the Alerts that opened, rose or closed since the last call, as the
// log tells them.
func (m *measured) changes() string {
	var out []string
	for line := range strings.Lines(m.log.String()) {
		if _, after, ok := strings.Cut(line, `msg="Alert `); ok {
			event, _, _ := strings.Cut(after, `"`)
			out = append(out, event)
		}
	}
	since := m.told
	m.told = len(out)
	return strings.Join(out[since:], " ")
}

// restartMarineris starts Marineris again on the same data.
func (m *measured) restartMarineris() {
	m.t.Helper()
	m.unfollow()
	m.restart(nil)
	m.srv = New(m.srv.Deps)
	m.followDocker()
	local := httptest.NewServer(m.srv.Handler(Local))
	m.t.Cleanup(local.Close)
	m.t.Cleanup(m.srv.Wait)
	m.admin.base, m.admin.origin = local.URL, local.URL
}

func TestADiskNearlyFullIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, step := range []struct {
		percent       float64
		want, changes string
	}{
		{89.9, "", ""},
		{90, "warning " + dataDisk + " is 90 % full.", "opened"},
		{89, "warning " + dataDisk + " is 89 % full.", ""},
		{94.9, "warning " + dataDisk + " is 94 % full.", ""},
		{95, "critical " + dataDisk + " is 95 % full.", "rose"},
		{93.1, "critical " + dataDisk + " is 93 % full.", ""},
		{93, "warning " + dataDisk + " is 93 % full.", ""},
		{97, "critical " + dataDisk + " is 97 % full.", "rose"},
		{88.1, "warning " + dataDisk + " is 88 % full.", ""},
		{88, "", "closed"},
		{89.9, "", ""},
		{99, "critical " + dataDisk + " is 99 % full.", "opened"},
		{50, "", "closed"},
	} {
		m.disk("", step.percent)
		var want []string
		if step.want != "" {
			want = []string{step.want}
		}
		m.wantAlerts(fmt.Sprintf("at %v %%", step.percent), want...)
		if got := m.changes(); got != step.changes {
			t.Errorf("at %v %%: told %q, want %q", step.percent, got, step.changes)
		}
	}
}

func TestAnAlertKeepsItsIdentifierAndItsTimeUntilItCloses(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disk("", 91)
	opened := m.at.Format(time.RFC3339)
	first := m.openAlerts()[0]
	if first["opened_at"] != opened || first["id"] == "" || first["link"] != "/storage" {
		t.Errorf("opened at %s: %v", opened, first)
	}
	m.disk("", 96)
	if now := m.openAlerts()[0]; now["id"] != first["id"] || now["opened_at"] != opened {
		t.Errorf("once critical: %v, was %v", now, first)
	}
	m.disk("", 50)
	m.disk("", 91)
	if again := m.openAlerts()[0]; again["id"] == first["id"] || again["opened_at"] != m.at.Format(time.RFC3339) {
		t.Errorf("opened again: %v, was %v", again, first)
	}
}

func TestEachDiskHasItsOwnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disks(map[string]string{"films": "8:17", "Data": "8:33"})
	m.disk("films", 91)
	m.disk("Data", 92)
	m.wantAlerts("two others", `warning The disk "Data" is 92 % full.`, "warning "+filmsDisk+" is 91 % full.")
	m.disk("", 96)
	m.wantAlerts("the critical first", "critical "+dataDisk+" is 96 % full.", `warning The disk "Data" is 92 % full.`, "warning "+filmsDisk+" is 91 % full.")
	m.disk("Data", 10)
	m.wantAlerts("one less", "critical "+dataDisk+" is 96 % full.", "warning "+filmsDisk+" is 91 % full.")
}

func TestADiskThatCannotBeReadKeepsItsAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disks(map[string]string{"films": "8:17", "music": "8:33"})
	m.disk("films", 96)
	m.disk("films", unreadable)
	m.disk("music", unreadable)
	const full = "critical " + filmsDisk + " is 96 % full."
	m.wantAlerts("it hangs", full)

	// Not mounted at the next start, its folder is on the disk of the data.
	m.disks(map[string]string{"films": "0:1"})
	m.restartMarineris()
	m.round(10 * time.Second)
	m.wantAlerts("not mounted", full)

	m.disks(nil)
	m.restartMarineris()
	m.round(10 * time.Second)
	m.wantAlerts("no longer followed")
}

func TestOpenAlertsSurviveARestart(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disk("", 91)
	before := m.openAlerts()
	m.changes()
	m.restartMarineris()
	if after := m.openAlerts(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("before the first round: %v, want %v", after, before)
	}
	m.disk("", 89)
	if after := m.openAlerts(); after[0]["id"] != before[0]["id"] || m.changes() != "" {
		t.Errorf("after a round: %v, want %v", after, before)
	}
	m.disk("", 50)
	m.restartMarineris()
	m.wantAlerts("closed before the restart")
}

func TestAlertsAreFollowedWithoutTheDatabase(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	db := m.openDB()
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	const failure = "the Alerts cannot be read or written"
	exec(`CREATE TRIGGER full BEFORE INSERT ON alerts BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`)
	m.disk("", 91)
	m.disk("", 96)
	m.wantAlerts("not written", "critical "+dataDisk+" is 96 % full.")
	m.disk("", 50)
	m.disk("", 92)
	m.wantAlerts("closed, then opened again", "warning "+dataDisk+" is 92 % full.")
	if got := m.changes(); got != "opened rose closed opened" {
		t.Errorf("told %q", got)
	}
	if n := strings.Count(m.log.String(), failure); n != 1 {
		t.Errorf("the failure is logged %d times", n)
	}

	exec(`DROP TRIGGER full`)
	m.round(10 * time.Second) // nothing changes, and it is written all the same
	before := m.openAlerts()
	m.restartMarineris()
	if after := m.openAlerts(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("once written, after a restart: %v, want %v", after, before)
	}
}

// The bell of every page.
func TestTheSessionCountsTheOpenAlertsForAdministratorsOnly(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	bell := func() string {
		t.Helper()
		return fmt.Sprint(mustDo(t, m.admin, "GET", "/api/auth/session", nil).Body["open_alerts"])
	}
	want := func(what, figures string) {
		t.Helper()
		if got := bell(); got != figures {
			t.Errorf("%s: %s, want %s", what, got, figures)
		}
	}
	m.disks(map[string]string{"films": "8:17"})
	want("nothing wrong", "map[count:0 critical:0]")
	m.disk("films", 91)
	want("a warning", "map[count:1 critical:0]")
	m.disk("", 96)
	want("a critical one too", "map[count:2 critical:1]")

	m.setAutheliaProtection(true)
	for name, group := range map[string]string{"carol": "family", "paul": "proxy-admins"} {
		m.addUser(name, group)
		if r := mustDo(t, m.autheliaClient(name), "GET", "/api/auth/session", nil); strings.Contains(string(r.Raw), "open_alerts") {
			t.Errorf("%s, of %s, is told of the Alerts: %s", name, group, r.Raw)
		}
	}

	m.disk("films", 50)
	m.disk("", 50)
	want("all closed", "map[count:0 critical:0]")
}
