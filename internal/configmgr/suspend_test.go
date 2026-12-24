package configmgr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

func hasHello(cfg []byte) bool { return strings.Contains(string(cfg), "hello.other.org") }

func refusal(what string) error { return &caddy.LoadError{Status: 400, Message: what} }

// A Caddy that refuses the Override, or is merely unavailable around it.
func TestOnlyTheOverridesOwnFailureSuspendsCaddys(t *testing.T) {
	t.Parallel()
	down := errors.New("caddy: admin API unreachable")
	for name, tc := range map[string]struct {
		// load and unhealthy get how many loads there were, this one included.
		load      func(n int, cfg []byte) error
		unhealthy func(n int, running []byte) bool
		reason    string // of the suspension; "" when there is none
		fails     bool   // the change
		merged    bool   // Caddy ends with the Override
	}{
		"refused": {
			load: func(_ int, cfg []byte) error {
				if hasHello(cfg) {
					return refusal("bad hello.other.org")
				}
				return nil
			},
			reason: "bad hello.other.org",
		},
		"unhealthy": {
			unhealthy: func(_ int, running []byte) bool { return hasHello(running) },
			reason:    "accepted, but Caddy was not healthy with it",
		},
		"unreachable": {load: func(int, []byte) error { return down }, fails: true, merged: true},
		"both refused": {
			load:  func(int, []byte) error { return refusal("port in use") },
			fails: true, merged: true,
		},
		"unreachable once the Override was refused": {
			load: func(n int, _ []byte) error {
				if n == 1 {
					return refusal("busy")
				}
				return down
			},
			fails: true, merged: true,
		},
		"refused for a moment": {
			load: func(n int, _ []byte) error {
				if n == 1 {
					return refusal("busy")
				}
				return nil
			},
			merged: true,
		},
		"unhealthy for a moment": {
			unhealthy: func(n int, _ []byte) bool { return n == 1 },
			merged:    true,
		},
		"unreachable when tried again": {
			load: func(n int, _ []byte) error {
				switch n {
				case 1:
					return refusal("busy")
				case 2:
					return nil
				}
				return down
			},
			fails: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, st, c, _ := setup(t)
			m.HealthTimeout = 100 * time.Millisecond
			ctx := context.Background()
			if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); err != nil {
				t.Fatal(err)
			}
			before := len(c.loaded)
			if tc.load != nil {
				c.failLoad = func(cfg []byte) error { return tc.load(len(c.loaded)-before, cfg) }
			}
			if tc.unhealthy != nil {
				c.unhealthy = func(running []byte) bool { return tc.unhealthy(len(c.loaded)-before, running) }
			}
			err := m.ApplyCaddy(ctx, "bob", "a route")
			if (err != nil) != tc.fails || err != nil && strings.Contains(err.Error(), "hello") {
				t.Errorf("change: %v", err)
			}
			got, err := m.SuspendedOverrides(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if reason, suspended := got[Caddy]; suspended != (tc.reason != "") || !strings.Contains(reason, tc.reason) {
				t.Errorf("suspended: %v", got)
			}
			if hasHello(c.running) != tc.merged {
				t.Errorf("Caddy runs with the Override: %v", !tc.merged)
			}
			if tc.reason == "" {
				return
			}
			// Only a success is the last thing the Status dashboard hears of.
			if vs, _ := st.ListConfigVersions(ctx, Caddy, 1); vs[0].Status != store.ConfigApplied || vs[0].Actor != "bob" {
				t.Errorf("last version: %s by %s", vs[0].Status, vs[0].Actor)
			}
			// Fits again: still suspended.
			c.failLoad, c.unhealthy = nil, nil
			if err := m.ApplyCaddy(ctx, "bob", "another route"); err != nil || hasHello(c.running) {
				t.Errorf("reinstated silently (%v)", err)
			}
		})
	}
}

func installed(m *Manager) string {
	b, _ := os.ReadFile(filepath.Join(m.cfg.AutheliaDir(), autheliaConfigFile))
	return string(b)
}

func TestOnlyTheOverridesOwnFailureSuspendsAuthelias(t *testing.T) {
	t.Parallel()
	const text = "totp: {issuer: Olympus}"
	candidate := func(spec docker.RunSpec) string {
		b, _ := os.ReadFile(filepath.Join(strings.TrimSuffix(spec.Binds[0], ":/config:ro"), autheliaConfigFile))
		return string(b)
	}
	for name, tc := range map[string]struct {
		run    func(docker.RunSpec) (int64, string, error)
		health func(m *Manager) error
		ctx    time.Duration
		reason string
		fails  bool
	}{
		"invalid": {
			run: func(s docker.RunSpec) (int64, string, error) {
				if strings.Contains(candidate(s), "Olympus") {
					return 1, "x  - issuer Olympus is odd", nil
				}
				return 0, "", nil
			},
			reason: "issuer Olympus is odd",
		},
		"does not start": {
			health: func(m *Manager) error {
				if strings.Contains(installed(m), "Olympus") {
					return errors.New("connection refused")
				}
				return nil
			},
			reason: "valid, but Authelia did not start with it",
		},
		"Docker is down": {
			run:   func(docker.RunSpec) (int64, string, error) { return 0, "", errors.New("cannot connect to Docker") },
			fails: true,
		},
		"Authelia never answers": {health: func(*Manager) error { return errors.New("connection refused") }, fails: true},
		"out of time": {
			health: func(m *Manager) error {
				if strings.Contains(installed(m), "Olympus") {
					return errors.New("connection refused")
				}
				return nil
			},
			ctx: 50 * time.Millisecond, fails: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, st, _, d := setup(t)
			m.HealthTimeout = 100 * time.Millisecond
			ctx := context.Background()
			if err := m.SaveOverride(ctx, "admin", Authelia, text); err != nil {
				t.Fatal(err)
			}
			if _, err := st.UpdateSettings(ctx, func(s *store.Settings) error { s.AuthSubdomain = "login"; return nil }); err != nil {
				t.Fatal(err)
			}
			d.answer = tc.run
			if tc.health != nil {
				m.AutheliaHealth = func(context.Context) error { return tc.health(m) }
			}
			actx := ctx
			if tc.ctx != 0 {
				var cancel context.CancelFunc
				actx, cancel = context.WithTimeout(ctx, tc.ctx)
				defer cancel()
			}
			err := m.ApplyAuthelia(actx, "bob", "settings changed")
			if (err != nil) != tc.fails || err != nil && strings.Contains(err.Error(), "Olympus") {
				t.Errorf("change: %v", err)
			}
			got, err := m.SuspendedOverrides(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if reason, suspended := got[Authelia]; suspended != (tc.reason != "") || !strings.Contains(reason, tc.reason) {
				t.Errorf("suspended: %v", got)
			}
			if tc.reason == "" {
				return
			}
			if f := installed(m); strings.Contains(f, "Olympus") || !strings.Contains(f, "login.example.com") {
				t.Errorf("configuration.yml:\n%s", f)
			}
			if vs, _ := st.ListConfigVersions(ctx, Authelia, 1); vs[0].Status != store.ConfigApplied {
				t.Errorf("last version: %s", vs[0].Status)
			}
		})
	}
}

