package configmgr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// Settings that are not inputs stay as they are.
func TestRestoreKeepsTheOtherSettings(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	ctx := context.Background()
	if err := m.ApplyCaddy(ctx, "admin", "v1"); err != nil {
		t.Fatal(err)
	}
	v1, err := st.LastAppliedConfig(ctx, Caddy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateSettings(ctx, func(s *store.Settings) error { s.ACMEStaging = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyCaddy(ctx, "admin", "v2"); err != nil {
		t.Fatal(err)
	}
	present := string(c.running)
	if _, err := m.Restore(ctx, "admin", v1.ID); err != nil || string(c.running) != present {
		t.Errorf("%v\n%s", err, c.running)
	}
}

// Whatever loads a stored version, Caddy reaches Marineris by its present name.
func TestAStoredVersionReachesMarinerisByItsPresentName(t *testing.T) {
	t.Parallel()
	const former, present = `"dial": "marineris:8080"`, `"dial": "marineris-ui:8080"`
	for name, load := range map[string]func(m *Manager, c *fakeCaddy, id int64) error{
		"restored": func(m *Manager, _ *fakeCaddy, id int64) error {
			_, err := m.Restore(context.Background(), "admin", id)
			return err
		},
		"put back after a failure": func(m *Manager, c *fakeCaddy, _ int64) error {
			m.HealthTimeout = 10 * time.Millisecond
			loads := len(c.loaded)
			c.unhealthy = func([]byte) bool { return len(c.loaded) == loads+1 }
			if err := m.ApplyCaddy(context.Background(), "system", "startup"); err == nil {
				return errors.New("the change did not fail")
			}
			return nil
		},
	} {
		for _, host := range []string{"marineris-ui", "marineris"} {
			m, st, c, _ := setup(t)
			ctx := context.Background()
			cfg, err := m.RenderCaddy(ctx, false)
			if err != nil || !strings.Contains(string(cfg), former) {
				t.Fatalf("%v: %s", err, cfg)
			}
			// As a version without inputs.
			if err := m.recordApplied(ctx, attempt{component: Caddy, actor: "admin", reason: "old", content: cfg}); err != nil {
				t.Fatal(err)
			}
			v, err := st.LastAppliedConfig(ctx, Caddy)
			if err != nil {
				t.Fatal(err)
			}
			m.cfg.EdgeHost = host
			if err := load(m, c, v.ID); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			want, other := present, former
			if host == "marineris" {
				want, other = former, present
			}
			if got := string(c.running); !strings.Contains(got, want) || strings.Contains(got, other) {
				t.Errorf("%s as %s: %s", name, host, got)
			}
		}
	}
}
