// Package configmgr renders and applies the configuration of every managed
// component with the same safety cycle:
//
//	render → validate → snapshot → apply → health-check → (auto-rollback)
//
// Every attempt is recorded in the config history, sealed because generated
// configurations contain credentials.
package configmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/config"
	"github.com/photonring/marineris-server/internal/dnsprofiles"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/email"
	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/store"
)

// Components.
const (
	Caddy    = "caddy"
	Authelia = "authelia"
)

// HistoryKeep is the number of versions kept per component.
const HistoryKeep = 50

// CaddyAPI is the subset of the Caddy client used here.
type CaddyAPI interface {
	Load(ctx context.Context, cfg []byte) error
	Healthy(ctx context.Context) error
}

// DockerAPI is the subset of the Docker client used here.
type DockerAPI interface {
	Run(ctx context.Context, spec docker.RunSpec) (int64, string, error)
	Action(ctx context.Context, ref, action string) error
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	// The place of a container on the apps network (aliases.go).
	AppsEndpoint(ctx context.Context, ref string) (docker.AppsEndpoint, error)
	LeaveApps(ctx context.Context, ref string) error
	JoinApps(ctx context.Context, ref string, at docker.AppsEndpoint) error
}

// Manager applies configurations.
type Manager struct {
	cfg    *config.Config
	store  *store.Store
	box    *secrets.Box
	caddy  CaddyAPI
	docker DockerAPI
	log    *slog.Logger

	// AutheliaHealth is polled after an Authelia restart.
	AutheliaHealth func(ctx context.Context) error
	// HealthTimeout bounds post-apply health checks.
	HealthTimeout time.Duration
	// UsersGap is the least time between two writes of the users file.
	UsersGap time.Duration
	// JoinGap is the wait before Caddy tries again to rejoin the apps network.
	JoinGap time.Duration

	mu sync.Mutex
	// usersWrittenAt is when the users file was last written (under mu).
	usersWrittenAt time.Time
	// aliases is what PortalAliases returns.
	aliases atomic.Pointer[AliasesCheck]
	// lostAccessProblem is why the last pass of endLostAccessLocked failed
	// (under mu).
	lostAccessProblem string
}

// autheliaUsersGap is the UsersGap of a real server: it spaces writes of the users file. Authelia 4.39 reloads it
// on change but ignores, for good, a change within half a second of its last
// reload (FileUserProvider.Reload): a User disabled right after being
// re-enabled would keep signing in with their old password.
const autheliaUsersGap = time.Second

// writeAutheliaUsers installs the users file, waiting first so that Authelia
// reloads it. The caller holds m.mu.
func (m *Manager) writeAutheliaUsers(ctx context.Context, users []byte) error {
	if wait := m.UsersGap - time.Since(m.usersWrittenAt); !m.usersWrittenAt.IsZero() && wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	if err := writePublic(filepath.Join(m.cfg.AutheliaDir(), autheliaUsersFile), users); err != nil {
		return err
	}
	m.usersWrittenAt = time.Now()
	return nil
}

// New returns a manager.
func New(cfg *config.Config, st *store.Store, box *secrets.Box, cd CaddyAPI, dk DockerAPI, log *slog.Logger) *Manager {
	m := &Manager{cfg: cfg, store: st, box: box, caddy: cd, docker: dk, log: log, HealthTimeout: 60 * time.Second, UsersGap: autheliaUsersGap, JoinGap: time.Second}
	m.AutheliaHealth = m.autheliaHealth
	return m
}

// ApplyError is returned when a configuration could not be applied. The
// previous configuration is still (or again) running.
type ApplyError struct {
	Component  string
	Stage      string // render, validate, apply, health
	Err        error
	RolledBack bool
	// Overridden: the configuration included an Override, which Err may
	// quote.
	Overridden bool
}

// Error is safe to log and to show to any Administrator: it leaves out what
// may quote an Override. Detail has it.
func (e *ApplyError) Error() string {
	if e.Overridden {
		return e.text("the configuration includes an Override, so only the Owner and Proxy & SSO Administrators see why, on the Proxy & SSO page")
	}
	return e.Detail()
}

// Detail is the whole error, for the Owner and Proxy & SSO Administrators.
func (e *ApplyError) Detail() string { return e.text(e.Err.Error()) }

func (e *ApplyError) text(why string) string {
	s := fmt.Sprintf("%s: %s failed: %s", e.Component, e.Stage, why)
	if e.RolledBack {
		s += " (previous configuration restored)"
	}
	return s
}

func (e *ApplyError) Unwrap() error { return e.Err }

