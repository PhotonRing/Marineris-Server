package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

// crowdsecNotices are the notices of the Status dashboard that lead to the
// CrowdSec page: level, then message.
func crowdsecNotices(t *testing.T, c *client) string {
	t.Helper()
	var out []string
	for _, n := range noticesIn(t, c, "alerts", "suggestions") {
		if n["link"] == "/crowdsec" {
			out = append(out, fmt.Sprintf("%s: %s", n["level"], n["message"]))
		}
	}
	return strings.Join(out, "\n")
}

func crowdsecStatus(t *testing.T, c *client) string {
	t.Helper()
	st := mustDo(t, c, "GET", crowdsecStatusPath, nil).Body
	return fmt.Sprintf("enabled=%v answering=%v problem=%v", st["enabled"], st["answering"], st["problem"])
}

// What fails is named, on the page and on the Status dashboard. Bans cannot be
// changed meanwhile; Trusted addresses and sharing are saved, and the switch
// works.
func TestTheStatusDashboardAndThePageSayWhyCrowdSecCannotBeAsked(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		breaks     func(*fakeCrowdSec)
		code, says string
	}{
		"stopped":          {func(f *fakeCrowdSec) { f.down = true }, "crowdsec_not_answering", "critical: CrowdSec does not answer. Your routes still work"},
		"slow":             {func(f *fakeCrowdSec) { f.slow = time.Minute }, "crowdsec_slow", "critical: CrowdSec takes too long to answer. Your routes still work"},
		"another password": {func(f *fakeCrowdSec) { f.password = "other"; clear(f.tokens) }, "crowdsec_refused", "critical: CrowdSec refuses Marineris's account"},
		"an error":         {func(f *fakeCrowdSec) { f.fails = "GET /v1/heartbeat" }, "crowdsec_failed", "critical: CrowdSec answered with an error"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, bob := crowdsecEnv(t)
			e.crowdsec.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour})
			if got := crowdsecNotices(t, bob); got != "" {
				t.Errorf("at first the Status dashboard says: %s", got)
			}
			e.crowdsecClient.Timeout = 200 * time.Millisecond
			e.crowdsec.set(tc.breaks)
			if got := crowdsecStatus(t, bob); got != "enabled=true answering=false problem="+tc.code {
				t.Errorf("status: %s", got)
			}
			if got := crowdsecNotices(t, bob); !strings.HasPrefix(got, tc.says) || strings.Contains(got, "\n") {
				t.Errorf("the Status dashboard says: %q", got)
			}
			if tc.code != "crowdsec_failed" {
				for what, r := range map[string]resp{"lift": lift(bob, "198.51.100.7"), "ban": bob.do("POST", bansPath, map[string]string{"address": "198.51.100.8"})} {
					if r.Status < 500 || r.code() != tc.code {
						t.Errorf("%s: %d %s", what, r.Status, r.Raw)
					}
				}
			}
			if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 || r.Body["applied"] != false {
				t.Errorf("trust: %d %s", r.Status, r.Raw)
			}
			if r := share(bob, false); r.Status != 200 || r.Body["sharing"] != false {
				t.Errorf("sharing: %d %s", r.Status, r.Raw)
			}
			if got := e.crowdsec.active(); got != "198.51.100.7" {
				t.Errorf("banned: %s", got)
			}
			e.crowdsecClient.Timeout = crowdsec.Timeout
			e.crowdsec.set(func(f *fakeCrowdSec) { f.down, f.slow, f.password, f.fails = false, 0, "machine-password", "" })
			e.crowdsecAppliesTheFile()
			if got := crowdsecStatus(t, bob) + crowdsecNotices(t, bob); got != "enabled=true answering=true problem=" {
				t.Errorf("once repaired: %s", got)
			}
			if got := trusted(t, bob); !strings.Contains(got, "192.0.2.1") || strings.Contains(got, "applied=false") {
				t.Errorf("once repaired: %s", got)
			}
		})
	}
}

// The Status dashboard has a limit of its own, shorter than the page's, and does not
// read the Community list.
func TestTheStatusDashboardDoesNotWaitForCrowdSec(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if got := crowdsecNotices(t, bob); got != "" || e.crowdsec.called("GET /v1/decisions") != 0 {
		t.Errorf("it says %q, and read the decisions %d times", got, e.crowdsec.called("GET /v1/decisions"))
	}
	e.crowdsec.set(func(f *fakeCrowdSec) { f.slow = time.Minute })
	start := time.Now()
	if got := crowdsecNotices(t, bob); !strings.HasPrefix(got, "critical: CrowdSec takes too long") {
		t.Errorf("it says %q", got)
	}
	if took := time.Since(start); took > crowdsec.Timeout-time.Second {
		t.Errorf("the Status dashboard took %s", took)
	}
}

func TestCrowdSecTurnedOffIsNotAFailure(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.setCrowdSec(false)
	if got := crowdsecStatus(t, bob) + crowdsecNotices(t, bob); got != "enabled=false answering=true problem=" {
		t.Error(got)
	}
}

