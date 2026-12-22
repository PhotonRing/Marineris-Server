package configmgr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

func TestOverrideIsStoredOnlyOnceAutheliaRunsWithIt(t *testing.T) {
	t.Parallel()
	m, st, _, d := setup(t)
	ctx := context.Background()
	if err := m.ApplyAuthelia(ctx, "admin", "first"); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		_, text, err := m.Override(ctx, Authelia)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			t.Fatal(err)
		}
		return text
	}

	d.validateCode = 1
	var ae *ApplyError
	if err := m.SaveOverride(ctx, "admin", Authelia, "theme: grey"); !errors.As(err, &ae) || ae.Stage != "validate" ||
		strings.Contains(err.Error(), "validation output") || !strings.Contains(ae.Detail(), "validation output") {
		t.Fatalf("refused: %v", err)
	}
	d.validateCode = 0
	healthy := m.AutheliaHealth
	m.AutheliaHealth = func(context.Context) error { return errors.New("never answers") }
	if err := m.SaveOverride(ctx, "admin", Authelia, "theme: grey"); !errors.As(err, &ae) || ae.RolledBack ||
		!strings.Contains(ae.Detail(), "could not be restored") {
		t.Fatalf("not healthy, before nor after: %v", err)
	}
	m.AutheliaHealth = healthy
	if got := stored(); got != "" {
		t.Fatalf("stored: %q", got)
	}

	if err := m.SaveOverride(ctx, "admin", Authelia, "theme: grey"); err != nil || stored() != "theme: grey" {
		t.Fatalf("saved: %v, %q", err, stored())
	}
	v, err := st.LastAppliedConfig(ctx, Authelia)
	if err != nil {
		t.Fatal(err)
	}
	for with, theme := range map[bool]string{true: "theme: grey", false: "theme: dark"} {
		if b, err := m.Readable(v, with); err != nil || !strings.Contains(string(b), theme) {
			t.Errorf("Readable(%v): %v\n%s", with, err, b)
		}
	}
	if err := m.DeleteOverride(ctx, "admin", Authelia); err != nil || stored() != "" {
		t.Errorf("deleted: %v, %q", err, stored())
	}
	if err := m.DeleteOverride(ctx, "admin", Authelia); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted again: %v", err)
	}
}

func TestPreviewComparesAndStoresNothing(t *testing.T) {
	t.Parallel()
	m, st, _, d := setup(t)
	ctx := context.Background()
	light, bad := "theme: light", "regulation: {max_retries: 0}"
	p, err := m.Preview(ctx, Authelia, Candidate{Override: &light})
	if err != nil || !p.Valid || !strings.Contains(p.Diff, "\n-theme: dark\n+theme: light\n") {
		t.Fatalf("Override: %v %+v", err, p)
	}
	settings := store.DefaultSettings().Authelia
	settings.Inactivity = 900
	if p, err = m.Preview(ctx, Authelia, Candidate{Settings: &settings}); err != nil || !strings.Contains(p.Diff, "+    inactivity: 15m") {
		t.Errorf("settings: %v %+v", err, p)
	}
	if p, err = m.Preview(ctx, Authelia, Candidate{Override: &bad}); err != nil || p.Valid || len(p.Errors) != 1 {
		t.Errorf("refused key: %v %+v", err, p)
	}
	d.validateCode = 1
	if p, err = m.Preview(ctx, Authelia, Candidate{Override: &light}); err != nil || p.Valid || !strings.Contains(p.Errors[0], "validation output") {
		t.Errorf("refused by Authelia: %v %+v", err, p)
	}
	if vs, _ := st.ListConfigVersions(ctx, Authelia, 10); len(vs) != 0 || d.restarts != 0 {
		t.Errorf("%d versions, %d restarts", len(vs), d.restarts)
	}
}

const helloOverride = `[{"action": "add_route", "anchor": "server:edge", "payload":
	{"match": [{"host": ["hello.other.org"]}], "handle": [{"handler": "static_response", "body": "hello"}]}}]`

func TestCaddyOverrideIsStoredOnlyOnceCaddyRunsWithIt(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	ctx := context.Background()
	if err := m.ApplyCaddy(ctx, "admin", "first"); err != nil {
		t.Fatal(err)
	}
	generated := string(c.running)
	stored := func() string {
		_, text, err := m.Override(ctx, Caddy)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			t.Fatal(err)
		}
		return text
	}
	history := func() *store.ConfigVersion {
		vs, err := st.ListConfigVersions(ctx, Caddy, 1)
		if err != nil {
			t.Fatal(err)
		}
		return vs[0]
	}

	// Refused by Caddy, which quotes a credential.
	c.failLoad = func([]byte) error {
		return &caddy.LoadError{Status: 400, Message: "hello.other.org super-secret-value"}
	}
	var ae *ApplyError
	err := m.SaveOverride(ctx, "admin", Caddy, helloOverride)
	if !errors.As(err, &ae) || strings.Contains(err.Error(), "hello") || !strings.Contains(ae.Detail(), "hello.other.org") ||
		strings.Contains(ae.Detail(), "super-secret-value") || strings.Contains(history().Error, "super-secret-value") {
		t.Fatalf("refused: %v / %s", err, ae.Detail())
	}
	c.failLoad = nil

	// Loaded, not healthy: the previous configuration runs again.
	c.unhealthy = func(running []byte) bool { return strings.Contains(string(running), "hello.other.org") }
	if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); !errors.As(err, &ae) || !ae.RolledBack || !ae.Overridden {
		t.Fatalf("not healthy: %v", err)
	}
	if stored() != "" || string(c.running) != generated {
		t.Fatalf("stored %q, running\n%s", stored(), c.running)
	}
	c.unhealthy = nil

	if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); err != nil || stored() != helloOverride {
		t.Fatalf("saved: %v, %q", err, stored())
	}
	for with, want := range map[bool]bool{true: true, false: false} {
		b, err := m.Readable(history(), with)
		if err != nil || strings.Contains(string(b), "hello.other.org") != want {
			t.Errorf("Readable(%v): %v\n%s", with, err, b)
		}
	}

	// Kept by the next change, and gone once deleted.
	if err := m.ApplyCaddy(ctx, "admin", "a route"); err != nil || !strings.Contains(string(c.running), "hello.other.org") {
		t.Errorf("not kept: %v", err)
	}
	if err := m.DeleteOverride(ctx, "admin", Caddy); err != nil || stored() != "" || string(c.running) != generated {
		t.Errorf("deleted: %v, %q", err, stored())
	}
}