func sealCtx(component string) string { return "config-history:" + component }

// attempt is one apply of a component's configuration.
type attempt struct {
	component, actor, reason string
	content                  []byte
	from                     Inputs
	mode                     applyMode
}

func (a attempt) overridden() bool { return a.from.Overrides[a.component] != "" }

// recordApplied records the version its component now runs. When that fails,
// the error is an unrecordedError.
func (m *Manager) recordApplied(ctx context.Context, a attempt) error {
	if err := m.record(ctx, a, store.ConfigApplied, ""); err != nil {
		return &unrecordedError{a.component, err}
	}
	return nil
}

// recordFailure records a version that is not running, and why.
func (m *Manager) recordFailure(ctx context.Context, a attempt, status string, why error) {
	if !a.mode.retrying {
		_ = m.record(ctx, a, status, why.Error())
	}
}

func (m *Manager) record(ctx context.Context, a attempt, status, errMsg string) error {
	// What happened is recorded even when the caller has run out of time.
	ctx = context.WithoutCancel(ctx)
	sealed, err := m.box.Seal(a.content, sealCtx(a.component))
	if err != nil {
		return err
	}
	inputs, err := m.sealInputs(a.component, a.from)
	if err != nil {
		return err
	}
	v := &store.ConfigVersion{Component: a.component, Actor: a.actor, Reason: a.reason, Content: sealed, Status: status, Error: errMsg,
		Inputs: inputs, Overridden: a.overridden()}
	if err := m.store.AddConfigVersion(ctx, v); err != nil {
		return err
	}
	_ = m.store.PruneConfigHistory(ctx, a.component, HistoryKeep)
	return nil
}

// unrecordedError: a component runs a new configuration, which could not be
// recorded as a version.
type unrecordedError struct {
	component string
	err       error
}

func (e *unrecordedError) Error() string {
	return e.component + ": applied, but not recorded: " + e.err.Error()
}
func (e *unrecordedError) Unwrap() error { return e.err }

// Content returns the decrypted content of a history version.
func (m *Manager) Content(v *store.ConfigVersion) ([]byte, error) {
	return m.box.Open(v.Content, sealCtx(v.Component))
}

