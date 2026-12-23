package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// changeCheck saves the general settings with these changes.
func changeCheck(c *client, change map[string]any) resp {
	st := c.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["ui_host"] = "" // the one of the setup has no domain
	for k, v := range change {
		st[k] = v
	}
	return c.do("PUT", "/api/settings", st)
}

func mustChangeCheck(t *testing.T, c *client, change map[string]any) {
	t.Helper()
	if r := changeCheck(c, change); r.Status != http.StatusOK {
		t.Fatalf("settings %v: %d %s", change, r.Status, r.Raw)
	}
}

func shownSchedule(t *testing.T, c *client) string {
	t.Helper()
	st := mustDo(t, c, "GET", "/api/settings", nil).Body
	return fmt.Sprintf("%v %v %q", st["update_check_enabled"], st["update_check_time"], st["update_check_zone"])
}

func TestTheDailyCheckIsSetInTheGeneralSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	if got := shownSchedule(t, admin); got != `true 04:00 ""` {
		t.Fatalf("by default: %s", got)
	}
	mustChangeCheck(t, admin, map[string]any{"update_check_time": "23:45", "update_check_zone": "Europe/Paris"})
	mustChangeCheck(t, admin, map[string]any{"update_check_enabled": false})
	if got := shownSchedule(t, admin); got != `false 23:45 "Europe/Paris"` {
		t.Errorf("once saved: %s", got)
	}
	audit := string(mustDo(t, admin, "GET", "/api/audit", nil).Raw)
	for _, want := range []string{"Updates: checked every day at 23:45 (Europe/Paris)", "Updates: no daily check"} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit log does not say %q", want)
		}
	}

	for _, wrong := range []struct{ field, value string }{
		{"update_check_time", ""}, {"update_check_time", "4:00"}, {"update_check_time", "24:00"}, {"update_check_time", "04:00:00"},
		{"update_check_zone", "Mars/Olympus"}, {"update_check_zone", "Local"}, {"update_check_zone", "../etc/passwd"}, {"update_check_zone", "Europe"},
	} {
		r := changeCheck(admin, map[string]any{wrong.field: wrong.value})
		details, _ := r.Body["details"].(map[string]any)
		if r.Status != http.StatusBadRequest || details["field"] != wrong.field {
			t.Errorf("%s %q: %d %s", wrong.field, wrong.value, r.Status, r.Raw)
		}
	}
	// A caller that does not know these settings leaves them alone.
	st := mustDo(t, admin, "GET", "/api/settings", nil).Body
	for _, k := range []string{"setup_complete", "update_check_enabled", "update_check_time", "update_check_zone"} {
		delete(st, k)
	}
	st["ui_host"] = ""
	mustDo(t, admin, "PUT", "/api/settings", st)
	if got := shownSchedule(t, admin); got != `false 23:45 "Europe/Paris"` {
		t.Errorf("after a save without them: %s", got)
	}
}

// daily is a server whose time the test sets, with one image to check.
type daily struct {
	*env
	t     *testing.T
	admin *client
	image string
	// followed counts what follows the daily check.
	followed int
}

func newDaily(t *testing.T, started string) *daily {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	d := &daily{env: e, t: t, admin: admin, image: e.registry.image("app:1")}
	e.engine.has(d.image, older, staysUp)
	e.engine.publishes(d.image, newer, staysUp)
	deployed(t, admin, "blog", map[string]string{"app": "image: '" + d.image + "'"})
	d.start(started)
	return d
}

// start is a start of Marineris.
func (d *daily) start(at string) {
	d.srv.daily.Started = d.set(at)
	d.srv.daily.Follow = []func(context.Context){func(context.Context) { d.followed++ }}
}

func (d *daily) set(at string) time.Time {
	d.t.Helper()
	now, err := time.Parse(time.RFC3339, at)
	if err != nil {
		d.t.Fatal(err)
	}
	d.store.SetClock(func() time.Time { return now.UTC() })
	return now
}

