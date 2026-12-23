package api

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

func search(c *client, address string) resp {
	return c.do("GET", "/api/crowdsec/bans/search?address="+url.QueryEscape(address), nil)
}

// found writes the answer of a search: the address, then who bans it, through
// what, why and for how many minutes.
func found(t *testing.T, c *client, address string) string {
	t.Helper()
	r := search(c, address)
	if r.Status != 200 {
		t.Fatalf("%s: %d %s", address, r.Status, r.Raw)
	}
	out := fmt.Sprintf("%s %v", r.Body["address"], r.Body["banned"])
	for _, v := range r.Body["bans"].([]any) {
		b := v.(map[string]any)
		until, err := time.Parse(time.RFC3339, b["until"].(string))
		if err != nil {
			t.Fatal(err)
		}
		var why []string
		for _, r := range b["reasons"].([]any) {
			m := r.(map[string]any)
			why = append(why, fmt.Sprintf("%s (%s)", m["reason"], m["source"]))
		}
		out += fmt.Sprintf("; %s: %s range=%v %s %.0fm", b["by"], b["address"], b["is_range"], strings.Join(why, ", "), time.Until(until).Minutes())
	}
	return out
}

func TestTheSearchSaysWhoBansAnAddressAndWhy(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	cs.add(time.Hour, fakeBan{value: "198.51.100.7", reason: "probing", left: time.Hour}, fakeBan{value: "198.51.100.7", reason: "crawl", left: 2 * time.Hour})
	cs.add(0, fakeBan{value: "198.51.100.77/24", reason: "by hand", origin: "cscli", left: 3 * time.Hour})
	cs.add(0, fakeBan{value: "::ffff:203.0.113.0/120", reason: "typed as IPv6", origin: "cscli", left: time.Hour})
	cs.add(0, fakeBan{value: "2001:db8::/32", reason: "six", origin: "cscli", machine: "marineris", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.50", reason: "http:scan", origin: "CAPI", left: 24 * time.Hour}, fakeBan{value: "192.0.2.51", reason: "http:scan", origin: "CAPI", left: time.Hour},
		fakeBan{value: "198.51.100.7", reason: "http:bruteforce", origin: "CAPI", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.52", reason: "firehol", origin: "lists", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.60", reason: "ended", left: -time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.61", reason: "captcha", kind: "captcha", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.62", reason: "trial", simulated: true, left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.63", reason: "slow down", kind: "throttle", origin: "cscli", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.64/30", reason: "custom", kind: "mfa", origin: "lists", left: time.Hour}, fakeBan{value: "192.0.2.65", reason: "firehol", origin: "lists", left: time.Hour})
	cs.add(0, fakeBan{value: "192.0.2.68", reason: "over", kind: "captcha", left: -time.Hour})
	cs.add(0, fakeBan{value: "FR", reason: "country", kind: "captcha", scope: "Country", left: time.Hour})

	const seven = "198.51.100.7 true; server: 198.51.100.7 range=false probing (detection), crawl (detection) 120m" +
		"; server: 198.51.100.0/24 range=true by hand (command_line) 180m; community: 198.51.100.7 range=false http:bruteforce (community) 60m"
	for address, want := range map[string]string{
		"198.51.100.7":          seven,
		" ::ffff:198.51.100.7 ": seven,
		"::ffff:c633:6407":      seven,
		"198.51.100.7/32":       seven,
		"198.51.100.8":          "198.51.100.8 true; server: 198.51.100.0/24 range=true by hand (command_line) 180m",
		"203.0.113.5":           "203.0.113.5 true; server: 203.0.113.0/24 range=true typed as IPv6 (command_line) 60m",
		"2001:DB8:0:0::5":       "2001:db8::5 true; server: 2001:db8::/32 range=true six (marineris) 60m",
		"192.0.2.50":            "192.0.2.50 true; community: 192.0.2.50 range=false http:scan (community) 1440m",
		"192.0.2.52":            "192.0.2.52 true; list: 192.0.2.52 range=false firehol (list) 60m",
		"192.0.2.60":            "192.0.2.60 false",
		"192.0.2.61":            "192.0.2.61 true; other: 192.0.2.61 range=false captcha (detection) 60m",
		"192.0.2.62":            "192.0.2.62 false",
		"192.0.2.63":            "192.0.2.63 true; other: 192.0.2.63 range=false slow down (command_line) 60m",
		"192.0.2.65":            "192.0.2.65 true; list: 192.0.2.65 range=false firehol (list) 60m; other: 192.0.2.64/30 range=true custom (list) 60m",
		"192.0.2.68":            "192.0.2.68 false",
		"192.0.2.1":             "192.0.2.1 false",
		"2001:db9::5":           "2001:db9::5 false",
	} {
		if got := found(t, bob, address); got != want {
			t.Errorf("%q:\ngot  %s\nwant %s", address, got, want)
		}
	}
	// The list of Bans holds Bans only.
	if got := listed(t, bob); strings.Contains(got, "192.0.2.6") {
		t.Errorf("the Bans listed: %s", got)
	}
	// What it finds of this server can be lifted; the rest cannot.
	if r := lift(bob, "198.51.100.7"); r.Status != 200 {
		t.Errorf("lift: %d %s", r.Status, r.Raw)
	}
	if got := found(t, bob, "198.51.100.7"); strings.Contains(got, "probing") || !strings.Contains(got, "server: 198.51.100.0/24") || !strings.Contains(got, "community: 198.51.100.7") {
		t.Errorf("after the lift: %s", got)
	}
	if r := lift(bob, "192.0.2.50"); r.Status != 404 || r.code() != "not_banned" {
		t.Errorf("lifting a Ban of the Community list: %d %s", r.Status, r.Raw)
	}
}

func TestTheSearchRefusesWhatIsNotOneAddress(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for address, says := range map[string]string{
		"": "must be an IP address", "198.51.100": "must be an IP address", "example.com": "must be an IP address",
		"198.51.100.7&origins=CAPI": "must be an IP address", "fe80::1%eth0": "must be an IP address",
		"198.51.100.0/24": "not a range",
	} {
		if r := search(bob, address); r.Status != 400 || r.code() != "invalid" || !strings.Contains(fmt.Sprint(r.Body["error"]), says) {
			t.Errorf("%q: %d %s", address, r.Status, r.Raw)
		}
	}
	if n := e.crowdsec.called(""); n != 0 {
		t.Errorf("CrowdSec was called %d times", n)
	}
}

func TestTheSearchNeverSaysNoWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for _, tc := range []struct {
		what   string
		breaks func(*fakeCrowdSec)
		repair func(*fakeCrowdSec)
		status int
		code   string
	}{
		{"stopped", func(f *fakeCrowdSec) { f.down = true }, func(f *fakeCrowdSec) { f.down = false }, 503, "crowdsec_not_answering"},
		{"slow", func(f *fakeCrowdSec) { f.slow = time.Minute }, func(f *fakeCrowdSec) { f.slow = 0 }, 503, "crowdsec_slow"},
		{"another bouncer key", func(f *fakeCrowdSec) { f.bouncerKey = "other" }, func(f *fakeCrowdSec) { f.bouncerKey = "bouncer-key" }, 502, "crowdsec_refused"},
		{"another password", func(f *fakeCrowdSec) { f.password = "other"; clear(f.tokens) }, func(f *fakeCrowdSec) { f.password = "machine-password" }, 502, "crowdsec_refused"},
	} {
		e.crowdsec.set(tc.breaks)
		if tc.what == "slow" {
			e.crowdsecClient.Timeout = 100 * time.Millisecond
		}
		r := search(bob, "192.0.2.1")
		if r.Status != tc.status || r.code() != tc.code || strings.Contains(string(r.Raw), "banned\":") {
			t.Errorf("%s: %d %s", tc.what, r.Status, r.Raw)
		}
		e.crowdsec.set(tc.repair)
		e.crowdsecClient.Timeout = crowdsec.Timeout
		if strings.Contains(string(r.Raw)+e.log.String(), "bouncer-key") {
			t.Errorf("%s: the bouncer key is shown", tc.what)
		}
	}
	if got := found(t, bob, "192.0.2.1"); got != "192.0.2.1 false" {
		t.Error(got)
	}
}

