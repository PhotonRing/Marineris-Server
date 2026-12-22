package configmgr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/authelia"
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
	given, err := m.store.PortalAliases(ctx)
	if err != nil {
		return err
	}
	at, err := m.docker.AppsEndpoint(ctx, m.cfg.CaddyContainer)
	if err != nil {
		return err
	}
	want := slices.DeleteFunc(slices.Clone(at.Aliases), func(name string) bool {
		return slices.Contains(given, name) && !slices.Contains(hosts, name)
	})
	for _, h := range hosts {
		if !slices.Contains(want, h) {
			want = append(want, h)
		}
	}
	if at.Joined && slices.Equal(want, at.Aliases) {
		return m.recordPortalAliases(ctx, given, hosts)
	}
	// Both lists, before anything changes: whatever happens next, the names
	// Marineris gave are known.
	if err := m.recordPortalAliases(ctx, given, append(slices.Clone(given), hosts...)); err != nil {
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
			return m.recordPortalAliases(ctx, nil, hosts)
		}
		errs = append(errs, err)
	}
	return fmt.Errorf("Caddy could not rejoin the apps network, so no route to a container works: %w", errors.Join(errs...)) //nolint:staticcheck // Caddy is a name
}

func (m *Manager) recordPortalAliases(ctx context.Context, stored, names []string) error {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	if slices.Equal(stored, names) {
		return nil
	}
	return m.store.SetPortalAliases(ctx, names)
}
