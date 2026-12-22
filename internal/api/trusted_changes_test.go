package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func effectOf(c *client, address string) resp {
	return c.do("GET", trustedPath+"/effect?address="+url.QueryEscape(address), nil)
}

func TestWhichBansATrustedAddressWouldLift(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	cs.add(5*time.Hour, fakeBan{value: "198.51.0.0/16", reason: "wide", left: time.Hour})
	cs.add(4*time.Hour, fakeBan{value: "198.51.100.9/24", reason: "range", left: time.Hour})
	cs.add(3*time.Hour, fakeBan{value: "::ffff:198.51.100.7", reason: "one", left: time.Hour}, fakeBan{value: "198.51.100.7", reason: "two", left: time.Hour})
	cs.add(2*time.Hour, fakeBan{value: "198.51.100.8", reason: "neighbour", left: time.Hour})
	cs.add(time.Hour, fakeBan{value: "2001:db8:1::/48", reason: "v6", left: time.Hour})
	cs.add(time.Hour, fakeBan{value: "203.0.113.9", reason: "ended", left: -time.Minute})
	before := cs.active()
	for _, tc := range []struct{ typed, address, lifts string }{
		{" 198.51.100.7 ", "198.51.100.7", "198.51.100.7 198.51.100.0/24+ 198.51.0.0/16+"},
		{"198.51.100.200/24", "198.51.100.0/24", "198.51.100.8 198.51.100.7 198.51.100.0/24 198.51.0.0/16+"},
		{"2001:DB8:1:2::1", "2001:db8:1:2::1", "2001:db8:1::/48+"},
		{"203.0.113.9", "203.0.113.9", ""},
	} {
		r := effectOf(bob, tc.typed)
		if r.Status != 200 {
			t.Errorf("%s: %d %s", tc.typed, r.Status, r.Raw)
			continue
		}
		var got []string
		for _, v := range r.Body["lifts"].([]any) {
			b := v.(map[string]any)
			line := b["address"].(string)
			if b["wider"] == true {
				line += "+"
			}
			got = append(got, line)
		}
		if r.Body["address"] != tc.address || strings.Join(got, " ") != tc.lifts {
			t.Errorf("%s: %s", tc.typed, r.Raw)
		}
	}
	if _, err := os.Stat(e.srv.Config.TrustedAddressesPath()); err == nil {
		t.Error("asking wrote the file")
	}
	if cs.active() != before || len(e.audited("trusted_address.", "%s %s %s %v %s")) != 0 {
		t.Error("asking changed something")
	}
}

// What cannot be trusted is refused as when adding it, and a CrowdSec that
// cannot be asked is an error, never an empty list.
func TestTheEffectOfATrustedAddressIsNeverGuessed(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "192.0.2.0/24", "", nil); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	for address, want := range map[string]string{"": "400 invalid", "198.51.100": "400 invalid", "198.0.0.0/8": "400 invalid", "192.0.2.7/24": "409 already_trusted"} {
		if r := effectOf(bob, address); fmt.Sprintf("%d %s", r.Status, r.code()) != want {
			t.Errorf("%q: %d %s", address, r.Status, r.Raw)
		}
	}
	e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true })
	if r := effectOf(bob, "198.51.100.7"); r.Status != 503 || r.code() != "crowdsec_not_answering" || r.Body["lifts"] != nil {
		t.Errorf("CrowdSec down: %d %s", r.Status, r.Raw)
	}
}

func TestTheCurrentAddressIsProposed(t *testing.T) {
	t.Parallel()
	_, bob := crowdsecEnv(t)
	for from, want := range map[string]string{
		"203.0.113.24":        "203.0.113.24 → 203.0.113.24",
		"2001:db8:1:2:3::4":   "2001:db8:1:2:3::4 → 2001:db8:1:2::/64",
		"::ffff:203.0.113.24": "203.0.113.24 → 203.0.113.24",
		"192.168.1.20":        "192.168.1.20 → ",
		"100.64.0.9":          "100.64.0.9 → ",
		"fd00::7":             "fd00::7 → ",
		"fe80::7":             "fe80::7 → ",
		"127.0.0.1":           "127.0.0.1 → ",
	} {
		bob.header["X-Forwarded-For"] = from
		r := bob.do("GET", trustedPath+"/current", nil)
		if got := fmt.Sprintf("%v → %v", r.Body["address"], r.Body["proposed"]); r.Status != 200 || got != want {
			t.Errorf("%s: %d %s", from, r.Status, got)
		}
	}
}