func TestCaddyRunsWhatIsStoredWhenAnOverrideCannotBe(t *testing.T) {
	t.Parallel()
	m, _, c, _ := setup(t)
	ctx := context.Background()
	if err := m.ApplyCaddy(ctx, "admin", "first"); err != nil {
		t.Fatal(err)
	}
	generated := string(c.running)
	from, err := m.storedInputs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from.set(Caddy, helloOverride)
	full := errors.New("disk full")
	if err := m.saveCaddyLocked(ctx, "admin", "save", from, func() error {
		if !strings.Contains(string(c.running), "hello.other.org") {
			t.Error("stored before Caddy runs with it")
		}
		return full
	}); !errors.Is(err, full) {
		t.Fatal(err)
	}
	if string(c.running) != generated {
		t.Error("Caddy still runs the Override")
	}
}

func TestAFailedReturnToAnOverrideDoesNotQuoteIt(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	ctx := context.Background()
	if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); err != nil {
		t.Fatal(err)
	}
	c.unhealthy = func([]byte) bool { return true }
	c.failLoad = func(cfg []byte) error {
		if strings.Contains(string(cfg), "hello.other.org") {
			return &caddy.LoadError{Status: 400, Message: "bad hello.other.org"}
		}
		return nil
	}
	err := m.DeleteOverride(ctx, "admin", Caddy)
	if err == nil || strings.Contains(err.Error(), "hello") || !strings.Contains(err.Error(), "could not be restored") {
		t.Errorf("error: %v", err)
	}
	vs, err := st.ListConfigVersions(ctx, Caddy, 1)
	if err != nil {
		t.Fatal(err)
	}
	if vs[0].Overridden || strings.Contains(vs[0].Error, "hello") {
		t.Errorf("history: %+v", vs[0])
	}
}

func TestCaddyPreviewAsksCaddyNothingAndHidesCredentials(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	ctx := context.Background()
	// Next to the DNS credentials in the generated file.
	tls := `[{"action": "merge", "anchor": "app:tls", "payload": {"automation": {"policies": [{"subjects": ["nas.lan"], "issuers": [{"module": "internal"}]}]}}}]`
	for _, text := range []string{helloOverride, tls} {
		p, err := m.Preview(ctx, Caddy, Candidate{Override: &text})
		if err != nil || !p.Valid || !strings.Contains(p.Diff, "\n+") {
			t.Fatalf("%v %+v", err, p)
		}
		if strings.Contains(p.Diff, "super-secret-value") || strings.Contains(p.Diff, "consumer-secret") {
			t.Errorf("credentials in the diff:\n%s", p.Diff)
		}
	}
	bad := `[{"action": "merge", "anchor": "admin", "payload": {}}]`
	if p, err := m.Preview(ctx, Caddy, Candidate{Override: &bad}); err != nil || p.Valid || len(p.Errors) != 1 || !strings.Contains(p.Errors[0], "operation 1 (merge on admin)") {
		t.Errorf("refused: %v %+v", err, p)
	}
	if vs, _ := st.ListConfigVersions(ctx, Caddy, 10); len(vs) != 0 || len(c.loaded) != 0 {
		t.Errorf("%d versions, %d loads", len(vs), len(c.loaded))
	}
}

func TestAFailedReturnToAnAutheliaOverrideDoesNotQuoteIt(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	ctx := context.Background()
	if err := m.SaveOverride(ctx, "admin", Authelia, "totp: {issuer: Olympus}"); err != nil {
		t.Fatal(err)
	}
	m.AutheliaHealth = func(context.Context) error {
		cfg, err := os.ReadFile(filepath.Join(m.cfg.AutheliaDir(), autheliaConfigFile))
		if err == nil && strings.Contains(string(cfg), "Olympus") {
			return errors.New("bad issuer Olympus")
		}
		return errors.New("not answering")
	}
	err := m.DeleteOverride(ctx, "admin", Authelia)
	if err == nil || strings.Contains(err.Error(), "Olympus") || !strings.Contains(err.Error(), "could not be restored") {
		t.Errorf("error: %v", err)
	}
	vs, err := st.ListConfigVersions(ctx, Authelia, 1)
	if err != nil {
		t.Fatal(err)
	}
	if vs[0].Overridden || strings.Contains(vs[0].Error, "Olympus") {
		t.Errorf("history: %+v", vs[0])
	}
}