// BouncerKey reads the CrowdSec bouncer key; empty when not provisioned.
func (m *Manager) BouncerKey() string {
	b, err := secrets.ReadGroupSecretFile(m.cfg.BouncerKeyPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// caddyEnv is where Caddy finds the rest of the stack.
func (m *Manager) caddyEnv() caddy.Env {
	return caddy.Env{
		AdminListen:       caddyListen(m.cfg.CaddyAdmin),
		ProbeListen:       ":" + portOf(m.cfg.CaddyProbeAddr),
		AccessLog:         "/var/log/caddy/access.log",
		MarinerisUpstream: m.cfg.EdgeHost + ":" + portOf(m.cfg.EdgeAddr),
		AutheliaUpstream:  hostPort(m.cfg.AutheliaURL),
		CrowdSecURL:       m.cfg.CrowdSecURL,
		BouncerKey:        m.BouncerKey(),
		StaticRoot:        m.cfg.StaticDir,
	}
}

// storedCaddy is the Caddy configuration of a history version, as it can be
// loaded now: every load of a stored one goes through here.
func (m *Manager) storedCaddy(v *store.ConfigVersion) ([]byte, error) {
	raw, err := m.Content(v)
	if err != nil {
		return nil, err
	}
	return m.caddyEnv().Readdress(raw), nil
}

// CaddyInput collects the state the Caddy config is rendered from.
func (m *Manager) CaddyInput(ctx context.Context) (caddy.Input, error) {
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return caddy.Input{}, err
	}
	domains, err := m.store.ListDomains(ctx)
	if err != nil {
		return caddy.Input{}, err
	}
	routes, err := m.store.ListRoutes(ctx)
	if err != nil {
		return caddy.Input{}, err
	}
	in := caddy.Input{
		Env:      m.caddyEnv(),
		Settings: st,
		Routes:   routes,
	}
	for _, d := range domains {
		cd := caddy.Domain{Name: d.Name, Wildcard: d.Wildcard}
		if d.DNSProfileID != nil {
			p, err := m.store.GetDNSProfile(ctx, *d.DNSProfileID)
			if err != nil {
				return caddy.Input{}, fmt.Errorf("domain %s: %w", d.Name, err)
			}
			pc, err := dnsprofiles.Open(m.box, p.ID, p.Config)
			if err != nil {
				return caddy.Input{}, fmt.Errorf("domain %s: cannot decrypt DNS profile %q: %w", d.Name, p.Name, err)
			}
			cd.DNS = &caddy.DNS{Provider: p.Provider, Config: pc}
		} else {
			cd.Wildcard = false
		}
		in.Domains = append(in.Domains, cd)
	}
	return in, nil
}

// RenderCaddy renders (and validates) the Caddy configuration, with its
// Override merged in or without it.
func (m *Manager) RenderCaddy(ctx context.Context, withOverride bool) ([]byte, error) {
	in, err := m.CaddyInput(ctx)
	if err != nil {
		return nil, err
	}
	var from Inputs
	if withOverride {
		if from, err = m.storedInputs(ctx); err != nil {
			return nil, err
		}
	}
	cfg, err := renderCaddy(in, &from)
	var oe *caddy.OverrideError
	if errors.As(err, &oe) {
		// It no longer fits, and no regeneration has suspended it yet (just
		// after an upgrade): Caddy cannot be running with it.
		return from.Generated, nil
	}
	return cfg, err
}

// ApplyCaddy renders and applies the Caddy configuration. An Override that
// makes it fail is suspended.
func (m *Manager) ApplyCaddy(ctx context.Context, actor, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.applyStoredCaddyLocked(ctx, actor, reason, applyMode{})
	return err
}

// applyStoredCaddyLocked is ApplyCaddy, telling whether it suspended the
// Override.
func (m *Manager) applyStoredCaddyLocked(ctx context.Context, actor, reason string, mode applyMode) (suspended bool, err error) {
	from, err := m.storedInputs(ctx)
	if err != nil {
		return false, &ApplyError{Component: Caddy, Stage: "render", Err: err}
	}
	return m.regenerate(ctx, Caddy, actor, reason, from, mode, func(from Inputs, mode applyMode) error {
		return m.applyCaddyInputsLocked(ctx, actor, reason, from, mode)
	})
}

// applyCaddyInputsLocked renders and applies the Caddy configuration, with
// the Override of from.
func (m *Manager) applyCaddyInputsLocked(ctx context.Context, actor, reason string, from Inputs, mode applyMode) error {
	in, err := m.CaddyInput(ctx)
	if err != nil {
		return &ApplyError{Component: Caddy, Stage: "validate", Err: err}
	}
	cfg, err := renderCaddy(in, &from)
	if err != nil {
		var oe *caddy.OverrideError
		return &ApplyError{Component: Caddy, Stage: "validate", Err: err, Overridden: errors.As(err, &oe)}
	}
	return m.applyCaddyLocked(ctx, attempt{Caddy, actor, reason, cfg, from, mode})
}

// applyCaddyLocked loads a configuration into Caddy, always: unlike
// Authelia's files, there is none that an interrupted apply could have left
// unchecked.
func (m *Manager) applyCaddyLocked(ctx context.Context, a attempt) error {
	prev, perr := m.store.LastAppliedConfig(ctx, Caddy)
	if perr != nil && !errors.Is(perr, store.ErrNotFound) {
		return perr
	}
	if err := m.caddy.Load(ctx, a.content); err != nil {
		err = m.redactedError(ctx, err)
		// Caddy keeps running the previous config when a load fails.
		m.recordFailure(ctx, a, store.ConfigFailed, err)
		return &ApplyError{Component: Caddy, Stage: "apply", Err: err, Overridden: a.overridden()}
	}
	if err := m.waitHealthy(ctx, m.caddy.Healthy); err != nil {
		rolled := false
		if prev != nil {
			if old, oerr := m.storedCaddy(prev); oerr == nil {
				// Even when the caller has run out of time.
				if lerr := m.caddy.Load(context.WithoutCancel(ctx), old); lerr == nil {
					rolled = true
				} else {
					// Its reason goes with the first one, not in a log that
					// every Administrator reads: it may quote an Override.
					m.log.Error("caddy rollback failed: the history of its configuration says why")
					err = notRestored(err, m.redactedError(ctx, lerr), prev.Overridden && !a.overridden())
				}
			}
		}
		status := store.ConfigFailed
		if rolled {
			status = store.ConfigRolledBack
		}
		m.recordFailure(ctx, a, status, err)
		return &ApplyError{Component: Caddy, Stage: "health", Err: err, RolledBack: rolled, Overridden: a.overridden()}
	}
	return m.recordApplied(ctx, a)
}

// notRestored adds to err why the previous configuration could not be put
// back. hide: that one had an Override, which the reason may quote, and the
// failed version has none, so nothing else would hide it.
func notRestored(err, why error, hide bool) error {
	if hide {
		why = errors.New("it includes an Override")
	}
	return fmt.Errorf("%w; the previous configuration could not be restored: %w", err, why)
}

// redactedError hides the credentials that Caddy may quote when it refuses a
// configuration.
func (m *Manager) redactedError(ctx context.Context, err error) error {
	var le *caddy.LoadError
	if errors.As(err, &le) {
		return &caddy.LoadError{Status: le.Status, Message: string(m.Redact(ctx, []byte(le.Message)))}
	}
	return err
}

// waitHealthy polls check for HealthTimeout; it fails with an unhealthyError
// unless its caller ran out of time first.
func (m *Manager) waitHealthy(caller context.Context, check func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(caller, m.HealthTimeout)
	defer cancel()
	var last error
	for {
		cctx, ccancel := context.WithTimeout(ctx, 5*time.Second)
		last = check(cctx)
		ccancel()
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			err := fmt.Errorf("not healthy after %s: %w", m.HealthTimeout, last)
			if caller.Err() != nil {
				return err
			}
			return &unhealthyError{err}
		case <-time.After(time.Second):
		}
	}
}

