package configmgr

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/email"
	"github.com/photonring/marineris-server/internal/store"
)

// killed runs apply in a process that ends when it calls die: nothing after
// that point happens. It returns the manager of the next start.
func killed(t *testing.T, m *Manager, apply func(m *Manager)) *Manager {
	t.Helper()
	done := make(chan bool)
	go func() {
		returned := false
		defer func() { done <- returned }()
		apply(m)
		returned = true
	}()
	if <-done {
		t.Fatal("the apply was not interrupted")
	}
	next := New(m.cfg, m.store, m.box, m.caddy, m.docker, slog.New(slog.NewTextHandler(io.Discard, nil)))
	next.HealthTimeout = 100 * time.Millisecond
	next.UsersGap = 0
	next.AutheliaHealth = func(context.Context) error { return nil }
	return next
}

func die() { runtime.Goexit() }

func changePortal(t *testing.T, st *store.Store, sub string) {
	t.Helper()
	if _, err := st.UpdateSettings(context.Background(), func(s *store.Settings) error { s.AuthSubdomain = sub; return nil }); err != nil {
		t.Fatal(err)
	}
}

// Marineris stops while Authelia starts with new files: the next start must
// find out whether Authelia runs with them, and go back if it does not.
func TestAnInterruptedApplyIsFinishedAtTheNextStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, interrupt := range map[string]func(m *Manager, d *fakeDocker){
		"before the restart": func(_ *Manager, d *fakeDocker) { d.onRestart = die },
		"during the health check": func(m *Manager, _ *fakeDocker) {
			m.AutheliaHealth = func(context.Context) error { die(); return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, st, _, d := setup(t)
			if err := m.ApplyAuthelia(ctx, "admin", "first"); err != nil {
				t.Fatal(err)
			}
			good := installed(m)
			changePortal(t, st, "login")
			interrupt(m, d)
			m = killed(t, m, func(m *Manager) { _ = m.ApplyAuthelia(ctx, "admin", "portal") })
			d.onRestart = nil
			if installed(m) == good {
				t.Fatal("precondition: the new file is installed")
			}

			// Authelia does not start with the new file.
			m.AutheliaHealth = func(context.Context) error {
				if strings.Contains(installed(m), "login.example.com") {
					return errors.New("connection refused")
				}
				return nil
			}
			var ae *ApplyError
			if err := m.ApplyAll(ctx, "system", "startup"); !errors.As(err, &ae) || !ae.RolledBack {
				t.Errorf("startup: %v", err)
			}
			if installed(m) != good {
				t.Errorf("Authelia is left with\n%s", installed(m))
			}

			// Then it does.
			m.AutheliaHealth = func(context.Context) error { return nil }
			if err := m.ApplyAll(ctx, "system", "startup"); err != nil {
				t.Fatal(err)
			}
			if v, err := st.LastAppliedConfig(ctx, Authelia); err != nil || v.Reason != "startup" || !strings.Contains(installed(m), "login.example.com") {
				t.Errorf("not applied and recorded: %v %+v", err, v)
			}
			restarts := d.restarts
			if err := m.ApplyAll(ctx, "system", "startup"); err != nil || d.restarts != restarts {
				t.Errorf("restarted again for nothing: %v", err)
			}
		})
	}
}

