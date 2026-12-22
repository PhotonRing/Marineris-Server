package api

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/golden"
)

// Upgrading from 0.2.4: no OIDC clients, and Authelia keeps the files it had
// (testdata/authelia-0.2.4*.yml were rendered by 0.2.4's code from this
// database) and an empty second configuration file.
func TestUpgradeFrom024HasNoOIDCClients(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		schema, err := os.ReadFile("testdata/schema-0.2.4.sql")
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		now := time.Now().UTC()
		for _, q := range []string{
			string(schema),
			`INSERT INTO users(id, username, display_name, email, password_hash, webauthn_id, created_at, updated_at) VALUES
				(1, 'admin', 'Admin', 'admin@example.com', '$argon2id$x', 'a', ?1, ?1), (2, 'carol', 'Carol', 'carol@example.com', '$argon2id$y', 'c', ?1, ?1)`,
			`INSERT INTO group_members(user_id, group_id) SELECT 1, id FROM groups WHERE name = 'admins'`,
			`INSERT INTO settings(key, value) VALUES ('owner_user_id', '1'),
				('global', '{"setup_complete":true,"acme_email":"ops@example.com","ui_host":"marineris.example.com","ui_protect_with_authelia":true,"auth_subdomain":"auth"}')`,
			`INSERT INTO domains(name, wildcard, created_at, updated_at) VALUES ('example.com', 0, ?1, ?1), ('other.org', 0, ?1, ?1)`,
			`INSERT INTO routes(id, name, host, kind, target, auth, created_at, updated_at) VALUES
				(1, 'photos', 'photos.example.com', 'spa', '{"folder":"photos"}', 'authelia', ?1, ?1), (2, 'ops', 'ops.other.org', 'spa', '{"folder":"ops"}', 'restricted', ?1, ?1)`,
			`INSERT INTO route_allow(route_id, user_id) VALUES (2, 2)`,
		} {
			if _, err := db.Exec(q, now); err != nil {
				t.Fatalf("%v: %s", err, q)
			}
		}
	})
	if err := e.configs.ApplyAll(t.Context(), "system", "startup"); err != nil {
		t.Fatal(err)
	}
	for written, recorded := range map[string]string{"configuration.yml": "authelia-0.2.4.yml", "users_database.yml": "authelia-0.2.4-users.yml"} {
		got, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), written))
		if err != nil {
			t.Fatal(err)
		}
		golden.Compare(t, filepath.Join("testdata", recorded), got)
	}
	if r := e.signedIn(testUser).do("GET", "/api/oidc-clients", nil); r.Status != 200 || string(r.Raw) != "[]\n" {
		t.Errorf("clients after the upgrade: %d %s", r.Status, r.Raw)
	}
	if got := e.oidcSecrets(); got != "" {
		t.Errorf("second configuration file: %q", got)
	}
	if calls := e.networkCalls(); calls != "" {
		t.Errorf("Caddy was moved: %s", calls)
	}
}