// AutheliaInput collects the state the Authelia config is rendered from.
func (m *Manager) AutheliaInput(ctx context.Context) (authelia.Input, error) {
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return authelia.Input{}, err
	}
	return m.autheliaInput(ctx, st)
}

// autheliaInput is AutheliaInput with other settings than the stored ones,
// to render a change before it is saved.
func (m *Manager) autheliaInput(ctx context.Context, st store.Settings) (authelia.Input, error) {
	in := authelia.Input{Settings: st}
	domains, err := m.store.ListDomains(ctx)
	if err != nil {
		return in, err
	}
	for _, d := range domains {
		in.Domains = append(in.Domains, d.Name)
	}
	routes, err := m.store.ListRoutes(ctx)
	if err != nil {
		return in, err
	}
	for _, r := range routes {
		if r.Enabled && store.UsesAuthelia(r.Auth) {
			res := authelia.Resource{Host: r.Host, PathPrefix: r.PathPrefix, Restricted: r.Auth == store.AuthRestricted}
			if res.Restricted {
				res.Subjects = r.AllowList.Subjects()
			}
			in.Protected = append(in.Protected, res)
		}
	}
	// Every User opens the UI (their Hub and Account); the API decides what
	// each may do there (routes.go).
	if st.UIHost != "" && st.UIProtectWithAuthelia {
		in.Protected = append(in.Protected, authelia.Resource{Host: st.UIHost, OpenHub: st.HubOpenToVisitors})
	}
	users, err := m.store.ListUsers(ctx)
	if err != nil {
		return in, err
	}
	for _, u := range users {
		in.Users = append(in.Users, authelia.User{
			Username: u.Username, DisplayName: u.DisplayName, Email: u.AppEmail(), PasswordHash: u.PasswordHash,
			// A Reset link blocks the User until it is used or revoked.
			Groups: u.Groups, Disabled: u.Disabled || u.ResetPending,
		})
	}
	clients, err := m.store.ListOIDCClients(ctx)
	if err != nil {
		return in, err
	}
	in.Clients = renderedClients(clients)
	return in, nil
}

const (
	autheliaConfigFile = "configuration.yml"
	autheliaUsersFile  = "users_database.yml"
	oidcCandidateFile  = "oidc-candidate.yml"
)

// EnsureAutheliaFiles writes a deny-all placeholder configuration when none
// exists, so Authelia can start before setup completes.
func (m *Manager) EnsureAutheliaFiles(ctx context.Context) error {
	if err := authelia.EnsureSecrets(m.cfg.AutheliaSecrets()); err != nil {
		return err
	}
	// Before Authelia starts: its configuration names the assets folder.
	if err := m.writeAutheliaAssets(ctx); err != nil {
		return err
	}
	dir := m.cfg.AutheliaDir()
	if _, err := os.Stat(filepath.Join(dir, autheliaConfigFile)); err == nil {
		return nil
	}
	// Start from a deny-all placeholder; the real configuration is installed
	// by ApplyAuthelia, which validates it first.
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	cfg, users, err := authelia.Render(authelia.Input{Settings: st})
	if err != nil {
		return err
	}
	if err := writePublic(filepath.Join(dir, autheliaUsersFile), users); err != nil {
		return err
	}
	return writePublic(filepath.Join(dir, autheliaConfigFile), cfg)
}

// writePublic writes a file Authelia (same UID) must read.
func writePublic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return secrets.WriteFileAtomic(path, data, 0o640, false)
}