// After an upgrade, a stored Override may be refused by stricter rules.
func TestStartupSuspendsAnOverrideTheRulesNowRefuse(t *testing.T) {
	t.Parallel()
	m, st, c, d := setup(t)
	ctx := context.Background()
	sealed, err := m.box.Seal([]byte("totp: {skew: 9}"), overrideCtx(Authelia))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutOverride(ctx, Authelia, sealed, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); err != nil {
		t.Fatal(err)
	}
	down := errors.New("cannot connect to Docker")
	d.answer = func(docker.RunSpec) (int64, string, error) { return 0, "", down }
	if err := m.ApplyAll(ctx, "system", "startup"); err == nil {
		t.Error("applied without Docker")
	}
	if got, _ := m.SuspendedOverrides(ctx); len(got) != 0 {
		t.Errorf("suspended while Docker is down: %v", got)
	}
	d.answer = nil
	if err := m.ApplyAll(ctx, "system", "startup"); err != nil {
		t.Fatal(err)
	}
	got, _ := m.SuspendedOverrides(ctx)
	if len(got) != 1 || got[Authelia] != "totp.skew: must be a number between 0 and 2" || !hasHello(c.running) {
		t.Errorf("suspended: %v", got)
	}
	log, _ := st.ListAudit(ctx, 1)
	if len(log) != 1 || log[0].Actor != "system" || log[0].Action != "override.suspend" || log[0].Target != Authelia || log[0].Details != "after: startup" {
		t.Errorf("audit: %+v", log)
	}
}

// Its text stays with the versions made without it, for a later restore.
func TestVersionsMadeDuringASuspensionKeepItsText(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	ctx := context.Background()
	if err := m.SaveOverride(ctx, "admin", Caddy, helloOverride); err != nil {
		t.Fatal(err)
	}
	c.failLoad = func(cfg []byte) error {
		if hasHello(cfg) {
			return refusal("no")
		}
		return nil
	}
	if err := m.ApplyCaddy(ctx, "admin", "a route"); err != nil {
		t.Fatal(err)
	}
	v, err := st.LastAppliedConfig(ctx, Caddy)
	if err != nil {
		t.Fatal(err)
	}
	in, err := m.versionInputs(v)
	if err != nil || v.Overridden || len(in.Overrides) != 0 || in.Suspended[Caddy] != helloOverride {
		t.Errorf("%v: %+v", err, in)
	}
}

// Saving the Authelia settings is a change like any other for the Override;
// when the save fails, nothing of it is left running.
func TestSavingSettingsSuspendsAnOverrideOrLeavesEverythingAsItWas(t *testing.T) {
	t.Parallel()
	m, st, _, d := setup(t)
	ctx := context.Background()
	if err := m.SaveOverride(ctx, "admin", Authelia, "totp: {issuer: Olympus}"); err != nil {
		t.Fatal(err)
	}
	before := installed(m)
	next := store.DefaultSettings().Authelia
	next.Inactivity = 900
	saved := func() int {
		s, err := st.GetSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.Authelia.Inactivity
	}

	// Refused with the Override, fine without, then Docker goes away.
	runs := 0
	d.answer = func(docker.RunSpec) (int64, string, error) {
		runs++
		switch runs {
		case 1:
			return 1, "x  - odd", nil
		case 3:
			return 0, "", errors.New("cannot connect to Docker")
		}
		return 0, "", nil
	}
	if err := m.SaveAutheliaSettings(ctx, "admin", "settings", next); err == nil {
		t.Error("saved")
	}
	if got, _ := m.SuspendedOverrides(ctx); len(got) != 0 || saved() == 900 || installed(m) != before {
		t.Errorf("suspended %v, inactivity %d, configuration.yml:\n%s", got, saved(), installed(m))
	}

	runs = 0
	d.answer = func(docker.RunSpec) (int64, string, error) {
		runs++
		if runs == 2 {
			return 0, "", nil
		}
		return 1, "x  - odd", nil
	}
	if err := m.SaveAutheliaSettings(ctx, "admin", "settings", next); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.SuspendedOverrides(ctx); len(got) != 1 || saved() != 900 || !strings.Contains(installed(m), "inactivity: 15m") {
		t.Errorf("suspended %v, inactivity %d", got, saved())
	}
}
