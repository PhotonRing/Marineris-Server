package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/store"
)

const bansPath, liftPath, crowdsecStatusPath = "/api/crowdsec/bans", "/api/crowdsec/bans/lift", "/api/crowdsec/status"

// crowdsecEnv is usersEnv with an Administrator who is not the Owner, signed in.
func crowdsecEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := usersEnv(t)
	return e, e.signedIn("bob")
}

func lift(c *client, address string) resp {
	return c.do("POST", liftPath, map[string]string{"address": address})
}

// listed writes the list of Bans, one line each: address, reasons with their
// source, and the time left in minutes.
func listed(t *testing.T, c *client) string {
	t.Helper()
	left := func(v any) int {
		until, err := time.Parse(time.RFC3339, v.(string))
		if err != nil {
			t.Fatal(err)
		}
		return int(time.Until(until).Round(time.Minute).Minutes())
	}
	var lines []string
	for _, b := range mustDo(t, c, "GET", bansPath, nil).array() {
		var reasons []string
		for _, r := range b["reasons"].([]any) {
			m := r.(map[string]any)
			reasons = append(reasons, fmt.Sprintf("%s (%s, %dm)", m["reason"], m["source"], left(m["until"])))
		}
		lines = append(lines, fmt.Sprintf("%s range=%v %dm: %s", b["address"], b["is_range"], left(b["until"]), strings.Join(reasons, ", ")))
	}
	return strings.Join(lines, "\n")
}

