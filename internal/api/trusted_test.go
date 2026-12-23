package api

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const trustedPath = "/api/crowdsec/trusted-addresses"

func trust(c *client, address, note string, ends any) resp {
	return c.do("POST", trustedPath, map[string]any{"address": address, "note": note, "ends_at": ends})
}

// trustedFile is what CrowdSec's container is given.
func (e *env) trustedFile() string {
	e.t.Helper()
	b, err := os.ReadFile(e.srv.Config.TrustedAddressesPath())
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// crowdsecAppliesTheFile does what the loop in CrowdSec's container does.
func (e *env) crowdsecAppliesTheFile() {
	e.t.Helper()
	items := strings.Fields(e.trustedFile())
	e.crowdsec.set(func(f *fakeCrowdSec) {
		f.allowlists = slices.DeleteFunc(f.allowlists, func(l fakeAllowlist) bool { return l.name == "marineris" })
		f.allowlists = append(f.allowlists, fakeAllowlist{"marineris", items})
	})
}

// trusted writes the list, one line each, and the problem if any.
func trusted(t *testing.T, c *client) string {
	t.Helper()
	b := mustDo(t, c, "GET", trustedPath, nil).Body
	var lines []string
	for _, v := range b["addresses"].([]any) {
		a := v.(map[string]any)
		lines = append(lines, fmt.Sprintf("%s range=%v %q ends=%v by=%s applied=%v", a["address"], a["is_range"], a["note"], a["ends_at"], a["created_by"], a["applied"]))
	}
	if b["problem"] != "" {
		lines = append(lines, "problem="+b["problem"].(string))
	}
	return strings.Join(lines, "\n")
}

func trustedID(t *testing.T, c *client, address string) string {
	t.Helper()
	for _, v := range mustDo(t, c, "GET", trustedPath, nil).Body["addresses"].([]any) {
		if a := v.(map[string]any); a["address"] == address {
			return fmt.Sprintf("%s/%.0f", trustedPath, a["id"])
		}
	}
	t.Fatalf("%s is not a Trusted address", address)
	return ""
}

func TestTrustedAddressesReachCrowdSecThroughTheFile(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := mustDo(t, bob, "GET", trustedPath, nil); strings.TrimSpace(string(r.Raw)) != `{"addresses":[],"outside":[],"problem":""}` {
		t.Fatalf("without any: %s", r.Raw)
	}
	e.crowdsec.set(func(f *fakeCrowdSec) { f.allowlists = []fakeAllowlist{{"home", []string{"203.0.113.5"}}} })
	end := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	r := trust(bob, " 198.51.100.77/24 ", "  $(reboot) 'my' \"home\"; é ", nil)
	if r.Status != 200 || r.Body["address"] != "198.51.100.0/24" || r.Body["applied"] != false {
		t.Fatalf("add: %d %s", r.Status, r.Raw)
	}
	for _, address := range []string{"::ffff:198.51.100.7", "2001:DB8::/64", "203.0.113.5"} {
		if r := trust(bob, address, "", end); r.Status != 200 {
			t.Fatalf("add %s: %d %s", address, r.Status, r.Raw)
		}
	}
	const file = "203.0.113.5\n2001:db8::/64\n198.51.100.7\n198.51.100.0/24\n"
	if got := e.trustedFile(); got != file {
		t.Fatalf("the file holds %q, want %q", got, file)
	}
	if st, _ := os.Stat(e.srv.Config.TrustedAddressesPath()); st.Mode().Perm() != 0o640 {
		t.Errorf("the file has mode %o: CrowdSec's container reads it through its group", st.Mode().Perm())
	}
	// 203.0.113.5 is in an allowlist made with cscli: that one may go, so it
	// does not count.
	list := func(applied bool) string {
		return fmt.Sprintf(`203.0.113.5 range=false "" ends=%[1]s by=bob applied=%[2]v
2001:db8::/64 range=true "" ends=%[1]s by=bob applied=%[2]v
198.51.100.7 range=false "" ends=%[1]s by=bob applied=%[2]v
198.51.100.0/24 range=true "$(reboot) 'my' \"home\"; é" ends=<nil> by=bob applied=%[2]v`, end, applied)
	}
	if got := trusted(t, bob); got != list(false) {
		t.Errorf("before CrowdSec applies the file:\n%s", got)
	}
	e.crowdsecAppliesTheFile()
	if got := trusted(t, bob); got != list(true) {
		t.Errorf("once applied:\n%s", got)
	}

	// Removing one leaves those that overlap it. No step-up.
	removing := e.autheliaClient("bob")
	mustDo(t, removing, "GET", "/api/auth/session", nil)
	gone := trustedID(t, bob, "198.51.100.0/24")
	if r := removing.do("DELETE", gone, nil); r.Status != 200 {
		t.Errorf("remove: %d %s", r.Status, r.Raw)
	}
	if got := e.trustedFile(); got != "203.0.113.5\n2001:db8::/64\n198.51.100.7\n" {
		t.Errorf("after the removal the file holds %q", got)
	}
	if r := removing.do("DELETE", gone, nil); r.Status != 404 {
		t.Errorf("removed twice: %d %s", r.Status, r.Raw)
	}
	want := []string{
		"bob trusted_address.remove #1 false not_found",
		"bob trusted_address.remove 198.51.100.0/24 true ",
		"bob trusted_address.add 203.0.113.5 true until " + end,
		"bob trusted_address.add 2001:db8::/64 true until " + end,
		"bob trusted_address.add 198.51.100.7 true until " + end,
		"bob trusted_address.add 198.51.100.0/24 true no end",
	}
	if got := e.audited("trusted_address.", "%s %s %s %v %s"); !slices.Equal(got, want) {
		t.Errorf("audit: %q", got)
	}
}

func TestATrustedAddressRefusedSaysWhy(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "198.51.100.0/24", "", nil); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	file := e.trustedFile()
	for _, tc := range []struct {
		address, note string
		ends          any
		status        int
		code, says    string
		audited       string
	}{
		{"", "", nil, 400, "invalid", "address: must be an IP address", ""},
		{"$(reboot)", "", nil, 400, "invalid", "address: must be an IP address", "$(reboot)"},
		{"192.0.2.1\n192.0.2.2", "", nil, 400, "invalid", "address: must be an IP address", `192.0.2.1\n192.0.2.2`},
		{"198.0.0.0/8", "", nil, 400, "invalid", "too wide: at most a /16", "198.0.0.0/8"},
		{"2001::/16", "", nil, 400, "invalid", "too wide: at most a /32", "2001::/16"},
		{"198.51.100.9/24", "again", nil, 409, "already_trusted", "198.51.100.0/24 is already", "198.51.100.0/24"},
		{"192.0.2.1", strings.Repeat("é", 201), nil, 400, "invalid", "note: is limited to 200", "192.0.2.1"},
		{"192.0.2.1", "a\nb", nil, 400, "invalid", "note: must not contain control", "192.0.2.1"},
		{"192.0.2.1", "", time.Now().Add(-time.Minute), 400, "invalid", "ends_at: must be in the future", "192.0.2.1"},
		{"192.0.2.1", "", "9999-12-31T23:59:59-10:00", 400, "invalid", "ends_at: is too far", "192.0.2.1"},
	} {
		r := trust(bob, tc.address, tc.note, tc.ends)
		if r.Status != tc.status || r.code() != tc.code || !strings.Contains(fmt.Sprint(r.Body["error"]), tc.says) {
			t.Errorf("%q: %d %s", tc.address, r.Status, r.Raw)
		}
		if got, want := e.audited("trusted_address.add", "%s %s %s %v %s")[0], fmt.Sprintf("bob trusted_address.add %s false %s", tc.audited, tc.code); got != want {
			t.Errorf("%q audited as %q, want %q", tc.address, got, want)
		}
	}
	if got := e.trustedFile(); got != file {
		t.Errorf("a refusal changed the file: %q", got)
	}
}

