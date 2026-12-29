package configmgr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// Apps reach the sign-in portal through aliases of Caddy on the apps network,
// one per portal host (docs/adr/0005). Docker sets aliases only when a
// container joins a network, and a recreated container has lost them.

// joinAttempts is how many times Caddy is made to rejoin the apps network at
// once: every route to a container is down while it is away.
const joinAttempts = 3

// CheckPortalAliases puts back the aliases Caddy has lost, and Caddy itself on
// the apps network when it could not rejoin it. For start-up and housekeeping:
// a failure is logged, shown (PortalAliases) and left to the next call.
func (m *Manager) CheckPortalAliases(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, err := m.AutheliaInput(ctx)
	if err != nil {
		m.log.Warn("the names of Caddy on the apps network were not checked", "err", err)
		return
	}
	m.syncPortalAliasesLocked(ctx, in)
}

// AliasesCheck is what the last check of Caddy's place on the apps network found.
type AliasesCheck struct {
	// Done: there was one since Marineris started.
	Done bool
	// Problem is why apps cannot reach the sign-in portal or, worse, Caddy
	// cannot reach them; empty when all is well.
	Problem string
	// Unknown: Problem is only that Docker did not tell.
	Unknown bool
}

// PortalAliases does not wait for a change being applied.
func (m *Manager) PortalAliases() AliasesCheck {
	if c := m.aliases.Load(); c != nil {
		return *c
	}
	return AliasesCheck{}
}

// syncPortalAliasesLocked gives Caddy the right aliases, and keeps what went
// wrong for Administrators until a later call succeeds. The caller holds m.mu.
func (m *Manager) syncPortalAliasesLocked(ctx context.Context, in authelia.Input) {
	// Caddy must never stay off the network because the caller ran out of time.
	err := m.setPortalAliases(context.WithoutCancel(ctx), in)
	was := m.PortalAliases()
	if err == nil {
		m.aliases.Store(&AliasesCheck{Done: true})
		if was.Problem != "" {
			m.log.Info("the problem with Caddy's names on the apps network is over")
		}
		return
	}
	var unknown *aliasesUnknownError
	unread := errors.As(err, &unknown)
	if unread && was.Problem != "" && !was.Unknown {
		return // what was known before is worse
	}
	now := AliasesCheck{Done: true, Problem: err.Error(), Unknown: unread}
	m.aliases.Store(&now)
	if now.Problem != was.Problem {
		m.log.Error("apps cannot reach the sign-in portal", "err", err)
	}
}

// aliasesUnknownError: Docker did not tell Caddy's place on the apps network.
type aliasesUnknownError struct{ err error }

func (e *aliasesUnknownError) Error() string {
	return "Caddy's names on the apps network could not be checked, so apps may not reach the sign-in portal: " + e.err.Error()
}
func (e *aliasesUnknownError) Unwrap() error { return e.err }

// setPortalAliases gives Caddy the aliases it lacks and takes back those
// Marineris gave it for hosts that are no longer the portal's. Nothing happens
// when they are right, nor without an enabled OIDC client, unless Marineris
// itself has left Caddy off the network.
func (m *Manager) setPortalAliases(ctx context.Context, in authelia.Input) error {
	hosts := in.PortalHosts()
	known, err := m.store.PortalAliases(ctx)
	if err != nil {
		return err
	}
	needed := len(in.Clients) > 0 && len(hosts) > 0
	if !needed && !known.Away {
		return nil
	}
	at, err := m.docker.AppsEndpoint(ctx, m.cfg.CaddyContainer)
	if err != nil {
		return &aliasesUnknownError{err}
	}
	if !needed {
		if at.Joined { // someone else brought it back
			known.Away = false
			return m.store.SetPortalAliases(ctx, known)
		}
		return m.joinApps(ctx, at, known, hosts)
	}
	has := at.Aliases
	if !at.Joined {
		has = known.All // it could not rejoin the last time
	}
	want := slices.DeleteFunc(slices.Clone(has), func(name string) bool {
		return slices.Contains(known.Given, name) && !slices.Contains(hosts, name)
	})
	for _, h := range hosts {
		if !slices.Contains(want, h) {
			want = append(want, h)
		}
	}
	if at.Joined && slices.Equal(want, at.Aliases) {
		if known.Away {
			known.Away = false
			return m.store.SetPortalAliases(ctx, known)
		}
		return nil
	}
	// Before anything changes: whatever happens next, even a restart of
	// Marineris, the names are known. A host given earlier stays among them
	// until Caddy has left without it.
	given := slices.Clone(known.Given)
	for _, h := range hosts {
		if !slices.Contains(given, h) && !slices.Contains(has, h) {
			given = append(given, h)
		}
	}
	known = store.PortalAliases{Given: given, All: want, Away: true}
	if err := m.store.SetPortalAliases(ctx, known); err != nil {
		return err
	}
	if at.Joined {
		if err := m.docker.LeaveApps(ctx, m.cfg.CaddyContainer); err != nil {
			// It may have left all the same: then it must rejoin now.
			if now, rerr := m.docker.AppsEndpoint(ctx, m.cfg.CaddyContainer); rerr != nil || now.Joined {
				return fmt.Errorf("Caddy could not leave the apps network to get its new names, so apps cannot reach the sign-in portal: %w", err) //nolint:staticcheck // Caddy is a name
			}
		}
	}
	return m.joinApps(ctx, at, known, hosts)
}

// joinApps makes Caddy, which is off the apps network, join it with the names
// known.All and the other settings of at.
func (m *Manager) joinApps(ctx context.Context, at docker.AppsEndpoint, known store.PortalAliases, hosts []string) error {
	at.Aliases = known.All
	var err error
	for try := range joinAttempts {
		if try > 0 {
			time.Sleep(m.JoinGap)
		}
		if err = m.docker.JoinApps(ctx, m.cfg.CaddyContainer, at); err == nil {
			m.log.Info("Caddy joined the apps network again", "names", known.All)
			known.Away = false
			known.Given = slices.DeleteFunc(known.Given, func(name string) bool {
				return !slices.Contains(hosts, name) && !slices.Contains(known.All, name)
			})
			return m.store.SetPortalAliases(ctx, known)
		}
	}
	return fmt.Errorf("Caddy could not rejoin the apps network, so no route to a container works: %w", err) //nolint:staticcheck // Caddy is a name
}
