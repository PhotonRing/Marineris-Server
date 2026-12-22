package configmgr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

func cloudClient(t *testing.T) *store.OIDCClient {
	t.Helper()
	_, hash, err := authelia.NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	return &store.OIDCClient{ClientID: "cloud", Name: "Cloud", SecretHash: hash,
		OIDCClientOptions: store.OIDCClientOptions{PKCE: true, SecretMethod: authelia.SecretMethods[0]},
		Callbacks:         []string{"https://cloud.example.com/cb"}, Enabled: true}
}

func addClient(ctx context.Context, m *Manager, st *store.Store, c *store.OIDCClient) error {
	return m.ChangeOIDCClients(ctx, "admin", "client", func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		return append(all, c), nil
	}, func(ctx context.Context) error { return st.CreateOIDCClient(ctx, c) })
}

// Whether compose.yml is too old is asked before Authelia is stopped. When
// Docker cannot tell then, the reason Authelia did not start says it.
func TestAnOldComposeFileIsNamedBeforeOrAfter(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		failures, restarts int // of the inspection; of Authelia, the way back included
	}{"before": {0, 0}, "after": {1, 2}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, st, _, d := setup(t)
			ctx := context.Background()
			if err := m.ApplyAuthelia(ctx, "admin", "first"); err != nil {
				t.Fatal(err)
			}
			good, before := installed(m), d.restarts
			failures := tc.failures
			d.inspect = func() (*docker.Detail, error) {
				if failures > 0 {
					failures--
					return nil, errors.New("the daemon does not answer")
				}
				return &docker.Detail{Command: []string{"/bin/sh", "-c", "exec /app/entrypoint.sh"}}, nil
			}
			m.AutheliaHealth = func(context.Context) error {
				if strings.Contains(installed(m), "cloud.example.com") {
					return errors.New("connection refused")
				}
				return nil
			}
			if err := addClient(ctx, m, st, cloudClient(t)); !errors.Is(err, errOldCompose) {
				t.Errorf("error: %v", err)
			}
			if got := d.restarts - before; got != tc.restarts || installed(m) != good {
				t.Errorf("%d restarts, want %d; installed:\n%s", got, tc.restarts, installed(m))
			}
		})
	}
}