func TestChangingATrustedAddress(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	inDays := func(n int) string { return now.AddDate(0, 0, n).Format(time.RFC3339) }
	for address, ends := range map[string]any{"192.0.2.1": inDays(30), "192.0.2.2": nil} {
		if r := trust(bob, address, "old", ends); r.Status != 200 {
			t.Fatal(string(r.Raw))
		}
	}
	one, two := trustedID(t, bob, "192.0.2.1"), trustedID(t, bob, "192.0.2.2")
	file := e.trustedFile()
	// Signed in, without a step-up.
	open := e.autheliaClient("bob")
	mustDo(t, open, "GET", "/api/auth/session", nil)
	change := func(c *client, path, note string, ends any) resp {
		return c.do("PUT", path, map[string]any{"note": note, "ends_at": ends})
	}
	for _, tc := range []struct {
		what   string
		c      *client
		path   string
		note   string
		ends   any
		status int
		code   string
		audit  string
	}{
		{"the note", open, one, " home ", inDays(30), 200, "", "update 192.0.2.1 true note"},
		{"an earlier end", open, one, "home", inDays(10), 200, "", "update 192.0.2.1 true until " + inDays(10)},
		{"a first end", open, two, "old", inDays(40), 200, "", "update 192.0.2.2 true until " + inDays(40)},
		{"a later end", open, one, "home", inDays(20), 409, "later_end", "update 192.0.2.1 false later_end"},
		{"no end", open, one, "home", nil, 409, "later_end", "update 192.0.2.1 false later_end"},
		{"a past end", open, one, "home", inDays(-1), 400, "invalid", "update 192.0.2.1 false invalid"},
		{"a bad note", open, one, "a\nb", inDays(10), 400, "invalid", "update 192.0.2.1 false invalid"},
		{"one that is gone", open, trustedPath + "/99", "", nil, 404, "not_found", "update #99 false not_found"},
		{"a later end, without a step-up", open, one + "/extend", "home", inDays(20), 403, "reauth_required", ""},
		{"a later end, with one", bob, one + "/extend", "home", inDays(20), 200, "", "extend 192.0.2.1 true until " + inDays(20)},
		{"no end, with one", bob, two + "/extend", "forever", nil, 200, "", "extend 192.0.2.2 true note, no end"},
		{"a past end, with a step-up", bob, one + "/extend", "home", inDays(-1), 400, "invalid", "extend 192.0.2.1 false invalid"},
	} {
		n := len(e.audited("trusted_address.", "%s %s %s %v %s"))
		r := change(tc.c, tc.path, tc.note, tc.ends)
		if r.Status != tc.status || r.code() != tc.code {
			t.Errorf("%s: %d %s", tc.what, r.Status, r.Raw)
		}
		got := e.audited("trusted_address.", "%s %s %s %v %s")
		if tc.audit == "" && len(got) != n || tc.audit != "" && got[0] != "bob trusted_address."+tc.audit {
			t.Errorf("%s: audited as %q", tc.what, got[0])
		}
	}
	// The address is not among what changes.
	if r := bob.do("PUT", one+"/extend", map[string]any{"address": "192.0.2.9", "note": "", "ends_at": nil}); r.Status != 400 {
		t.Errorf("another address: %d %s", r.Status, r.Raw)
	}
	want := []string{
		`192.0.2.1 range=false "home" ends=` + inDays(20) + ` by=bob applied=false`,
		`192.0.2.2 range=false "forever" ends=<nil> by=bob applied=false`,
	}
	got := strings.Split(trusted(t, bob), "\n")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("after the changes: %q", got)
	}
	if e.trustedFile() != file {
		t.Error("a change of note or end changed the file")
	}
}

func TestAnEndedTrustedAddressCannotBeExtended(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "192.0.2.1", "", time.Now().Add(time.Hour)); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	one := trustedID(t, bob, "192.0.2.1")
	e.store.SetClock(func() time.Time { return time.Now().UTC().Add(2 * time.Hour) })
	defer e.store.SetClock(func() time.Time { return time.Now().UTC() })
	if r := bob.do("PUT", one+"/extend", map[string]any{"note": "", "ends_at": nil}); r.Status != 404 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

func TestAllowlistsMadeWithCscliAreShown(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	outside := func() string {
		t.Helper()
		b, _ := json.Marshal(mustDo(t, bob, "GET", trustedPath, nil).Body["outside"])
		return string(b)
	}
	if got := outside(); got != "[]" {
		t.Errorf("without any: %s", got)
	}
	e.crowdsec.set(func(f *fakeCrowdSec) {
		f.allowlists = []fakeAllowlist{{"marineris", []string{"192.0.2.1"}}, {"office", []string{"198.51.100.77/24", "::ffff:203.0.113.5"}}, {"empty", nil}}
	})
	const want = `[{"address":"198.51.100.0/24","ends_at":null,"is_range":true,"list":"office"},{"address":"203.0.113.5","ends_at":null,"is_range":false,"list":"office"}]`
	if got := outside(); got != want {
		t.Errorf("got %s", got)
	}
	e.crowdsec.set(func(f *fakeCrowdSec) { f.down = true })
	if r := mustDo(t, bob, "GET", trustedPath, nil); r.Body["problem"] != "crowdsec_not_answering" {
		t.Errorf("unknown, and nothing says so: %s", r.Raw)
	}
}

func TestOnlyAdministratorsChangeTrustedAddresses(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	one := trustedID(t, bob, "192.0.2.1")
	carol := e.signedIn("carol")
	body := map[string]any{"note": "", "ends_at": nil}
	for _, r := range []resp{effectOf(carol, "192.0.2.1"), carol.do("GET", trustedPath+"/current", nil), carol.do("PUT", one, body), carol.do("PUT", one+"/extend", body)} {
		if r.Status != 403 || r.code() != "not_allowed" || strings.Contains(string(r.Raw), "192.0.2") {
			t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
		}
	}
}