func TestThereIsAMostOfTrustedAddresses(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for i := range maxTrusted {
		if err := e.store.AddTrustedAddress(t.Context(), &store.TrustedAddress{Address: fmt.Sprintf("2001:db8::%x", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 409 || r.code() != "too_many" {
		t.Errorf("one more: %d %s", r.Status, r.Raw)
	}
}

func TestATrustedAddressLeavesAtItsEnd(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for address, ends := range map[string]any{"192.0.2.1": nil, "192.0.2.2": time.Now().Add(time.Hour)} {
		if r := trust(bob, address, "", ends); r.Status != 200 {
			t.Fatal(string(r.Raw))
		}
	}
	e.srv.syncTrusted(t.Context())
	if got := e.trustedFile(); !strings.Contains(got, "192.0.2.2\n") {
		t.Fatalf("gone before its end: %q", got)
	}
	e.store.SetClock(func() time.Time { return time.Now().UTC().Add(time.Hour + time.Second) })
	defer e.store.SetClock(func() time.Time { return time.Now().UTC() })
	if got := trusted(t, bob); strings.Contains(got, "192.0.2.2") {
		t.Errorf("listed after its end: %s", got)
	}
	e.srv.syncTrusted(t.Context())
	if got := e.trustedFile(); got != "192.0.2.1\n" {
		t.Errorf("after the end the file holds %q", got)
	}
	if got := e.audited("trusted_address.end", "%s %s %s %v%s"); len(got) != 1 || got[0] != "system trusted_address.end 192.0.2.2 true" {
		t.Errorf("audit: %q", got)
	}
	if r := trust(bob, "192.0.2.2", "", nil); r.Status != 200 {
		t.Errorf("trusted again: %d %s", r.Status, r.Raw)
	}
}

// The file is written again at start-up, and repaired when it is not what it
// should be.
func TestTheFileIsWrittenAtStartUp(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	path := e.srv.Config.TrustedAddressesPath()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop() // it writes the file once, then ends
	e.srv.KeepTrustedAddresses(ctx)
	if got := e.trustedFile(); got != "192.0.2.1\n" {
		t.Errorf("the file holds %q", got)
	}
	if err := os.WriteFile(path, []byte("192.0.2.66\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.srv.syncTrusted(t.Context())
	if got := e.trustedFile(); got != "192.0.2.1\n" {
		t.Errorf("not repaired: %q", got)
	}
}

func TestATrustedAddressWaitsWhileCrowdSecIsDown(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	for _, tc := range []struct {
		address, code  string
		breaks, repair func(*fakeCrowdSec)
	}{
		{"192.0.2.1", "crowdsec_not_answering", func(f *fakeCrowdSec) { f.down = true }, func(f *fakeCrowdSec) { f.down = false }},
		{"192.0.2.2", "crowdsec_refused", func(f *fakeCrowdSec) { f.password = "other"; clear(f.tokens) }, func(f *fakeCrowdSec) { f.password = "machine-password" }},
	} {
		e.crowdsec.set(tc.breaks)
		if r := trust(bob, tc.address, "", nil); r.Status != 200 || r.Body["applied"] != false {
			t.Errorf("%s: %d %s", tc.code, r.Status, r.Raw)
		}
		if got := trusted(t, bob); !strings.Contains(got, tc.address+` range=false "" ends=<nil> by=bob applied=false`) || !strings.HasSuffix(got, "\nproblem="+tc.code) {
			t.Errorf("%s:\n%s", tc.code, got)
		}
		e.crowdsec.set(tc.repair)
		e.crowdsecAppliesTheFile()
		if got := trusted(t, bob); strings.Contains(got, "applied=false") || strings.Contains(got, "problem") {
			t.Errorf("after %s:\n%s", tc.code, got)
		}
	}
}

// A file that cannot be written does not lose the change: it waits.
func TestATrustedAddressIsKeptWhenTheFileCannotBeWritten(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	dir := e.srv.Config.CrowdSecDir()
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // not a folder
		t.Fatal(err)
	}
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if !strings.Contains(e.log.String(), "could not be given to CrowdSec") {
		t.Error("nothing in the log")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	e.srv.syncTrusted(t.Context())
	if got := e.trustedFile(); got != "192.0.2.1\n" {
		t.Errorf("the file holds %q", got)
	}
}

func TestWhoMayTrustAnAddress(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := trust(bob, "192.0.2.1", "", nil); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	one := trustedID(t, bob, "192.0.2.1")
	carol := e.signedIn("carol")
	for _, r := range []resp{carol.do("GET", trustedPath, nil), trust(carol, "192.0.2.3", "", nil), carol.do("DELETE", one, nil)} {
		if r.Status != 403 || r.code() != "not_allowed" || strings.Contains(string(r.Raw), "192.0.2") {
			t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
		}
	}
	if got := e.audited("not_allowed", "%s %s %s %v %s"); len(got) != 3 {
		t.Errorf("audit: %q", got)
	}
	owner := e.autheliaClient(testUser)
	mustDo(t, owner, "GET", "/api/auth/session", nil)
	if r := trust(owner, "192.0.2.3", "", nil); r.Status != 403 || r.code() != "reauth_required" {
		t.Errorf("without a step-up: %d %s", r.Status, r.Raw)
	}
	if got := e.trustedFile(); got != "192.0.2.1\n" {
		t.Errorf("the file holds %q", got)
	}
	if r := trust(e.signedIn(testUser), "192.0.2.3", "", nil); r.Status != 200 {
		t.Errorf("the Owner: %d %s", r.Status, r.Raw)
	}
}

// Upgrading from 0.2.5: no Trusted address, and CrowdSec as it was.
func TestUpgradeFrom025HasNoTrustedAddresses(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		schema, err := os.ReadFile("testdata/schema-0.2.5.sql")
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
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', '{"setup_complete":true,"crowdsec_enabled":false}')`); err != nil {
			t.Fatal(err)
		}
	})
	list, err := e.store.TrustedAddresses(t.Context())
	if err != nil || len(list) != 0 {
		t.Errorf("Trusted addresses: %v %v", list, err)
	}
	if st, err := e.store.GetSettings(t.Context()); err != nil || st.CrowdSecEnabled {
		t.Errorf("CrowdSec was off: %v %v", st.CrowdSecEnabled, err)
	}
	e.srv.syncTrusted(t.Context())
	if got := e.trustedFile(); got != "" {
		t.Errorf("the file holds %q", got)
	}
}
