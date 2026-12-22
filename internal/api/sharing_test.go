package api

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

const sharingPath = "/api/crowdsec/sharing"

func share(c *client, on any) resp {
	return c.do("POST", sharingPath, map[string]any{"enabled": on})
}

// sharing is what the status says: "on" or "off", then "applied" or "waiting".
func sharing(t *testing.T, c *client) string {
	t.Helper()
	return sharingIn(mustDo(t, c, "GET", "/api/crowdsec/status", nil))
}

func sharingIn(r resp) string {
	return fmt.Sprintf("%s %s", map[any]string{true: "on", false: "off"}[r.Body["sharing"]], map[any]string{true: "applied", false: "waiting"}[r.Body["sharing_applied"]])
}

// sharingFile is what CrowdSec's container is given; "none" without a file.
func (e *env) sharingFile() string {
	e.t.Helper()
	b, err := os.ReadFile(e.srv.Config.CrowdSecSharingPath())
	if errors.Is(err, os.ErrNotExist) {
		return "none"
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// crowdsecRestarts counts the restarts of CrowdSec's container asked for.
func (e *env) crowdsecRestarts() int {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	n := 0
	for _, a := range e.docker.actions {
		if a == "restart:marineris-crowdsec" {
			n++
		}
	}
	return n
}

func (e *env) setDocker(change func(*fakeDocker)) {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	change(e.docker)
}

func TestSharingIsChosenAndGivenToCrowdSec(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	// Nobody has chosen: CrowdSec keeps what it has, which is on by default.
	if got := sharing(t, bob) + " " + e.sharingFile(); got != "on applied none" {
		t.Errorf("at first: %s", got)
	}
	for i, tc := range []struct {
		on         bool
		want, file string
	}{{false, "off applied", "false\n"}, {true, "on applied", "true\n"}} {
		r := share(bob, tc.on)
		if r.Status != 200 || sharingIn(r) != tc.want || sharing(t, bob) != tc.want {
			t.Errorf("%v: %d %s, then %s", tc.on, r.Status, r.Raw, sharing(t, bob))
		}
		if got := e.sharingFile(); got != tc.file {
			t.Errorf("%v: the file holds %q", tc.on, got)
		}
		if n := e.crowdsecRestarts(); n != i+1 {
			t.Errorf("%v: %d restarts", tc.on, n)
		}
	}
	if st, err := os.Stat(e.srv.Config.CrowdSecSharingPath()); err != nil || st.Mode().Perm() != 0o640 {
		t.Errorf("the file: %v %v", st, err)
	}
	// The same choice again has nothing to apply.
	if r := share(bob, true); r.Status != 200 || e.crowdsecRestarts() != 2 {
		t.Errorf("again: %d %s, %d restarts", r.Status, r.Raw, e.crowdsecRestarts())
	}
	want := "bob crowdsec.sharing on true ,bob crowdsec.sharing on true ,bob crowdsec.sharing off true "
	if got := strings.Join(e.audited("crowdsec.sharing", "%s %s %s %v %s"), ","); got != want {
		t.Errorf("audit: %q", got)
	}
}

// Whatever keeps the choice from reaching CrowdSec, it is saved and shown as
// waiting until CrowdSec's container has started with it.
func TestAChoiceAboutSharingWaitsUntilItIsApplied(t *testing.T) {
	t.Parallel()
	failing := func(f *fakeDocker) { f.actionErr = errors.New("the daemon is busy") }
	works := func(f *fakeDocker) { f.actionErr = nil }
	for name, tc := range map[string]struct {
		breaks, repairs func(*fakeDocker)
		restarts        int // asked for while it is broken
	}{
		"the restart fails": {failing, works, 1},
		"CrowdSec was stopped": {
			func(f *fakeDocker) { failing(f); f.crowdsec.State = "exited" },
			works, 1,
		},
		"an old compose.yml does not give the folder": {
			func(f *fakeDocker) { f.crowdsec.Mounts = nil },
			func(f *fakeDocker) { f.crowdsec.Mounts = []string{"/data/crowdsec:/run/marineris (bind)"} }, 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, bob := crowdsecEnv(t)
			e.setDocker(tc.breaks)
			if r := share(bob, false); r.Status != 200 || sharingIn(r) != "off waiting" || sharing(t, bob) != "off waiting" {
				t.Errorf("%d %s, then %s", r.Status, r.Raw, sharing(t, bob))
			}
			if n := e.crowdsecRestarts(); n != tc.restarts {
				t.Errorf("%d restarts", n)
			}
			if got := e.audited("crowdsec.sharing", "%s %s %s %v %s"); len(got) != 1 || !strings.HasPrefix(got[0], "bob crowdsec.sharing off true waits: ") {
				t.Errorf("audit: %q", got)
			}
			e.setDocker(tc.repairs)
			if got := sharing(t, bob); got != "off waiting" {
				t.Errorf("before a restart: %s", got)
			}
			// Choosing the same again tries again.
			if r := share(bob, false); r.Status != 200 || sharingIn(r) != "off applied" {
				t.Errorf("again: %d %s", r.Status, r.Raw)
			}
		})
	}
}

// A container that starts by itself, after the choice, has taken it.
func TestAChoiceAboutSharingIsTakenAtAnyStart(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.setDocker(func(f *fakeDocker) { f.actionErr = errors.New("the daemon is busy") })
	share(bob, false)
	started := func(state string, at time.Time) {
		e.setDocker(func(f *fakeDocker) { f.crowdsec.State, f.crowdsec.StartedAt = state, at.UTC().Format(time.RFC3339Nano) })
	}
	for _, tc := range []struct {
		state string
		at    time.Time
		want  string
	}{
		{"running", time.Now().Add(-time.Minute), "off waiting"},
		{"exited", time.Now().Add(time.Second), "off waiting"},
		{"running", time.Now().Add(time.Second), "off applied"},
	} {
		started(tc.state, tc.at)
		if got := sharing(t, bob); got != tc.want {
			t.Errorf("%s since %s: %s", tc.state, tc.at, got)
		}
	}
	// Docker cannot be asked: nothing says that it is applied.
	e.docker.inspectErr = errors.New("the daemon does not answer")
	if got := sharing(t, bob); got != "off waiting" {
		t.Errorf("without Docker: %s", got)
	}
}

func TestAChoiceAboutSharingIsKeptWhenTheFileCannotBeWritten(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	dir := e.srv.Config.CrowdSecDir()
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // not a folder
		t.Fatal(err)
	}
	if r := share(bob, false); r.Status != 200 || sharingIn(r) != "off waiting" || e.crowdsecRestarts() != 0 {
		t.Errorf("%d %s, %d restarts", r.Status, r.Raw, e.crowdsecRestarts())
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if r := share(bob, false); r.Status != 200 || sharingIn(r) != "off applied" || e.sharingFile() != "false\n" {
		t.Errorf("again: %d %s, file %q", r.Status, r.Raw, e.sharingFile())
	}
}

func TestWhoMayChooseAboutSharing(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	carol := e.signedIn("carol")
	if r := share(carol, false); r.Status != 403 || r.code() != "not_allowed" {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
	for _, bad := range []any{nil, "false"} {
		if r := share(bob, bad); r.Status != 400 {
			t.Errorf("%v: %d %s", bad, r.Status, r.Raw)
		}
	}
	if got := sharing(t, bob) + " " + e.sharingFile(); got != "on applied none" || e.crowdsecRestarts() != 0 {
		t.Errorf("after refusals: %s, %d restarts", got, e.crowdsecRestarts())
	}
	owner := e.autheliaClient(testUser) // no recent step-up
	mustDo(t, owner, "GET", "/api/auth/session", nil)
	if r := share(owner, false); r.Status != 200 {
		t.Errorf("the Owner, without a step-up: %d %s", r.Status, r.Raw)
	}
}

// The general settings neither show the choice nor change it.
func TestTheSettingsLeaveSharingAlone(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if r := share(bob, false); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	settings := mustDo(t, bob, "GET", "/api/settings", nil).Body
	if _, there := settings["crowdsec_sharing"]; there {
		t.Error("the settings show crowdsec_sharing")
	}
	st, err := e.store.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	st.CrowdSecSharing = nil // read before the choice
	if err := e.srv.putSettings(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if got := sharing(t, bob); got != "off applied" {
		t.Errorf("after the settings are saved: %s", got)
	}
}

// Upgrading from 0.2.5: sharing is on, and CrowdSec is told nothing.
func TestUpgradeFrom025SharesAsBefore(t *testing.T) {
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
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', '{"setup_complete":true,"crowdsec_enabled":true}')`); err != nil {
			t.Fatal(err)
		}
	})
	st, err := e.store.GetSettings(t.Context())
	if err != nil || !st.SharesDetections() || st.CrowdSecSharing != nil {
		t.Errorf("%v %v", st.CrowdSecSharing, err)
	}
	if !e.srv.sharingApplied(t.Context(), st) || e.sharingFile() != "none" {
		t.Errorf("applied: %v, file %q", e.srv.sharingApplied(t.Context(), st), e.sharingFile())
	}
}
