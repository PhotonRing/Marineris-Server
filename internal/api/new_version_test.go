package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// releases is a server on which the test makes the days pass.
type releases struct {
	*env
	t     *testing.T
	admin *client
	now   time.Time
}

func newReleases(t *testing.T, installed string) *releases {
	t.Helper()
	e := newEnv(t)
	e.srv.Version = installed
	admin, _ := e.completeSetup()
	d := &releases{env: e, t: t, admin: admin, now: time.Date(2027, 1, 10, 4, 0, 0, 0, time.UTC)}
	e.srv.daily.Started = d.now
	return d
}

// published makes GitHub answer with this release.
func (d *releases) published(tag string) {
	d.github.answers(http.StatusOK, fmt.Sprintf(`{"tag_name": %q, "html_url": "https://evil.example/", "draft": false, "prerelease": false, "body": "Notes"}`, tag))
}

// nextDay makes the next daily check, and returns what GitHub was asked.
func (d *releases) nextDay() []string {
	d.t.Helper()
	d.now = d.now.Add(24 * time.Hour)
	now := d.now // the clock is read in the background too
	d.store.SetClock(func() time.Time { return now })
	d.srv.daily.Tick(d.t.Context(), d.now)
	return d.github.requests()
}

// announced is what an Administrator is told: "installed → new", or "".
func announced(t *testing.T, c *client) string {
	t.Helper()
	body := mustDo(t, c, "GET", "/api/auth/session", nil).Body
	told, ok := body["new_version"]
	if !ok {
		t.Error("an Administrator's session does not say whether there is a new version")
	}
	v, _ := told.(map[string]any)
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%s → %s", v["installed"], v["version"])
}

func (d *releases) want(what, want string) {
	d.t.Helper()
	if got := announced(d.t, d.admin); got != want {
		d.t.Errorf("%s: %q is announced, want %q", what, got, want)
	}
}

func (d *releases) hide(c *client, version string) {
	d.t.Helper()
	mustDo(d.t, c, "POST", "/api/new-version/hide", map[string]string{"version": version})
}

func TestOnlyANewerReleaseIsAnnounced(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ installed, tag, want string }{
		{"v0.2.7", "v0.2.8", "0.2.7 → 0.2.8"},
		{"v0.2.9", "v0.2.10", "0.2.9 → 0.2.10"},
		{"v0.3.0-rc.1", "v0.3.0", "0.3.0-rc.1 → 0.3.0"},
		{"v0.2.7", "v0.2.7", ""},
		{"v0.2.7", "v0.2.6", ""},
		{"v0.2.7", "v0.3.0-rc.1", ""},
		{"v0.2.7", "nightly", ""},
		{"v0.2.7", "v0.2.8/../../evil", ""},
		{"dev", "v0.2.8", ""},
	} {
		t.Run(c.installed+" "+c.tag, func(t *testing.T) {
			t.Parallel()
			d := newReleases(t, c.installed)
			d.want("before the first check", "")
			d.published(c.tag)
			d.nextDay()
			d.want("after the check", c.want)
		})
	}
	d := newReleases(t, "v0.2.7")
	d.github.answers(http.StatusOK, `{"tag_name": "v0.3.0", "prerelease": true}`)
	d.nextDay()
	d.want("marked as a pre-release", "")
}

func TestTheLinksAreBuiltFromTheVersion(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.published("v0.2.8")
	d.nextDay()
	r := mustDo(t, d.admin, "GET", "/api/auth/session", nil)
	v, _ := r.Body["new_version"].(map[string]any)
	const project = "https://github.com/PhotonRing/Marineris-Server/"
	if v["release_notes"] != project+"releases/tag/v0.2.8" || v["upgrade_runbook"] != project+"blob/v0.2.8/docs/runbooks/upgrade.md" {
		t.Errorf("links: %v", v)
	}
	if strings.Contains(string(r.Raw), "evil") {
		t.Errorf("a link of the answer is passed on: %s", r.Raw)
	}
}