// The Override is what Authelia does not start with.
func TestAnInterruptedApplyStillSuspendsAnOverride(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	ctx := context.Background()
	if err := m.SaveOverride(ctx, "admin", Authelia, "totp: {issuer: Olympus}"); err != nil {
		t.Fatal(err)
	}
	changePortal(t, st, "login")
	m.AutheliaHealth = func(context.Context) error { die(); return nil }
	m = killed(t, m, func(m *Manager) { _ = m.ApplyAuthelia(ctx, "admin", "portal") })

	m.AutheliaHealth = func(context.Context) error { return errors.New("connection refused") }
	if err := m.ApplyAll(ctx, "system", "startup"); err == nil {
		t.Error("applied while Authelia is down")
	}
	if got, _ := m.SuspendedOverrides(ctx); len(got) != 0 {
		t.Errorf("suspended by an outage: %v", got)
	}
	m.AutheliaHealth = func(context.Context) error {
		if strings.Contains(installed(m), "Olympus") {
			return errors.New("connection refused")
		}
		return nil
	}
	if err := m.ApplyAll(ctx, "system", "startup"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.SuspendedOverrides(ctx); len(got) != 1 || !strings.Contains(installed(m), "login.example.com") {
		t.Errorf("suspended %v, Authelia has\n%s", got, installed(m))
	}
}

// The caller running out of time does not leave Authelia down.
func TestAnApplyOutOfTimeGoesBack(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	if err := m.ApplyAuthelia(context.Background(), "admin", "first"); err != nil {
		t.Fatal(err)
	}
	good := installed(m)
	changePortal(t, st, "login")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.AutheliaHealth = func(context.Context) error {
		if strings.Contains(installed(m), "login.example.com") {
			cancel()
			return errors.New("connection refused")
		}
		return nil
	}
	var ae *ApplyError
	if err := m.ApplyAuthelia(ctx, "admin", "portal"); !errors.As(err, &ae) || !ae.RolledBack || installed(m) != good {
		t.Errorf("%v; Authelia has\n%s", err, installed(m))
	}
	if vs, _ := st.ListConfigVersions(context.Background(), Authelia, 1); vs[0].Status != store.ConfigRolledBack {
		t.Errorf("recorded as %s", vs[0].Status)
	}
}

func TestACaddyApplyOutOfTimeGoesBack(t *testing.T) {
	t.Parallel()
	m, st, c, _ := setup(t)
	if err := m.ApplyCaddy(context.Background(), "admin", "first"); err != nil {
		t.Fatal(err)
	}
	good := string(c.running)
	changePortal(t, st, "login")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.unhealthy = func([]byte) bool { cancel(); return true }
	if err := m.ApplyCaddy(ctx, "admin", "portal"); err == nil || string(c.running) != good {
		t.Errorf("%v; Caddy runs\n%s", err, c.running)
	}
}

// Only the SMTP password had changed: the configuration files are the same.
func TestAnInterruptedPasswordChangeIsFinished(t *testing.T) {
	t.Parallel()
	m, st, _, d := setup(t)
	ctx := context.Background()
	account := func(password string) *store.ServerEmail {
		sealed, err := email.SealPassword(m.box, password)
		if err != nil {
			t.Fatal(err)
		}
		return &store.ServerEmail{Host: "smtp.example.com", Port: 465, Security: store.EmailTLS, Username: "u", Password: sealed, Sender: "a@example.com"}
	}
	if err := m.SaveServerEmail(ctx, "admin", "e-mail", account("first")); err != nil {
		t.Fatal(err)
	}
	m.AutheliaHealth = func(context.Context) error { die(); return nil }
	m = killed(t, m, func(m *Manager) { _ = m.SaveServerEmail(ctx, "admin", "e-mail", account("second")) })
	restarts := d.restarts
	if err := m.ApplyAll(ctx, "system", "startup"); err != nil {
		t.Fatal(err)
	}
	// Never stored, so gone; and Authelia has read the file again.
	if got := must(os.ReadFile(m.smtpPasswordPath())); string(got) != "first" || d.restarts != restarts+1 {
		t.Errorf("password %q, %d restarts", got, d.restarts-restarts)
	}
	if s, _ := st.GetSettings(ctx); s.Email == nil {
		t.Error("the Server e-mail is gone")
	}
}

// Marineris stops while Authelia starts with the first OIDC client: it was
// never stored, so the next start takes it and the signing key away.
func TestAnInterruptedOIDCClientLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	ctx := context.Background()
	if err := m.ApplyAuthelia(ctx, "admin", "first"); err != nil {
		t.Fatal(err)
	}
	good := installed(m)
	_, hash, err := authelia.NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	client := &store.OIDCClient{ClientID: "cloud", Name: "Cloud", SecretHash: hash,
		OIDCClientOptions: store.OIDCClientOptions{PKCE: true, SecretMethod: authelia.SecretMethods[0]},
		Callbacks:         []string{"https://cloud.example.com/cb"}, Enabled: true}
	m.AutheliaHealth = func(context.Context) error { die(); return nil }
	m = killed(t, m, func(m *Manager) {
		_ = m.ChangeOIDCClients(ctx, "admin", "client", func([]*store.OIDCClient) ([]*store.OIDCClient, error) {
			return []*store.OIDCClient{client}, nil
		}, func(ctx context.Context) error { return st.CreateOIDCClient(ctx, client) })
	})
	if !strings.Contains(installed(m), "cloud.example.com") || len(must(os.ReadFile(m.oidcFilePath()))) == 0 {
		t.Fatal("precondition: the client's files are installed")
	}
	if err := m.ApplyAll(ctx, "system", "startup"); err != nil {
		t.Fatal(err)
	}
	if all, err := st.ListOIDCClients(ctx); err != nil || len(all) != 0 {
		t.Errorf("clients %v %v", all, err)
	}
	if installed(m) != good || len(must(os.ReadFile(m.oidcFilePath()))) != 0 {
		t.Errorf("Authelia is left with\n%s", installed(m))
	}
}

// The first start after an upgrade from 0.2.2, which kept no trace of
// unfinished applies, with a history that may be missing.
func TestAnUpgradeDoesNotRestartAutheliaForNothing(t *testing.T) {
	t.Parallel()
	m, _, _, d := setup(t)
	ctx := context.Background()
	in, err := m.AutheliaInput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, users, err := renderAuthelia(in, &Inputs{})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(m.EnsureAutheliaFiles(ctx), m.writeAutheliaUsers(ctx, users), writePublic(m.cfg.AutheliaDir()+"/"+autheliaConfigFile, cfg)); err != nil {
		t.Fatal(err)
	}
	d.answer = func(docker.RunSpec) (int64, string, error) { return 1, "", errors.New("not needed") }
	if err := m.ApplyAll(ctx, "system", "startup"); err != nil || d.restarts != 0 {
		t.Errorf("%v, %d restarts", err, d.restarts)
	}
}

func must(b []byte, _ error) []byte { return b }
