package configmgr

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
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

// What a failed DeleteAutheliaUser leaves of a deleted User goes with the next
// pass: their grants, then their OIDC subject.
func TestTheSubjectLeftByAFailedDeletionGoes(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	ctx := context.Background()
	users, err := st.ListUsers(ctx)
	if err != nil || len(users) == 0 {
		t.Fatalf("precondition: %d Users, %v", len(users), err)
	}
	schema, err := os.ReadFile("../authelia/testdata/database-4.39.28.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.cfg.AutheliaDataDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(m.cfg.AutheliaDataDir(), "db.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_opaque_identifier (service, sector_id, username, identifier) VALUES ('openid', '', 'erased', 'a'), ('openid', '', upper(?), 'b');
		INSERT INTO oauth2_consent_preconfiguration (client_id, subject, scopes) VALUES ('gone', 'a', 'openid')`, users[0].Username); err != nil {
		t.Fatal(err)
	}
	m.EndLostAccess(ctx)
	var left string
	if err := db.QueryRow(`SELECT (SELECT group_concat(identifier) FROM user_opaque_identifier) || ' ' || (SELECT COUNT(*) FROM oauth2_consent_preconfiguration)`).Scan(&left); err != nil || left != "b 0" {
		t.Errorf("left: %q %v", left, err)
	}
}
