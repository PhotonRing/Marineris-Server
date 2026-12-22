package configmgr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
)

// Apps reach the sign-in portal through aliases of Caddy on the apps network,
// one per portal host (docs/adr/0005). Docker sets aliases only when a
// container joins a network.

// joinAttempts is how many times Caddy is made to rejoin the apps network at
// once: every route to a container is down while it is away.
const joinAttempts = 3

// syncPortalAliasesLocked gives Caddy the aliases it lacks and takes back
// those Marineris gave it for hosts that are no longer the portal's. Nothing
// happens when they are right, nor without an enabled OIDC client. The caller
// holds m.mu.
func (m *Manager) syncPortalAliasesLocked(ctx context.Context, in authelia.Input) error {
	hosts := in.PortalHosts()
	if len(in.Clients) == 0 || len(hosts) == 0 {
		return nil
	}
	// Caddy must never stay off the network because the caller ran out of time.
	ctx = context.WithoutCancel(ctx)
	known, err := m.store.PortalAliases(ctx)
	if err != nil {
		return err
	}
	at, err := m.docker.AppsEndpoint(ctx, m.cfg.CaddyContainer)
	if err != nil {
		return err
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
		return nil
	}
	// Before anything changes: whatever happens next, the names are known. A
	// host given earlier stays among them until Caddy has left without it.
	given := slices.Clone(known.Given)
	for _, h := range hosts {
		if !slices.Contains(given, h) && !slices.Contains(has, h) {
			given = append(given, h)
		}
	}
	if err := m.store.SetPortalAliases(ctx, store.PortalAliases{Given: given, All: want}); err != nil {
		return err
	}
	if at.Joined {
		if err := m.docker.LeaveApps(ctx, m.cfg.CaddyContainer); err != nil {
			return fmt.Errorf("Caddy could not leave the apps network to get its new names: %w", err) //nolint:staticcheck // Caddy is a name
		}
	}
	at.Aliases = want
	var errs []error
	for try := range joinAttempts {
		if try > 0 {
			time.Sleep(m.JoinGap)
		}
		if err = m.docker.JoinApps(ctx, m.cfg.CaddyContainer, at); err == nil {
			m.log.Info("the sign-in portal is reachable from the apps network", "hosts", hosts)
			given = slices.DeleteFunc(given, func(name string) bool { return !slices.Contains(hosts, name) })
			return m.store.SetPortalAliases(ctx, store.PortalAliases{Given: given, All: want})
		}
		errs = append(errs, err)
	}
	return fmt.Errorf("Caddy could not rejoin the apps network, so no route to a container works: %w", errors.Join(errs...)) //nolint:staticcheck // Caddy is a name
}