// The compose.yml of 0.2.5: Marineris is not on CrowdSec's network, and
// CrowdSec's container has no folder of Marineris's. Either is enough.
func TestAnOldComposeFileIsNotAFailure(t *testing.T) {
	t.Parallel()
	noFolder := func(e *env) {
		e.setDocker(func(f *fakeDocker) {
			f.crowdsec.Mounts = []string{"/data/secrets/crowdsec-bouncer.key:/run/secrets/bouncer_key (bind)", "crowdsec-db:/var/lib/crowdsec/data (volume)"}
		})
	}
	apart := func(e *env) { e.srv.CrowdSec = noCrowdSec{} }
	for name, old := range map[string]func(*env){
		"as in 0.2.5":              func(e *env) { noFolder(e); apart(e) },
		"CrowdSec stopped too":     func(e *env) { noFolder(e); apart(e); e.setDocker(func(f *fakeDocker) { f.crowdsec.State = "exited" }) },
		"Docker does not answer":   func(e *env) { apart(e); e.docker.inspectErr = errors.New("the daemon does not answer") },
		"only CrowdSec's is old":   func(e *env) { noFolder(e); e.crowdsec.set(func(f *fakeCrowdSec) { f.password = "never registered" }) },
		"CrowdSec knows Marineris": noFolder, // from a newer compose.yml, before
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, bob := crowdsecEnv(t)
			old(e)
			if got := crowdsecStatus(t, bob); got != "enabled=true answering=false problem=old_compose" {
				t.Errorf("status: %s", got)
			}
			if got := crowdsecNotices(t, bob); !strings.HasPrefix(got, "info: compose.yml is older than this version") || strings.Contains(got, "\n") {
				t.Errorf("the Status dashboard says: %q", got)
			}
			r := trust(bob, "192.0.2.1", "", nil)
			if r.Status != 409 || r.code() != "old_compose" || !strings.Contains(fmt.Sprint(r.Body["error"]), "docker compose up -d") {
				t.Errorf("trust: %d %s", r.Status, r.Raw)
			}
			if got := e.audited("trusted_address.add", "%s %s %s %v %s"); len(got) != 1 || got[0] != "bob trusted_address.add 192.0.2.1 false old_compose" {
				t.Errorf("audit: %q", got)
			}
			if got := trusted(t, bob); strings.Contains(got, "192.0.2.1") {
				t.Errorf("saved: %s", got)
			}
			if r := share(bob, false); r.Status != 200 || sharingIn(r) != "off waiting" {
				t.Errorf("sharing: %d %s", r.Status, r.Raw)
			}
			if name == "CrowdSec knows Marineris" {
				return // Bans can be seen and changed
			}
			const why = "compose.yml is older than this version of Marineris"
			ban := func() resp { return bob.do("POST", bansPath, map[string]string{"address": "198.51.100.8"}) }
			for _, tc := range []struct {
				what, says string
				r          resp
			}{
				{"ban", "198.51.100.8 is not banned: " + why, ban()},
				{"list", why, bob.do("GET", bansPath, nil)},
				{"search", why, bob.do("GET", bansPath+"/search?address=192.0.2.1", nil)},
				{"detections", why, bob.do("GET", detectionsPath, nil)},
				{"detection", why, bob.do("GET", detectionsPath+"/1", nil)},
				{"lift", why, lift(bob, "198.51.100.7")},
				{"effect", why, effectOf(bob, "192.0.2.1")},
				{"ban again", "198.51.100.8 is not banned: " + why, ban()},
			} {
				if tc.r.Status != 409 || tc.r.code() != "old_compose" || !strings.HasPrefix(fmt.Sprint(tc.r.Body["error"]), tc.says) {
					t.Errorf("%s: %d %s", tc.what, tc.r.Status, tc.r.Raw)
				}
			}
		})
	}
}

// Docker that cannot be asked explains nothing: CrowdSec's own answer counts.
func TestWithoutDockerAFailureStaysAFailure(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.docker.inspectErr = errors.New("the daemon does not answer")
	if got := crowdsecStatus(t, bob); got != "enabled=true answering=true problem=" {
		t.Error(got)
	}
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 {
		t.Errorf("trust: %d %s", r.Status, r.Raw)
	}
	e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true })
	if got := crowdsecStatus(t, bob); got != "enabled=true answering=false problem=crowdsec_not_answering" {
		t.Error(got)
	}
}

// The switch is Caddy's: it works whatever keeps Marineris from CrowdSec.
func TestTheSwitchWorksWithoutCrowdSec(t *testing.T) {
	t.Parallel()
	for name, breaks := range map[string]func(*env){
		"stopped": func(e *env) { e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true }) },
		"an old compose.yml": func(e *env) {
			e.srv.CrowdSec = noCrowdSec{}
			e.setDocker(func(f *fakeDocker) { f.crowdsec.Mounts = nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, bob := switchEnv(t)
			breaks(e)
			for _, tc := range [][2]string{{crowdsecOffPath, "says off, not enforced"}, {crowdsecOnPath, "says on, enforced"}} {
				mustDo(t, bob, "POST", tc[0], nil)
				if got := e.enforcement(bob); got != tc[1] {
					t.Errorf("%s: %s", tc[0], got)
				}
			}
		})
	}
}