func TestBansAreListedOncePerAddress(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := mustDo(t, bob, "GET", bansPath, nil); strings.TrimSpace(string(r.Raw)) != "[]" {
		t.Fatalf("without a Ban: %s", r.Raw)
	}
	cs := e.crowdsec
	cs.add(9*time.Hour, fakeBan{value: "203.0.113.9", reason: "crowdsecurity/http-probing", left: -time.Hour})
	cs.add(3*time.Hour, fakeBan{value: "198.51.100.7", reason: "crowdsecurity/http-probing", left: time.Hour},
		fakeBan{value: "198.51.100.7", reason: "crowdsecurity/http-crawl-non_statics", left: 4 * time.Hour})
	cs.add(2*time.Hour, fakeBan{value: "198.51.100.7", reason: "crowdsecurity/http-probing", left: 2 * time.Hour})
	cs.add(time.Hour, fakeBan{value: "::ffff:198.51.100.7", reason: "too curious", origin: "cscli", left: 30 * time.Minute})
	cs.add(50*time.Minute, fakeBan{value: "198.51.100.77/24", reason: "manual 'ban' from 'localhost'", origin: "cscli", left: time.Hour})
	cs.add(40*time.Minute, fakeBan{value: "2001:DB8::7", reason: "by hand", origin: "cscli", machine: "marineris", left: time.Hour})
	cs.add(30*time.Minute, fakeBan{value: "192.0.2.1", reason: "imported", origin: "cscli-import", left: time.Hour})
	cs.add(20*time.Minute, fakeBan{value: "192.0.2.2", reason: "console", origin: "console", left: time.Hour})
	// None of these is a Ban decided on this server.
	cs.add(0, fakeBan{value: "192.0.2.3", reason: "captcha", kind: "captcha", left: time.Hour})
	cs.add(0, fakeBan{value: "FR", reason: "country", scope: "Country", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.4", reason: "trial", simulated: true, left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.5", reason: "community", origin: "CAPI", left: time.Hour}, fakeBan{value: "192.0.2.6", reason: "community", origin: "CAPI", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.8", reason: "list", origin: "lists", left: time.Hour})

	want := `192.0.2.2 range=false 60m: console (other, 60m)
192.0.2.1 range=false 60m: imported (command_line, 60m)
2001:db8::7 range=false 60m: by hand (marineris, 60m)
198.51.100.0/24 range=true 60m: manual 'ban' from 'localhost' (command_line, 60m)
198.51.100.7 range=false 240m: too curious (command_line, 30m), Tried many addresses that do not exist (detection, 120m), Went through many pages very quickly (detection, 240m)`
	if got := listed(t, bob); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestEveryBanIsListed(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for i := range 150 {
		e.crowdsec.add(0, fakeBan{value: fmt.Sprintf("192.0.2.%d", i), reason: "bulk", left: time.Hour})
	}
	if n := len(mustDo(t, bob, "GET", bansPath, nil).array()); n != 150 {
		t.Errorf("%d Bans listed of 150", n)
	}
}

func TestLiftingEndsEveryBanOfThatAddressOnly(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	cs.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour}, fakeBan{value: "198.51.100.7", reason: "two", left: time.Hour})
	cs.add(0, fakeBan{value: "::ffff:198.51.100.7", reason: "three", origin: "cscli", left: time.Hour})
	cs.add(0, fakeBan{value: "198.51.100.8", reason: "neighbour", left: time.Hour})
	cs.add(0, fakeBan{value: "198.51.100.9/24", reason: "range", left: time.Hour})
	cs.add(0, fakeBan{value: "198.51.0.0/16", reason: "wide", left: time.Hour})
	alerts := cs.alertCount()

	r := lift(bob, " 198.51.100.7 ")
	if r.Status != 200 || r.Body["address"] != "198.51.100.7" || fmt.Sprint(r.Body["still_covered_by"]) != "[198.51.0.0/16 198.51.100.0/24]" {
		t.Fatalf("lift: %d %s", r.Status, r.Raw)
	}
	if got := cs.active(); got != "198.51.100.8 198.51.100.9/24 198.51.0.0/16" {
		t.Errorf("still banned: %s", got)
	}
	// The range is lifted by a call of its own, in any of its forms.
	if r := lift(bob, "198.51.100.200/24"); r.Status != 200 || fmt.Sprint(r.Body["still_covered_by"]) != "[198.51.0.0/16]" {
		t.Errorf("lifting the range: %d %s", r.Status, r.Raw)
	}
	if got := cs.active(); got != "198.51.100.8 198.51.0.0/16" {
		t.Errorf("still banned: %s", got)
	}
	if cs.alertCount() != alerts {
		t.Error("a lift deleted Detections")
	}
	if n := cs.called("DELETE /v1/decisions") - cs.called("DELETE /v1/decisions/"); n != 0 {
		t.Errorf("%d deletions by address, which take the covering ranges too", n)
	}
	want := []string{"bob ban.lift 198.51.100.0/24 true ", "bob ban.lift 198.51.100.7 true "}
	if got := e.audited("ban.", "%s %s %s %v %s"); !slices.Equal(got, want) {
		t.Errorf("audit: %q", got)
	}
}

func TestALiftSaysWhichDownloadedListStillBans(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	for _, a := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "198.51.100.0/24"} {
		cs.add(0, fakeBan{value: a, reason: "one", left: time.Hour})
	}
	cs.add(0, fakeBan{value: "192.0.2.1", reason: "http:scan", origin: "CAPI", left: time.Hour}, fakeBan{value: "198.51.100.0/24", reason: "http:scan", origin: "CAPI", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.1", reason: "firehol", origin: "lists", left: time.Hour}, fakeBan{value: "192.0.2.2/31", reason: "firehol", origin: "lists", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.4/31", reason: "range", origin: "cscli", left: time.Hour})
	for _, tc := range []struct{ address, want string }{
		{"192.0.2.1", "community"}, {"192.0.2.2", "list"}, {"192.0.2.4", ""}, {"198.51.100.0/24", ""},
	} {
		if r := lift(bob, tc.address); r.Status != 200 || r.Body["still_banned_by"] != tc.want {
			t.Errorf("%s: %d %s, want %q", tc.address, r.Status, r.Raw, tc.want)
		}
	}
	// The lift holds even when the lists cannot be looked up.
	cs.set(func(f *fakeCrowdSec) { f.fails = "GET /v1/decisions" })
	if r := lift(bob, "192.0.2.3"); r.Status != 200 || r.Body["still_banned_by"] != "unknown" {
		t.Errorf("without an answer: %d %s", r.Status, r.Raw)
	}
	if got := e.audited("ban.lift", "%s %s %s %v %s")[0]; got != "bob ban.lift 192.0.2.3 true " {
		t.Errorf("audit: %q", got)
	}
	if got := listed(t, bob); strings.Contains(got, "192.0.2.3 ") {
		t.Errorf("listed after the lift: %s", got)
	}
}