// checks tells how many daily checks run between two times, Marineris looking
// every minute, and when the first does.
func (d *daily) checks(from, to string) (count int, first string) {
	d.t.Helper()
	before := d.followed
	d.registry.requests()
	end := d.set(to)
	for now := d.set(from); !now.After(end); now = now.Add(time.Minute) {
		d.store.SetClock(func() time.Time { return now.UTC() })
		d.srv.daily.Tick(d.t.Context(), now)
		if d.followed > before && first == "" {
			first = now.UTC().Format(time.RFC3339)
		}
	}
	count = d.followed - before
	if asked := len(d.registry.requests()); asked != count {
		d.t.Errorf("%d daily checks asked the registry %d times", count, asked)
	}
	return count, first
}

func (d *daily) want(from, to string, count int, first string) {
	d.t.Helper()
	if n, at := d.checks(from, to); n != count || at != first {
		d.t.Errorf("from %s to %s: %d checks, the first at %q; want %d at %q", from, to, n, at, count, first)
	}
}

func TestTheDailyCheckRunsOnceADay(t *testing.T) {
	t.Parallel()
	d := newDaily(t, "2027-01-10T05:00:00Z")
	// In UTC until someone chooses a zone.
	d.want("2027-01-10T05:00:00Z", "2027-01-10T23:59:00Z", 1, "2027-01-10T05:10:00Z") // the first ever: nothing is known yet
	d.want("2027-01-11T00:00:00Z", "2027-01-11T23:59:00Z", 1, "2027-01-11T04:00:00Z")
	wantStates(t, d.admin, "blog", map[string]string{"app": "update_available 1"})

	// Another time or zone counts from now on: what is past today is not missed.
	d.set("2027-01-12T10:00:00Z")
	mustChangeCheck(t, d.admin, map[string]any{"update_check_time": "09:30", "update_check_zone": "Asia/Kolkata"})
	d.want("2027-01-12T10:01:00Z", "2027-01-13T10:00:00Z", 1, "2027-01-13T04:00:00Z")
	// Saving something else moves nothing.
	d.set("2027-01-14T04:00:00Z")
	mustChangeCheck(t, d.admin, map[string]any{"hub_title": "Olympus"})
	d.want("2027-01-14T04:00:00Z", "2027-01-14T10:00:00Z", 1, "2027-01-14T04:00:00Z")
}

func TestTheDailyCheckAcrossTheChangesOfClocks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ zone, at, before, after string }{
		{"Europe/Paris", "02:30", "2027-03-27T12:00:00Z", "2027-03-28T12:00:00Z"},     // does not exist
		{"Europe/Paris", "02:30", "2027-10-30T12:00:00Z", "2027-10-31T12:00:00Z"},     // comes twice
		{"America/New_York", "02:30", "2027-03-13T17:00:00Z", "2027-03-14T17:00:00Z"}, // does not exist
		{"America/New_York", "01:30", "2027-11-06T17:00:00Z", "2027-11-07T17:00:00Z"}, // comes twice
		{"Africa/Cairo", "00:15", "2027-04-29T12:00:00Z", "2027-04-30T12:00:00Z"},     // does not exist, at midnight
	} {
		t.Run(c.zone+" "+c.before, func(t *testing.T) {
			t.Parallel()
			d := newDaily(t, "2027-01-01T00:00:00Z")
			mustChangeCheck(t, d.admin, map[string]any{"update_check_time": c.at, "update_check_zone": c.zone})
			d.set(c.before)
			if err := d.store.EndDailyCheck(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n, first := d.checks(c.before, c.after); n != 1 {
				t.Errorf("%d checks, the first at %s", n, first)
			}
		})
	}
	// The same hour on the wall in winter and in summer.
	d := newDaily(t, "2027-03-26T12:00:00Z")
	mustChangeCheck(t, d.admin, map[string]any{"update_check_zone": "Europe/Paris"})
	d.want("2027-03-26T12:00:00Z", "2027-03-26T13:00:00Z", 1, "2027-03-26T12:10:00Z")
	d.want("2027-03-26T13:01:00Z", "2027-03-27T13:00:00Z", 1, "2027-03-27T03:00:00Z")
	d.want("2027-03-27T13:01:00Z", "2027-03-28T13:00:00Z", 1, "2027-03-28T02:00:00Z")
}

