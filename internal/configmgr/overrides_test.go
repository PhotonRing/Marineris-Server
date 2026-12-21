package configmgr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

func TestOverrideIsStoredOnlyOnceAutheliaRunsWithIt(t *testing.T) {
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
	if err := m.SaveOverride(ctx, "admin", Caddy, "[]"); !errors.Is(err, ErrNoOverride) {
		t.Errorf("Caddy: %v", err)
	}
}

func TestPreviewComparesAndStoresNothing(t *testing.T) {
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
	if _, err = m.Preview(ctx, Caddy, Candidate{Override: &light}); !errors.Is(err, ErrNoOverride) {
		t.Errorf("Caddy: %v", err)
	}
	if vs, _ := st.ListConfigVersions(ctx, Authelia, 10); len(vs) != 0 || d.restarts != 0 {
		t.Errorf("%d versions, %d restarts", len(vs), d.restarts)
	}
}