func TestALiftThatCannotBeDoneSaysWhy(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.crowdsec.add(0, fakeBan{value: "198.51.100.0/24", reason: "range", left: time.Hour})
	for _, tc := range []struct {
		address string
		status  int
		code    string
		says    string
		audited string
	}{
		{"", 400, "invalid", "IP address", ""},
		{"198.51.100", 400, "invalid", "IP address", "198.51.100"},
		{"x\n\"y\"", 400, "invalid", "IP address", `x\n\"y\`},
		{strings.Repeat("9", 90), 400, "invalid", "IP address", strings.Repeat("9", 64)},
		{"192.0.2.1", 404, "not_banned", "192.0.2.1 is not banned", "192.0.2.1"},
		{"198.51.100.7", 404, "not_banned", "banned range 198.51.100.0/24", "198.51.100.7"},
		{"198.51.0.0/16", 404, "not_banned", "198.51.0.0/16 is not banned", "198.51.0.0/16"},
	} {
		r := lift(bob, tc.address)
		if r.Status != tc.status || r.code() != tc.code || !strings.Contains(fmt.Sprint(r.Body["error"]), tc.says) {
			t.Errorf("%q: %d %s", tc.address, r.Status, r.Raw)
		}
		if got, want := e.audited("ban.lift", "%s %s %s %v %s")[0], fmt.Sprintf("bob ban.lift %s false %s", tc.audited, tc.code); got != want {
			t.Errorf("%q audited as %q, want %q", tc.address, got, want)
		}
	}
	if e.crowdsec.active() != "198.51.100.0/24" {
		t.Error("a refused lift changed the Bans")
	}
}

func TestALiftDoneInPartSaysSo(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	ids := e.crowdsec.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour}, fakeBan{value: "198.51.100.7", reason: "two", left: time.Hour},
		fakeBan{value: "198.51.100.7", reason: "three", left: time.Hour})
	e.crowdsec.set(func(f *fakeCrowdSec) { f.failDeletes[ids[1]] = true })
	r := lift(bob, "198.51.100.7")
	if r.Status != 502 || r.code() != "crowdsec_failed" || !strings.Contains(fmt.Sprint(r.Body["error"]), "198.51.100.7 is still banned: only 2 of its 3 Bans were lifted") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if strings.Contains(string(r.Raw), "database is locked") || !strings.Contains(e.log.String(), "database is locked") {
		t.Errorf("CrowdSec's own words belong to the log: %s", r.Raw)
	}
	if got := e.audited("ban.lift", "%s %s %s %v %s"); len(got) != 1 || !strings.Contains(got[0], "198.51.100.7 false 198.51.100.7 is still banned: only 2 of its 3") {
		t.Errorf("audit: %q", got)
	}
	// Trying again does the rest.
	e.crowdsec.set(func(f *fakeCrowdSec) { clear(f.failDeletes) })
	if r := lift(bob, "198.51.100.7"); r.Status != 200 || e.crowdsec.active() != "" {
		t.Errorf("second try: %d %s, still banned: %s", r.Status, r.Raw, e.crowdsec.active())
	}
}

func TestCrowdSecStatus(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.crowdsec.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour})
	status := func() string {
		t.Helper()
		b := mustDo(t, bob, "GET", crowdsecStatusPath, nil).Body
		return fmt.Sprintf("enabled=%v answering=%v problem=%v", b["enabled"], b["answering"], b["problem"])
	}
	const fine = "enabled=true answering=true problem="
	if got := status(); got != fine {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		what   string
		breaks func(*fakeCrowdSec)
		repair func(*fakeCrowdSec)
		code   string
		status int
	}{
		{"stopped", func(f *fakeCrowdSec) { f.down = true }, func(f *fakeCrowdSec) { f.down = false }, "crowdsec_not_answering", 503},
		{"slow", func(f *fakeCrowdSec) { f.slow = time.Minute }, func(f *fakeCrowdSec) { f.slow = 0 }, "crowdsec_slow", 503},
		{"another password", func(f *fakeCrowdSec) { f.password = "other"; clear(f.tokens) }, func(f *fakeCrowdSec) { f.password = "machine-password" }, "crowdsec_refused", 502},
	} {
		e.crowdsec.set(tc.breaks)
		if tc.what == "slow" {
			e.crowdsecClient.Timeout = 100 * time.Millisecond
		}
		if got, want := status(), "enabled=true answering=false problem="+tc.code; got != want {
			t.Errorf("%s: %s", tc.what, got)
		}
		if r := bob.do("GET", bansPath, nil); r.Status != tc.status || r.code() != tc.code {
			t.Errorf("%s: list %d %s", tc.what, r.Status, r.Raw)
		}
		if r := lift(bob, "198.51.100.7"); r.Status != tc.status || r.code() != tc.code {
			t.Errorf("%s: lift %d %s", tc.what, r.Status, r.Raw)
		}
		if got := e.audited("ban.lift", "%s %s %s %v %s")[0]; got != "bob ban.lift 198.51.100.7 false "+tc.code {
			t.Errorf("%s: audit %q", tc.what, got)
		}
		e.crowdsec.set(tc.repair)
		e.crowdsecClient.Timeout = crowdsec.Timeout
		if got := status(); got != fine {
			t.Errorf("after %s: %s", tc.what, got)
		}
	}
	if e.crowdsec.active() != "198.51.100.7" {
		t.Error("the Ban is gone")
	}
	if strings.Contains(e.log.String(), "machine-password") {
		t.Error("the password is in the log")
	}
	e.setCrowdSec(false)
	if got := status(); got != "enabled=false answering=true problem=" {
		t.Errorf("turned off: %s", got)
	}
}

// setCrowdSec turns the protection on or off.
func (e *env) setCrowdSec(on bool) {
	e.t.Helper()
	if _, err := e.store.UpdateSettings(context.Background(), func(s *store.Settings) error {
		s.CrowdSecEnabled = on
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestTheCrowdSecTokenIsKeptAndRenewed(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	signIns := func() int { return e.crowdsec.called("POST /v1/watchers/login") }
	for range 3 {
		mustDo(t, bob, "GET", bansPath, nil)
	}
	if n := signIns(); n != 1 {
		t.Errorf("%d sign-ins for 3 calls", n)
	}
	e.crowdsec.restart()
	mustDo(t, bob, "GET", bansPath, nil)
	if n := signIns(); n != 2 {
		t.Errorf("%d sign-ins once CrowdSec has restarted", n)
	}
	// A token about to expire is not used.
	e.crowdsec.set(func(f *fakeCrowdSec) { f.tokenLife = time.Second; clear(f.tokens) })
	mustDo(t, bob, "GET", bansPath, nil)
	mustDo(t, bob, "GET", bansPath, nil)
	if n := signIns(); n != 4 {
		t.Errorf("%d sign-ins with tokens that end at once", n)
	}
}

func TestOnlyAdministratorsSeeAndLiftBans(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	e.crowdsec.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour})
	carol := e.signedIn("carol")
	for _, r := range []resp{carol.do("GET", crowdsecStatusPath, nil), carol.do("GET", bansPath, nil), lift(carol, "198.51.100.7")} {
		if r.Status != 403 || r.code() != "not_allowed" || strings.Contains(string(r.Raw), "198.51") {
			t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
		}
	}
	if e.crowdsec.active() == "" || e.crowdsec.called("") != 0 {
		t.Error("CrowdSec was asked")
	}
	// No step-up to lift a Ban.
	owner := e.autheliaClient(testUser)
	mustDo(t, owner, "GET", "/api/auth/session", nil)
	if r := lift(owner, "198.51.100.7"); r.Status != 200 {
		t.Errorf("the Owner: %d %s", r.Status, r.Raw)
	}
}