func TestTheCommunityListIsCountedNotListed(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	count := func() any {
		t.Helper()
		return mustDo(t, bob, "GET", crowdsecStatusPath, nil).Body["community_count"]
	}
	// A failure is not kept, and the rest of the status stands.
	cs.set(func(f *fakeCrowdSec) { f.bouncerKey = "other" })
	if b := mustDo(t, bob, "GET", crowdsecStatusPath, nil).Body; b["community_count"] != nil || b["answering"] != true {
		t.Errorf("with a refused key: %v", b)
	}
	cs.set(func(f *fakeCrowdSec) { f.bouncerKey = "bouncer-key" })
	if got := count(); got != 0.0 {
		t.Errorf("an empty list: %v", got)
	}
	var list []fakeBan
	for i := range 200 {
		list = append(list, fakeBan{value: fmt.Sprintf("192.0.2.%d", i), reason: "http:scan", origin: "CAPI", left: time.Hour})
	}
	cs.add(0, append(list, list[0])...)
	cs.add(0, fakeBan{value: "198.51.100.7", reason: "one", left: time.Hour})
	cs.add(0, fakeBan{value: "198.51.100.8", reason: "firehol", origin: "lists", left: time.Hour})
	reads := cs.called("GET /v1/decisions")
	if got := count(); got != 0.0 || cs.called("GET /v1/decisions") != reads {
		t.Errorf("the count is not kept: %v", got)
	}
	e.crowdsecClient.CountFor = 0
	if got := count(); got != 200.0 {
		t.Errorf("%v addresses counted of 200", got)
	}
	if got := listed(t, bob); strings.Contains(got, "192.0.2.") || !strings.Contains(got, "198.51.100.7") {
		t.Errorf("the Bans listed: %s", got)
	}
	cs.set(func(f *fakeCrowdSec) { f.down = true })
	if got := count(); got != nil {
		t.Errorf("while CrowdSec is stopped: %v", got)
	}
}

func TestOnlyAdministratorsSearch(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	if r := search(e.signedIn("carol"), "192.0.2.1"); r.Status != 403 || r.code() != "not_allowed" || e.crowdsec.called("") != 0 {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
}