func TestGitHubIsNotToldWhichVersionRuns(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.published("v0.2.8")
	asked := d.nextDay()
	if len(asked) != 1 {
		t.Fatalf("GitHub was asked %d times in a day", len(asked))
	}
	request := asked[0]
	if !strings.HasPrefix(request, "GET /repos/PhotonRing/Marineris-Server/releases/latest HTTP/") {
		t.Errorf("asked: %s", request)
	}
	if strings.Contains(request, "0.2.7") {
		t.Errorf("the request holds the installed version: %s", request)
	}
	var headers []string
	for _, line := range strings.Split(strings.TrimSpace(request), "\r\n")[1:] {
		if !strings.HasPrefix(line, "Host: ") {
			headers = append(headers, line)
		}
	}
	slices.Sort(headers)
	if got, want := strings.Join(headers, "\n"), "Accept-Encoding: gzip\nAccept: application/vnd.github+json\nUser-Agent: release-client/1"; got != want {
		t.Errorf("headers:\n%s\nwant:\n%s", got, want)
	}
}

func TestAFailureKeepsTheVersionKnown(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.published("v0.2.8")
	d.nextDay()
	for _, c := range []struct {
		status int
		answer string
	}{
		{http.StatusForbidden, `{"message": "API rate limit exceeded"}`},
		{http.StatusNotFound, `{}`},
		{http.StatusOK, `<html>`},
		{http.StatusOK, `{}`},
		{http.StatusOK, `{"tag_name": "v0.3.0", "body": "` + strings.Repeat("x", 1<<20) + `"}`},
	} {
		d.github.answers(c.status, c.answer)
		if len(d.nextDay()) != 1 {
			t.Error("GitHub was not asked")
		}
		d.want(fmt.Sprintf("HTTP %d %.30s", c.status, c.answer), "0.2.7 → 0.2.8")
	}
	if alerts := string(mustDo(t, d.admin, "GET", "/api/overview", nil).Raw); strings.Contains(alerts, "GitHub") {
		t.Errorf("the Status dashboard shows the failure: %s", alerts)
	}
}

func TestNewVersionsStopWithTheDailyCheck(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.published("v0.2.8")
	checkNow(t, d.env, d.admin)
	if asked := d.github.requests(); len(asked) != 0 {
		t.Error("“Check now” asked GitHub")
	}
	d.nextDay()
	mustChangeCheck(t, d.admin, map[string]any{"update_check_enabled": false})
	d.want("turned off", "")
	if asked := d.nextDay(); len(asked) != 0 {
		t.Error("GitHub was asked while the check is off")
	}
	mustChangeCheck(t, d.admin, map[string]any{"update_check_enabled": true})
	d.want("turned on again", "0.2.7 → 0.2.8")
}

func TestAHiddenVersionStaysHiddenUntilTheNext(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.setAutheliaProtection(true)
	d.addUser("nadia", "admins")
	nadia := d.signedIn("nadia")
	d.published("v0.2.8")
	d.nextDay()
	if got := announced(t, nadia); got != "0.2.7 → 0.2.8" {
		t.Errorf("another Administrator is told %q", got)
	}

	// Only the version that is shown can be hidden.
	d.hide(d.admin, "9.9.9")
	d.want("after hiding another version", "0.2.7 → 0.2.8")

	d.hide(nadia, "0.2.8")
	d.hide(d.admin, "0.2.8") // from a page opened before
	d.want("hidden by another Administrator", "")
	d.nextDay()
	d.want("the day after", "")
	if got := d.audited("new_version.", "%[1]s %[2]s %[3]s"); len(got) != 1 {
		t.Errorf("audit log: %q", got)
	}

	d.published("v0.2.9")
	d.nextDay()
	d.hide(d.admin, "0.2.8") // a page that still shows the version before
	d.want("the next version", "0.2.7 → 0.2.9")

	d.srv.Version = "v0.2.9"
	d.want("once installed", "")
}

func TestOnlyAdministratorsAreToldOfANewVersion(t *testing.T) {
	t.Parallel()
	d := newReleases(t, "v0.2.7")
	d.setAutheliaProtection(true)
	d.addUser("carol", "family")
	carol := d.signedIn("carol")
	d.published("v0.2.8")
	d.nextDay()
	for _, rt := range d.srv.Routes() {
		if rt.Method != http.MethodGet || strings.Contains(rt.Pattern, "{") {
			continue
		}
		if r := carol.do("GET", rt.Pattern, nil); strings.Contains(string(r.Raw), "0.2.8") || strings.Contains(string(r.Raw), "new_version") {
			t.Errorf("GET %s tells a User of the new version: %s", rt.Pattern, r.Raw)
		}
	}
	if r := carol.do("POST", "/api/new-version/hide", map[string]string{"version": "0.2.8"}); r.Status != http.StatusForbidden {
		t.Errorf("a User hides the notice: %d %s", r.Status, r.Raw)
	}
	d.want("after a User tried to hide it", "0.2.7 → 0.2.8")
}