func TestAMissedCheckRunsTenMinutesAfterTheStart(t *testing.T) {
	t.Parallel()
	d := newDaily(t, "2027-01-10T04:00:00Z")
	d.want("2027-01-10T04:00:00Z", "2027-01-10T04:30:00Z", 1, "2027-01-10T04:00:00Z") // its time, not a missed one

	// Not missed: a restart brings no other.
	d.start("2027-01-10T12:00:00Z")
	d.want("2027-01-10T12:00:00Z", "2027-01-10T14:00:00Z", 0, "")

	// Off at night. "Check now" does not stand for it: nothing follows that one.
	d.start("2027-01-11T08:00:00Z")
	checkNow(t, d.env, d.admin)
	if d.followed != 1 {
		t.Error("what follows the daily check followed “Check now”")
	}
	d.want("2027-01-11T08:00:00Z", "2027-01-11T12:00:00Z", 1, "2027-01-11T08:10:00Z")

	// Its time comes during these ten minutes.
	d.start("2027-01-12T03:55:00Z")
	d.want("2027-01-12T03:55:00Z", "2027-01-12T12:00:00Z", 1, "2027-01-12T04:00:00Z")
}

func TestNothingIsAskedOnceTheDailyCheckIsOff(t *testing.T) {
	t.Parallel()
	d := newDaily(t, "2027-01-10T00:00:00Z")
	mustChangeCheck(t, d.admin, map[string]any{"update_check_enabled": false})
	d.want("2027-01-10T00:00:00Z", "2027-01-11T12:00:00Z", 0, "")
	checkNow(t, d.env, d.admin)
	if asked := d.registry.requests(); len(asked) != 1 || d.followed != 0 {
		t.Errorf("“Check now”: asked %q, followed %d times", asked, d.followed)
	}

	// Turned off while a check runs: nothing follows it.
	mustChangeCheck(t, d.admin, map[string]any{"update_check_enabled": true})
	d.registry.onAsk = func() {
		if _, err := d.store.UpdateSettings(context.Background(), func(st *store.Settings) error {
			st.UpdateCheckEnabled = false
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	d.srv.daily.Tick(t.Context(), d.set("2027-01-12T04:00:00Z"))
	if asked := d.registry.requests(); len(asked) != 1 || d.followed != 0 {
		t.Errorf("turned off meanwhile: asked %q, followed %d times", asked, d.followed)
	}
}

func TestADailyCheckThatFailedIsTriedAgain(t *testing.T) {
	t.Parallel()
	d := newDaily(t, "2027-01-10T04:00:00Z")
	d.docker.listErr = fmt.Errorf("the daemon does not answer")
	d.want("2027-01-10T04:00:00Z", "2027-01-10T04:05:00Z", 0, "")
	d.docker.listErr = nil
	d.want("2027-01-10T04:06:00Z", "2027-01-10T12:00:00Z", 1, "2027-01-10T04:10:00Z")
}

// A server without a battery for its clock can start years ahead.
func TestACheckMadeInTheFutureDoesNotStopTheNextOnes(t *testing.T) {
	t.Parallel()
	d := newDaily(t, "2040-01-10T04:00:00Z")
	d.want("2040-01-10T04:00:00Z", "2040-01-10T04:01:00Z", 1, "2040-01-10T04:00:00Z")
	d.start("2027-01-10T12:00:00Z")
	d.want("2027-01-10T12:00:00Z", "2027-01-11T12:00:00Z", 2, "2027-01-10T12:10:00Z")
}

func TestUpgradeFrom027ChecksEveryDayAndUpdatesNothing(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		schema, err := os.ReadFile("testdata/schema-0.2.7.sql")
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', '{"setup_complete":true,"hub_title":"Olympus"}')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO stacks(name, compose, env, created_at, updated_at) VALUES ('blog', 'services: {app: {image: x}}', '', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
	})
	st, err := e.store.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.HubTitle != "Olympus" || !st.UpdateCheckEnabled || st.UpdateCheckTime != "04:00" || st.UpdateCheckZone != "" {
		t.Errorf("after the upgrade: %+v", st)
	}
	if chosen, err := e.store.AutomaticServices(t.Context(), "blog", store.Safe); err != nil || len(chosen) != 0 {
		t.Errorf("updated automatically after the upgrade: %v %v", chosen, err)
	}
}
