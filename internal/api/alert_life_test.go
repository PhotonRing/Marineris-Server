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

type history struct {
	Alerts             []map[string]any
	Total, Page, Pages int
}

func historyOf(t *testing.T, c *client, query string) history {
	t.Helper()
	var h history
	if err := json.Unmarshal(mustDo(t, c, "GET", "/api/alerts/history"+query, nil).Raw, &h); err != nil || h.Alerts == nil {
		t.Fatalf("no history: %v", err)
	}
	return h
}

// wantHistory compares the whole history, each Alert as
// "level title: subject, why who link".
func wantHistory(t *testing.T, c *client, what string, want ...string) {
	t.Helper()
	var got []string
	for _, a := range historyOf(t, c, "").Alerts {
		by, _ := a["closed_by"].(string)
		got = append(got, fmt.Sprintf("%s %s: %s, %s %s %s", a["level"], a["title"], a["subject"], a["why"], by, a["link"]))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func bellOf(t *testing.T, c *client) string {
	t.Helper()
	b := mustDo(t, c, "GET", "/api/auth/session", nil).Body["open_alerts"].(map[string]any)
	return fmt.Sprintf("%v, %v critical", b["count"], b["critical"])
}

func (e *env) admins(name string) *client {
	e.t.Helper()
	e.setAutheliaProtection(true)
	e.addUser(name, store.GroupAdmins)
	return e.signedIn(name)
}

func TestAMutedAlertStaysVisibleAndTheBellDoesNotCountIt(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	bob := m.admins("bob")
	m.disks(map[string]string{"films": "8:17"})
	m.disk("films", 91)
	m.disk("", 96)
	alerts := m.openAlerts()
	data, films := alerts[0]["id"].(string), alerts[1]["id"].(string)

	mustDo(t, bob, "POST", "/api/alerts/"+data+"/mute", nil)
	mustDo(t, m.admin, "POST", "/api/alerts/"+data+"/mute", nil)
	if a := m.openAlerts()[0]; a["id"] != data || a["muted_by"] != "bob" || a["muted_at"] == nil {
		t.Errorf("muted: %v", a)
	}
	if a := m.openAlerts()[1]; a["id"] != films || a["muted_by"] != nil || a["muted_at"] != nil {
		t.Errorf("the other: %v", a)
	}
	if got := bellOf(t, bob); got != "1, 0 critical" {
		t.Errorf("the bell: %s", got)
	}

	// It holds while the Alert changes, and over a restart.
	m.disk("", 94)
	m.disk("", 98)
	if a := m.openAlerts()[0]; a["muted_by"] != "bob" || a["level"] != "critical" {
		t.Errorf("once it rose again: %v", a)
	}
	m.restartMarineris()
	if a := m.openAlerts()[0]; a["muted_by"] != "bob" {
		t.Errorf("after a restart: %v", a)
	}

	mustDo(t, m.admin, "POST", "/api/alerts/"+data+"/unmute", nil)
	mustDo(t, m.admin, "POST", "/api/alerts/"+data+"/unmute", nil)
	if a := m.openAlerts()[0]; a["muted_by"] != nil || a["muted_at"] != nil {
		t.Errorf("unmuted: %v", a)
	}
	if got := bellOf(t, m.admin); got != "2, 1 critical" {
		t.Errorf("the bell, once unmuted: %s", got)
	}

	// Muting ends with the Alert.
	mustDo(t, m.admin, "POST", "/api/alerts/"+data+"/mute", nil)
	m.disk("", 50)
	m.disk("", 91)
	if got := bellOf(t, m.admin); got != "2, 0 critical" {
		t.Errorf("the bell, for the next Alert of this disk: %s", got)
	}
	for _, id := range []string{data, "none"} {
		for _, action := range []string{"mute", "unmute", "close"} {
			if r := m.admin.do("POST", "/api/alerts/"+id+"/"+action, map[string]any{}); r.Status != http.StatusNotFound || r.code() != "not_open" {
				t.Errorf("%s %s: %d %s", action, id, r.Status, r.Raw)
			}
		}
	}
	const disk = "Disk nearly full: Marineris's data"
	if got := m.audited("alert.", "%s %s %s %v%s"); !slices.Equal(slices.Sorted(slices.Values(got)), []string{
		"admin alert.mute " + disk + " true", "admin alert.unmute " + disk + " true", "bob alert.mute " + disk + " true",
	}) {
		t.Errorf("audit log: %q", got)
	}
}

func TestAnAlertIsMutedWithoutTheDatabase(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disk("", 91)
	id := m.openAlerts()[0]["id"].(string)
	db := m.openDB()
	if _, err := db.Exec(`CREATE TRIGGER full BEFORE UPDATE ON alerts BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	mustDo(t, m.admin, "POST", "/api/alerts/"+id+"/mute", nil)
	if got := bellOf(t, m.admin); got != "0, 0 critical" {
		t.Errorf("not written: %s", got)
	}
	if _, err := db.Exec(`DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	m.round(10 * time.Second)
	m.restartMarineris()
	if got := bellOf(t, m.admin); got != "0, 0 critical" {
		t.Errorf("once written, after a restart: %s", got)
	}
}

func TestOnlyAnAlertAboutThePastIsClosedByHand(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disk("", 91)
	id := m.openAlerts()[0]["id"].(string)
	if r := m.admin.do("POST", "/api/alerts/"+id+"/close", map[string]any{}); r.Status != http.StatusConflict || r.code() != "closes_by_itself" {
		t.Errorf("a full disk: %d %s", r.Status, r.Raw)
	}
	if len(m.openAlerts()) != 1 || historyOf(t, m.admin, "").Total != 0 {
		t.Error("it closed")
	}
}

// failedAtNight has the Alert of an Automatic update of the stack "blog".
func failedAtNight(t *testing.T) *nights {
	t.Helper()
	n := newNights(t, "app ")
	n.choose("app")
	n.newer("app", unhealthy)
	n.night()
	n.rounds()
	return n
}

func TestAFailedAutomaticUpdateIsClosedByHand(t *testing.T) {
	t.Parallel()
	n := failedAtNight(t)
	bob := n.admins("bob")
	alert := noticesIn(t, bob, "alerts")[0]
	closing := "/api/alerts/" + alert["id"].(string) + "/close"
	started := alert["update"].(map[string]any)["started_at"]

	if r := bob.do("POST", closing, map[string]any{}); r.Status != http.StatusBadRequest {
		t.Errorf("without saying which: %d %s", r.Status, r.Raw)
	}
	// The page showed an older one.
	mustDo(t, bob, "POST", closing, map[string]any{"started_at": "2026-01-01T00:00:00Z"})
	if got := bellOf(t, bob); got != "1, 0 critical" {
		t.Errorf("another one closed: %s", got)
	}
	mustDo(t, bob, "POST", closing, map[string]any{"started_at": started})
	if got := bellOf(t, bob); got != "0, 0 critical" || n.stack("blog")["automatic_failure"] != nil {
		t.Errorf("closed: %s", got)
	}
	const byHand = "warning Automatic update failed: blog, by_hand bob /stacks/blog"
	wantHistory(t, bob, "closed", byHand)
	n.rounds()
	wantHistory(t, bob, "after a round", byHand)
	if got := n.audited("stack.automatic_failure", "%s %s %s %v%s"); !slices.Equal(got, []string{"bob stack.automatic_failure.close blog true"}) {
		t.Errorf("audit log: %q", got)
	}

	// From the page of the stack, it is the same action.
	n.engine.publishes(n.image("app"), imageNo(0x71), unhealthy)
	n.night()
	n.rounds()
	n.closeNotice(n.admin, "blog", n.stack("blog")["automatic_failure"].(map[string]any)["started_at"])
	wantHistory(t, bob, "closed on the page of the stack", "warning Automatic update failed: blog, by_hand admin /stacks/blog", byHand)
}

func TestAPastAlertKeepsTheLastNameOfItsStack(t *testing.T) {
	t.Parallel()
	n := failedAtNight(t)
	started := n.stack("blog")["automatic_failure"].(map[string]any)["started_at"]
	n.closeNotice(n.admin, "blog", started)
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	past := func(id, subject, stack string) store.Alert {
		return store.Alert{ID: id, Kind: "made_up", Subject: subject, Type: "made_up", Level: store.AlertWarning, Figures: store.AlertFigures{Stack: stack}, OpenedAt: at, ClosedAt: &at, ClosedWhy: store.ClosedEnded}
	}
	if err := n.store.SaveAlerts(t.Context(), []store.Alert{past("1", "blog/app", "blog"), past("2", "blogs", "blogs"), past("3", "blog/app", "")}); err != nil {
		t.Fatal(err)
	}
	mustDo(t, n.admin, "POST", "/api/stacks/blog/rename", map[string]any{"name": "diary"})
	others := []string{"warning made_up: blogs, ended  ", "warning made_up: blog/app, ended  "}
	wantHistory(t, n.admin, "renamed", append([]string{"warning Automatic update failed: diary, by_hand admin /stacks/diary", "warning made_up: diary/app, ended  /stacks/diary"}, others...)...)

	mustDo(t, n.admin, "DELETE", "/api/stacks/diary", nil)
	gone := append([]string{"warning Automatic update failed: diary, by_hand admin ", "warning made_up: diary/app, ended  "}, others...)
	wantHistory(t, n.admin, "deleted", gone...)

	// Another stack that takes the name is another one.
	n.another("diary")
	wantHistory(t, n.admin, "another of that name", gone...)
	mustDo(t, n.admin, "POST", "/api/stacks/diary/rename", map[string]any{"name": "notes"})
	wantHistory(t, n.admin, "the other one renamed", gone...)
}

func TestTheOpenAlertOfADeletedStackClosesUnderItsName(t *testing.T) {
	t.Parallel()
	n := failedAtNight(t)
	mustDo(t, n.admin, "DELETE", "/api/stacks/blog", nil)
	n.another("blog")
	if got := marksOfAlerts(t, n.admin, "blog"); got != "" {
		t.Errorf("the new stack has the mark %q", got)
	}
	n.rounds()
	wantHistory(t, n.admin, "deleted", "warning Automatic update failed: blog, ended  ")
}

func TestTheHistoryGoesBack90Days(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	const day = 24 * time.Hour
	wantHistory(t, m.admin, "nothing yet")
	m.disks(map[string]string{"films": "8:17"})
	m.disk("films", 96)
	opened := m.at
	m.disk("films", 90)
	mustDo(t, m.admin, "POST", "/api/alerts/"+m.openAlerts()[0]["id"].(string)+"/mute", nil)
	m.disk("films", 50)
	first := m.at
	const films, data = "warning Disk nearly full: films, ended  /dashboard", "warning Disk nearly full: Marineris's data, ended  /storage"
	wantHistory(t, m.admin, "one closed", films)
	a := historyOf(t, m.admin, "").Alerts[0]
	if a["opened_at"] != opened.Format(time.RFC3339) || a["closed_at"] != first.Format(time.RFC3339) || a["type"] != alertDiskFull || a["muted_by"] != "admin" {
		t.Errorf("what is told of it: %v", a)
	}

	m.round(day)
	m.disk("", 91)
	m.round(day)
	wantHistory(t, m.admin, "one still open", films)
	m.disk("", 50)
	wantHistory(t, m.admin, "both, the last closed first", data, films)
	m.round(first.Add(90 * day).Sub(m.at))
	wantHistory(t, m.admin, "after 90 days", data, films)
	m.round(2 * time.Hour)
	wantHistory(t, m.admin, "a little later", data)
	m.disk("", 91)
	m.round(200 * day)
	wantHistory(t, m.admin, "much later")
	m.wantAlerts("one open for 200 days stays", "warning "+dataDisk+" is 91 % full.")
}

func TestTheHistoryIsReadByPage(t *testing.T) {
	t.Parallel()
	e, admin := appliedEnv(t)
	at := time.Now().UTC().Truncate(time.Second)
	var list []store.Alert
	for i := range 2*alertsPerPage + 1 {
		closed := at.Add(-time.Duration(i) * time.Minute)
		list = append(list, store.Alert{ID: fmt.Sprint(i), Kind: kindDisk, Subject: fmt.Sprint("disk ", i), Type: alertDiskFull, Level: store.AlertWarning, OpenedAt: closed.Add(-time.Hour), ClosedAt: &closed, ClosedWhy: store.ClosedEnded})
	}
	if err := e.store.SaveAlerts(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"": "1 of 3, 50 from disk 0", "?page=1": "1 of 3, 50 from disk 0", "?page=2": "2 of 3, 50 from disk 50", "?page=3": "3 of 3, 1 from disk 100", "?page=9": "3 of 3, 1 from disk 100",
	} {
		h := historyOf(t, admin, query)
		if got := fmt.Sprintf("%d of %d, %d from %s", h.Page, h.Pages, len(h.Alerts), h.Alerts[0]["subject"]); got != want || h.Total != len(list) {
			t.Errorf("%q: %s, %d in all; want %s", query, got, h.Total, want)
		}
	}
	for _, page := range []string{"0", "-1", "two"} {
		if r := admin.do("GET", "/api/alerts/history?page="+page, nil); r.Status != http.StatusBadRequest || !strings.Contains(string(r.Raw), "page") {
			t.Errorf("page %s: %d %s", page, r.Status, r.Raw)
		}
	}
}