// clearCandidate deletes the files of Authelia's candidate directory, but
// not the directory itself.
func clearCandidate(cand string) error {
	for _, f := range []string{autheliaConfigFile, autheliaUsersFile} {
		if err := os.Remove(filepath.Join(cand, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

type autheliaBundle struct {
	Config []byte `json:"config"`
	Users  []byte `json:"users"`
}

// ApplyAuthelia renders Authelia's files, validates them with the real
// Authelia binary, installs them and restarts Authelia when its
// configuration (not only its users) changed. An Override that makes it fail
// is suspended.
func (m *Manager) ApplyAuthelia(ctx context.Context, actor, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.endLostAccessLocked(ctx)
	_, err := m.applyStoredAutheliaLocked(ctx, actor, reason, applyMode{})
	return err
}

// applyStoredAutheliaLocked is ApplyAuthelia, telling whether it suspended
// the Override.
func (m *Manager) applyStoredAutheliaLocked(ctx context.Context, actor, reason string, mode applyMode) (suspended bool, err error) {
	in, err := m.AutheliaInput(ctx)
	if err != nil {
		return false, &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	from, err := m.storedInputs(ctx)
	if err != nil {
		return false, &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	return m.regenerateAuthelia(ctx, actor, reason, in, from, mode)
}

func (m *Manager) regenerateAuthelia(ctx context.Context, actor, reason string, in authelia.Input, from Inputs, mode applyMode) (suspended bool, err error) {
	return m.regenerate(ctx, Authelia, actor, reason, from, mode, func(from Inputs, mode applyMode) error {
		return m.applyAutheliaInputLocked(ctx, actor, reason, in, from, mode)
	})
}

// SaveAutheliaSettings applies the Authelia settings and stores them once
// Authelia runs with them: refused or failed settings are never stored, and
// no other apply can pick them up meanwhile.
func (m *Manager) SaveAutheliaSettings(ctx context.Context, actor, reason string, next store.AutheliaSettings) error {
	return m.saveSettings(ctx, actor, reason, func(s *store.Settings) { s.Authelia = next })
}

// SaveServerEmail does the same for the Server e-mail (nil: remove it).
func (m *Manager) SaveServerEmail(ctx context.Context, actor, reason string, next *store.ServerEmail) error {
	return m.saveSettings(ctx, actor, reason, func(s *store.Settings) { s.Email = next })
}

// saveSettings applies the settings changed by set, then stores them.
func (m *Manager) saveSettings(ctx context.Context, actor, reason string, set func(*store.Settings)) error {
	return m.saveAuthelia(ctx, actor, reason, autheliaChange{settings: set}, func(ctx context.Context) error {
		_, err := m.store.UpdateSettings(ctx, func(s *store.Settings) error {
			set(s)
			return nil
		})
		return err
	})
}

// autheliaChange is a change to what Authelia's configuration is made from,
// not stored yet. Its fields may be nil.
type autheliaChange struct {
	settings func(*store.Settings)
	clients  func([]*store.OIDCClient) ([]*store.OIDCClient, error)
}

// saveAuthelia applies a change, then calls save to store it. When either
// fails, Authelia goes back to what is stored.
func (m *Manager) saveAuthelia(ctx context.Context, actor, reason string, change autheliaChange, save func(context.Context) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.endLostAccessLocked(ctx)
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	if change.settings != nil {
		change.settings(&st)
	}
	from, err := m.storedInputs(ctx)
	if err != nil {
		return err
	}
	from.Authelia = st.Authelia
	in, err := m.autheliaInput(ctx, st)
	if err != nil {
		return &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	if change.clients != nil {
		stored, err := m.store.ListOIDCClients(ctx)
		if err != nil {
			return err
		}
		next, err := change.clients(stored)
		if err != nil {
			return err
		}
		in.Clients = renderedClients(next)
	}
	suspended, err := m.regenerateAuthelia(ctx, actor, reason, in, from, applyMode{saving: true})
	if err == nil {
		err = save(ctx)
	}
	if err != nil {
		if suspended {
			m.reinstateLocked(ctx, actor, Authelia)
		}
		m.revertAutheliaLocked(ctx, actor, reason)
	}
	return err
}

// revertAutheliaLocked goes back to what is stored, so that Authelia never
// runs anything else. Nothing happens when it already does.
func (m *Manager) revertAutheliaLocked(ctx context.Context, actor, reason string) {
	in, err := m.AutheliaInput(ctx)
	if err == nil {
		var stored Inputs
		if stored, err = m.storedInputs(ctx); err == nil {
			err = m.applyAutheliaInputLocked(ctx, actor, "revert: "+reason, in, stored, applyMode{reverting: true})
		}
	}
	m.logRevert(Authelia, err)
}

func (m *Manager) logRevert(component string, err error) {
	var ue *unrecordedError
	switch {
	case errors.As(err, &ue):
		m.log.Error("change not stored, and reverted; the history does not have the revert", "component", component, "err", err)
	case err != nil:
		m.log.Error("change not stored, and not reverted", "component", component, "err", err)
	}
}

// Change applies the configurations affected by a change that is already
// stored. When that fails, undo (if any) takes the change back, and the
// components go back to what is stored then. Nothing else is applied in
// between, so an Override this change suspended is reinstated with it, and one
// suspended by another change is not.
func (m *Manager) Change(ctx context.Context, actor, reason string, authelia, caddy bool, undo func(context.Context) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if authelia {
		defer m.endLostAccessLocked(ctx)
	}
	var suspended []string
	apply := func(component, reason string, mode applyMode) error {
		run := m.applyStoredCaddyLocked
		if component == Authelia {
			run = m.applyStoredAutheliaLocked
		}
		s, err := run(ctx, actor, reason, mode)
		if s {
			suspended = append(suspended, component)
		}
		return err
	}
	var err error
	if authelia {
		err = apply(Authelia, reason, applyMode{})
	}
	if err == nil && caddy {
		err = apply(Caddy, reason, applyMode{})
	}
	if err == nil || undo == nil {
		return err
	}
	if uerr := undo(ctx); uerr != nil {
		m.log.Error("undo after failed apply", "reason", reason, "err", uerr)
		return err
	}
	for _, component := range suspended {
		m.reinstateLocked(ctx, actor, component)
	}
	if authelia {
		m.logRevert(Authelia, apply(Authelia, "revert: "+reason, applyMode{reverting: true}))
	}
	if caddy {
		m.logRevert(Caddy, apply(Caddy, "revert: "+reason, applyMode{reverting: true}))
	}
	return err
}

// applyAutheliaInputLocked renders and applies Authelia's files, with the
// Override of from.
func (m *Manager) applyAutheliaInputLocked(ctx context.Context, actor, reason string, in authelia.Input, from Inputs, mode applyMode) error {
	cfg, users, err := renderAuthelia(in, &from)
	if err != nil {
		return &ApplyError{Component: Authelia, Stage: "validate", Err: err, Overridden: from.Overrides[Authelia] != ""}
	}
	if err := m.writeAutheliaAssets(ctx); err != nil {
		return &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	if err := m.applyAutheliaLocked(ctx, attempt{component: Authelia, actor: actor, reason: reason, from: from, mode: mode}, in.Settings.Email, cfg, users); err != nil {
		return err
	}
	// Authelia knows the users now: give them their authenticators. A failure
	// does not undo the configuration; housekeeping retries.
	if err := m.syncAutheliaTOTPLocked(ctx); err != nil {
		m.log.Warn("authenticators not registered in Authelia yet", "err", err)
	}
	// Nor does this.
	m.syncPortalAliasesLocked(ctx, in)
	return nil
}

// smtpPassword is what Authelia's SMTP password file must hold next to cfg:
// Authelia refuses to start with a password and the filesystem notifier.
func (m *Manager) smtpPassword(e *store.ServerEmail, cfg []byte) (string, error) {
	if e == nil || !authelia.UsesSMTP(cfg) {
		return "", nil
	}
	return email.Password(m.box, *e)
}

func (m *Manager) smtpPasswordPath() string {
	return filepath.Join(m.cfg.AutheliaSecrets(), authelia.SMTPPasswordFile)
}

func (m *Manager) applyAutheliaLocked(ctx context.Context, a attempt, mail *store.ServerEmail, cfg, users []byte) error {
	a.content, _ = json.Marshal(autheliaBundle{Config: cfg, Users: users})
	password, err := m.smtpPassword(mail, cfg)
	if err != nil {
		return &ApplyError{Component: Authelia, Stage: "render", Err: fmt.Errorf("cannot decrypt the SMTP password: %w", err)}
	}
	oidc, err := m.oidcFile(ctx, cfg)
	if err != nil {
		return &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	cur := m.installedAuthelia()
	good, unfinished := m.goodAuthelia(cur)
	// Authelia reads all but its users only when it starts.
	needsRestart := unfinished && !a.mode.reverting || !bytes.Equal(cur.Config, cfg) ||
		string(cur.Password) != password || !bytes.Equal(cur.OIDC, oidc)
	if !needsRestart && bytes.Equal(cur.Users, users) {
		if a.mode.saving {
			return m.recordApplied(ctx, a)
		}
		return nil
	}
	// Authelia cannot start with clients and no keys: better to know before it
	// is stopped. The reason quotes no Override.
	if needsRestart && len(oidc) > 0 && m.oldCompose(ctx) {
		m.recordFailure(ctx, a, store.ConfigFailed, errOldCompose)
		return &ApplyError{Component: Authelia, Stage: "apply", Err: errOldCompose}
	}
	if err := m.validateAuthelia(ctx, cfg, users, oidc); err != nil {
		m.recordFailure(ctx, a, store.ConfigFailed, err)
		return &ApplyError{Component: Authelia, Stage: "validate", Err: err, Overridden: a.overridden()}
	}
	if !needsRestart {
		// Users are hot-reloaded by Authelia (watch: true); only a change of
		// the configuration or of its secrets needs a restart.
		if err := m.writeAutheliaUsers(ctx, users); err != nil {
			return err
		}
		return m.recordApplied(ctx, a)
	}
	if err := m.beginAuthelia(good); err != nil {
		return err
	}
	if err := m.installAuthelia(ctx, autheliaFiles{Config: cfg, Users: users, Password: []byte(password), OIDC: oidc}); err != nil {
		return err
	}
	if err := m.restartAuthelia(ctx); err != nil {
		if len(oidc) > 0 {
			err = m.explainOldCompose(ctx, err)
		}
		status, rolled := store.ConfigRolledBack, true
		if rerr := m.restoreAuthelia(ctx, good); rerr != nil {
			status, rolled = store.ConfigFailed, false
			// Its reason goes with the first one: a log every
			// Administrator reads is no place for either.
			m.log.Error("authelia rollback failed: the history of its configuration says why")
			prev, perr := m.store.LastAppliedConfig(context.WithoutCancel(ctx), Authelia)
			hadOverride := prev != nil && prev.Overridden || perr != nil && !errors.Is(perr, store.ErrNotFound)
			err = notRestored(err, rerr, hadOverride && !a.overridden())
		}
		m.recordFailure(ctx, a, status, err)
		return &ApplyError{Component: Authelia, Stage: "health", Err: err, RolledBack: rolled, Overridden: a.overridden()}
	}
	if err := m.recordApplied(ctx, a); err != nil {
		return err
	}
	m.finishAuthelia()
	return nil
}

// installAuthelia writes the files Authelia reads when it starts.
func (m *Manager) installAuthelia(ctx context.Context, f autheliaFiles) error {
	if err := m.writeAutheliaUsers(ctx, f.Users); err != nil {
		return err
	}
	if err := secrets.WriteSecretFile(m.smtpPasswordPath(), f.Password, false); err != nil {
		return err
	}
	if err := secrets.WriteSecretFile(m.oidcFilePath(), f.OIDC, false); err != nil {
		return err
	}
	return writePublic(filepath.Join(m.cfg.AutheliaDir(), autheliaConfigFile), f.Config)
}

// validateAuthelia checks files with the real Authelia binary, installing
// nothing. The caller holds m.mu.
func (m *Manager) validateAuthelia(ctx context.Context, cfg, users, oidc []byte) error {
	// The candidate directory is kept and only its files are replaced: Docker
	// Desktop (WSL) cannot bind-mount a directory deleted and created again at
	// the same path.
	cand := filepath.Join(m.cfg.AutheliaDir(), ".candidate")
	if err := clearCandidate(cand); err != nil {
		return err
	}
	defer func() { _ = clearCandidate(cand) }()
	if err := writePublic(filepath.Join(cand, autheliaConfigFile), cfg); err != nil {
		return err
	}
	if err := writePublic(filepath.Join(cand, autheliaUsersFile), users); err != nil {
		return err
	}
	// The configuration names an assets folder, which must exist (its
	// content does not matter to the validation).
	if err := os.MkdirAll(filepath.Join(cand, autheliaAssetsDir), 0o750); err != nil {
		return err
	}
	// The signing key stays in the secrets folder, under another name than the
	// installed one, which may be empty.
	second := ""
	if len(oidc) > 0 {
		candidate := filepath.Join(m.cfg.AutheliaSecrets(), oidcCandidateFile)
		defer func() { _ = os.Remove(candidate) }()
		if err := secrets.WriteSecretFile(candidate, oidc, false); err != nil {
			return err
		}
		second = "/secrets/" + oidcCandidateFile
	}
	env := authelia.Env("/secrets")
	if authelia.UsesSMTP(cfg) {
		env = append(env, authelia.SMTPPasswordEnv("/secrets"))
	}
	code, out, err := m.docker.Run(ctx, docker.RunSpec{
		Image: m.cfg.AutheliaImage,
		// Same UID as Marineris and Authelia: the files are not readable by
		// anyone else, and the helper must not run as root.
		User:  helperUser(),
		Cmd:   []string{"authelia", "validate-config", "--config", authelia.ConfigFiles("/config/"+autheliaConfigFile, second)},
		Env:   env,
		Binds: []string{cand + ":/config:ro", m.cfg.AutheliaSecrets() + ":/secrets:ro"},
	})
	if err == nil && code != 0 {
		err = &refusedError{validationErrors(out)}
	}
	return err
}

func (m *Manager) restartAuthelia(ctx context.Context) error {
	if err := m.docker.Action(ctx, m.cfg.AutheliaContainer, "restart"); err != nil {
		return err
	}
	return m.waitHealthy(ctx, m.AutheliaHealth)
}

// restoreAuthelia goes back to the last good files, even when the caller has
// run out of time.
func (m *Manager) restoreAuthelia(ctx context.Context, good autheliaFiles) error {
	if good.Config == nil {
		return errors.New("there is none")
	}
	ctx = context.WithoutCancel(ctx)
	if err := m.installAuthelia(ctx, good); err != nil {
		return err
	}
	if err := m.restartAuthelia(ctx); err != nil {
		return err
	}
	m.finishAuthelia()
	return nil
}

// Healthy tells whether Caddy or Authelia answers now.
func (m *Manager) Healthy(ctx context.Context, component string) error {
	if component == Caddy {
		return m.caddy.Healthy(ctx)
	}
	return m.AutheliaHealth(ctx)
}

func (m *Manager) autheliaHealth(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(m.cfg.AutheliaURL, "/")+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("authelia health returned %d", resp.StatusCode)
	}
	return nil
}

// ApplyAll applies every component (Authelia first: Caddy routes depend on
// its portal).
func (m *Manager) ApplyAll(ctx context.Context, actor, reason string) error {
	var errs []error
	if err := m.ApplyAuthelia(ctx, actor, reason); err != nil {
		errs = append(errs, err)
	}
	if err := m.ApplyCaddy(ctx, actor, reason); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Redact replaces credential values in a rendered configuration with a
// marker, for display.
func (m *Manager) Redact(ctx context.Context, content []byte) []byte {
	out := content
	repl := func(v string) {
		if len(v) < 6 {
			return
		}
		out = bytes.ReplaceAll(out, []byte(v), []byte("••••redacted••••"))
		// Also catch the JSON-escaped form (e.g. & becomes \u0026).
		if enc, err := json.Marshal(v); err == nil {
			out = bytes.ReplaceAll(out, enc[1:len(enc)-1], []byte("••••redacted••••"))
		}
	}
	if k := m.BouncerKey(); k != "" {
		repl(k)
	}
	ps, _ := m.store.ListDNSProfiles(ctx)
	for _, p := range ps {
		cfg, err := dnsprofiles.Open(m.box, p.ID, p.Config)
		if err != nil {
			continue
		}
		prov, _ := dnsprofiles.Lookup(p.Provider)
		for _, f := range prov.Fields {
			if f.Secret {
				repl(cfg[f.Key])
			}
		}
	}
	return redactHashes(out)
}

// redactHashes hides the hashes of passwords (users file) and Client secrets.
func redactHashes(b []byte) []byte {
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		for _, kind := range []string{"$argon2id$", "$pbkdf2-sha512$"} {
			if idx := strings.Index(l, kind); idx >= 0 {
				lines[i] = l[:idx] + "••••redacted••••"
				break
			}
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func caddyListen(admin string) string {
	if strings.HasPrefix(admin, "unix://") {
		return "unix/" + strings.TrimPrefix(admin, "unix://")
	}
	return strings.TrimPrefix(admin, "http://")
}

func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i+1:]
	}
	return addr
}

func hostPort(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://")
	return strings.TrimSuffix(u, "/")
}

// helperUser is the uid:gid of helper containers: Marineris' own (65532 in
// the official image), or 65532 if Marineris itself runs as root.
func helperUser() string {
	if os.Getuid() == 0 {
		return "65532:65532"
	}
	return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
}

// validationErrors extracts the "- problem" lines of authelia's output.
func validationErrors(out string) string {
	var probs []string
	for _, l := range strings.Split(out, "\n") {
		// Docker log lines carry a timestamp prefix.
		if i := strings.Index(l, " - "); i >= 0 {
			probs = append(probs, strings.TrimSpace(l[i+3:]))
		}
	}
	if len(probs) == 0 {
		return lastLines(out, 5)
	}
	return strings.Join(probs, "; ")
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
