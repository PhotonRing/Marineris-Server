package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

func banAddress(c *client, address, duration, reason string) resp {
	return c.do("POST", bansPath, map[string]string{"address": address, "duration": duration, "reason": reason})
}

func TestAnAdministratorBansAnAddressOrARange(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for _, tc := range []struct{ address, duration, reason, canonical string }{
		{" 198.51.100.7 ", "", "", "198.51.100.7"},
		{"198.51.100.77/24", "1d", "  Fills the “contact” form; $(id) <b> ", "198.51.100.0/24"},
		{"::ffff:192.0.2.9", "7d", "seven", "192.0.2.9"},
		{"2001:DB8:0:1::7/64", "30d", "thirty", "2001:db8:0:1::/64"},
		{"192.0.2.10", "1y", "a year", "192.0.2.10"},
	} {
		r := banAddress(bob, tc.address, tc.duration, tc.reason)
		if r.Status != 200 || r.Body["address"] != tc.canonical || r.Body["until"] == nil {
			t.Errorf("%s: %d %s", tc.address, r.Status, r.Raw)
		}
	}
	got := strings.Split(listed(t, bob), "\n")
	slices.Sort(got)
	want := []string{
		`192.0.2.10 range=false 525600m: a year (marineris, 525600m)`,
		`192.0.2.9 range=false 10080m: seven (marineris, 10080m)`,
		`198.51.100.0/24 range=true 1440m: Fills the “contact” form; $(id) <b> (marineris, 1440m)`,
		`198.51.100.7 range=false 240m:  (marineris, 240m)`,
		`2001:db8:0:1::/64 range=true 43200m: thirty (marineris, 43200m)`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	audit := e.audited("ban.", "%s %s %s %v %s")
	if len(audit) != 5 || !strings.HasPrefix(audit[4], "bob ban.add 198.51.100.7 true until ") {
		t.Errorf("audit: %q", audit)
	}
	// What Marineris bans, it lifts.
	if r := lift(bob, "2001:db8:0:1::/64"); r.Status != 200 {
		t.Errorf("lift: %d %s", r.Status, r.Raw)
	}
}

func TestABanRefusedSaysWhy(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	bob.header["X-Forwarded-For"] = "203.0.113.24"
	// Waiting: CrowdSec has not applied them.
	for _, address := range []string{"192.0.2.32/28", "2001:db8:1::7", "198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4"} {
		if r := trust(bob, address, "", nil); r.Status != 200 {
			t.Fatal(string(r.Raw))
		}
	}
	e.crowdsec.set(func(f *fakeCrowdSec) {
		// Marineris's own list may be late: 192.0.2.99 is no longer trusted.
		f.allowlists = []fakeAllowlist{{"marineris", []string{"192.0.2.99"}}, {"uptime", []string{"192.0.2.200/29", "::ffff:192.0.2.120"}}}
	})
	for _, tc := range []struct {
		address, duration, reason string
		status                    int
		code, says, audited       string
	}{
		{"", "", "", 400, "invalid", "address: must be an IP address", ""},
		{"x\n\"y\"", "", "", 400, "invalid", "address: must be an IP address", `x\n\"y\`},
		{"198.51.0.0/15", "", "", 400, "invalid", "address: is too wide: at most a /16", "198.50.0.0/15"},
		{"2001:db8::/31", "", "", 400, "invalid", "address: is too wide: at most a /32", "2001:db8::/31"},
		{"::ffff:0:0/90", "", "", 400, "invalid", "address: holds IPv4 addresses written as IPv6", "::ffc0:0:0/90"},
		{"192.0.2.1", "2h", "", 400, "invalid", "duration: must be one of 4h, 1d, 7d, 30d, 1y", "192.0.2.1"},
		{"192.0.2.1", "", strings.Repeat("é", 201), 400, "invalid", "reason: is limited to 200", "192.0.2.1"},
		{"192.0.2.1", "", "a\u202eb", 400, "invalid", "reason: must not contain control", "192.0.2.1"},
		{"10.1.2.3", "", "", 409, "special_address", "10.1.2.3 cannot be banned: it overlaps 10.0.0.0/8 (private networks)", "10.1.2.3"},
		{"::ffff:127.0.0.1", "", "", 409, "special_address", "127.0.0.0/8", "127.0.0.1"},
		{"fe80::1", "", "", 409, "special_address", "fe80::/10", "fe80::1"},
		{"203.0.113.24", "", "", 409, "own_address", "your current address, 203.0.113.24", "203.0.113.24"},
		{"::ffff:203.0.113.24", "", "", 409, "own_address", "your current address, 203.0.113.24", "203.0.113.24"},
		{"203.0.0.0/16", "", "", 409, "own_address", "your current address, 203.0.113.24", "203.0.0.0/16"},
		{"192.0.2.33", "", "", 409, "trusted_address", "the Trusted address 192.0.2.32/28", "192.0.2.33"},
		{"2001:db8:1::/48", "", "", 409, "trusted_address", "the Trusted address 2001:db8:1::7", "2001:db8:1::/48"},
		{"198.51.100.0/24", "", "", 409, "trusted_address", "the Trusted addresses 198.51.100.4, 198.51.100.3, 198.51.100.2 and 1 more", "198.51.100.0/24"},
		{"192.0.2.201", "", "", 409, "trusted_elsewhere", "192.0.2.200/29, never banned either (“uptime”, managed outside Marineris)", "192.0.2.201"},
		{"192.0.2.120", "", "", 409, "trusted_elsewhere", "192.0.2.120, never banned either", "192.0.2.120"},
	} {
		r := banAddress(bob, tc.address, tc.duration, tc.reason)
		if r.Status != tc.status || r.code() != tc.code || !strings.Contains(fmt.Sprint(r.Body["error"]), tc.says) {
			t.Errorf("%q: %d %s", tc.address, r.Status, r.Raw)
		}
		if got, want := e.audited("ban.add", "%s %s %s %v %s")[0], fmt.Sprintf("bob ban.add %s false %s", tc.audited, tc.code); got != want {
			t.Errorf("%q audited as %q, want %q", tc.address, got, want)
		}
	}
	if n := e.crowdsec.called("POST /v1/alerts"); n != 0 {
		t.Errorf("%d refused Bans were sent", n)
	}
	for _, address := range []string{"192.0.2.99", "203.0.113.25"} {
		if r := banAddress(bob, address, "", ""); r.Status != 200 {
			t.Errorf("%s: %d %s", address, r.Status, r.Raw)
		}
	}
}

func TestABanThatFailsSaysSo(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for _, tc := range []struct {
		what           string
		breaks, repair func(*fakeCrowdSec)
		status         int
		code, says     string
	}{
		{"stopped", func(f *fakeCrowdSec) { f.down = true }, func(f *fakeCrowdSec) { f.down = false }, 503, "crowdsec_not_answering", "192.0.2.1 is not banned: CrowdSec does not answer"},
		{"another password", func(f *fakeCrowdSec) { f.password = "other"; clear(f.tokens) }, func(f *fakeCrowdSec) { f.password = "machine-password" }, 502, "crowdsec_refused", "192.0.2.1 is not banned: CrowdSec refuses"},
		{"no allowlists", func(f *fakeCrowdSec) { f.fails = "GET /v1/allowlists" }, func(f *fakeCrowdSec) { f.fails = "" }, 502, "crowdsec_failed", "192.0.2.1 is not banned: CrowdSec answered with an error"},
		{"no writing", func(f *fakeCrowdSec) { f.fails = "POST /v1/alerts" }, func(f *fakeCrowdSec) { f.fails = "" }, 502, "crowdsec_failed", "192.0.2.1 is not banned: CrowdSec answered with an error"},
	} {
		e.crowdsec.set(tc.breaks)
		r := banAddress(bob, "192.0.2.1", "", "")
		if r.Status != tc.status || r.code() != tc.code || !strings.HasPrefix(fmt.Sprint(r.Body["error"]), tc.says) {
			t.Errorf("%s: %d %s", tc.what, r.Status, r.Raw)
		}
		if got := e.audited("ban.add", "%s %s %s %v %s")[0]; got != "bob ban.add 192.0.2.1 false "+tc.code {
			t.Errorf("%s: audit %q", tc.what, got)
		}
		e.crowdsec.set(tc.repair)
	}
	if got := e.crowdsec.active(); got != "" {
		t.Errorf("banned: %s", got)
	}

	// No answer to the Ban itself: it may have been made.
	mustDo(t, bob, "GET", bansPath, nil) // signed in again
	e.crowdsec.set(func(f *fakeCrowdSec) { f.silent = "POST /v1/alerts" })
	if r := banAddress(bob, "192.0.2.1", "", ""); r.Status != 503 || !strings.Contains(fmt.Sprint(r.Body["error"]), "192.0.2.1 may be banned or not") {
		t.Errorf("no answer to the Ban: %d %s", r.Status, r.Raw)
	}
}

func TestOnlyAdministratorsBan(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	if r := banAddress(e.signedIn("carol"), "192.0.2.1", "", ""); r.Status != 403 || r.code() != "not_allowed" || e.crowdsec.called("") != 0 {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
	// No step-up.
	owner := e.autheliaClient(testUser)
	mustDo(t, owner, "GET", "/api/auth/session", nil)
	if r := banAddress(owner, "192.0.2.1", "", ""); r.Status != 200 {
		t.Errorf("the Owner: %d %s", r.Status, r.Raw)
	}
	// The origin of a Ban made by hand: CrowdSec shares any other one.
	e.crowdsec.set(func(f *fakeCrowdSec) {
		if d := f.alerts[0].decisions[0]; d.origin != crowdsec.OriginCommandLine || d.scope != "Ip" || time.Until(d.until) > 4*time.Hour {
			t.Errorf("sent to CrowdSec: %+v", d)
		}
	})
}
