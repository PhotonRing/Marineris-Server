package configmgr

import (
	"context"
	"testing"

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
