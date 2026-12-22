package api

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/setup"
	"github.com/photonring/marineris-server/internal/store"
)

// seed01x writes a Marineris 0.1.x database: two administrators (the oldest,
// testUser, with an authenticator, a passkey and an open session) and
// returns testUser's TOTP secret and session cookie.
func seed01x(t *testing.T, path string) (secret, cookie string) {
	t.Helper()
	ctx := context.Background()
	schema, err := os.ReadFile("testdata/schema-0.1.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword(ctx, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	secret = auth.NewTOTPSecret()
	handle := []byte("admin-webauthn-handle")
	sealed, err := testBox().Seal([]byte(secret), setup.TOTPContext(handle))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The later administrator is inserted first: the Owner is the lowest
	// ID, not the first row.
	exec(`INSERT INTO users(id, username, password_hash, totp_secret, webauthn_id, role, created_at, updated_at) VALUES (7, 'bob', ?, '', ?, 'admin', ?, ?)`,
		hash, []byte("bob-handle"), now, now)
	exec(`INSERT INTO users(id, username, password_hash, totp_secret, webauthn_id, role, authelia_totp, created_at, updated_at) VALUES (3, ?, ?, ?, ?, 'admin', 'fp', ?, ?)`,
		testUser, hash, sealed, handle, now.Add(-time.Hour), now)
	exec(`INSERT INTO webauthn_credentials(id, user_id, name, data, created_at) VALUES (?, 3, 'Laptop', '{}', ?)`, []byte("cred-1"), now)
	cookie = strings.Repeat("s", 43)
	exec(`INSERT INTO sessions(id_hash, user_id, csrf_token, created_at, last_seen_at, expires_at, auth_at, method) VALUES (?, 3, 'csrf', ?, ?, ?, ?, 'totp')`,
		auth.HashToken(cookie), now, now, now.Add(time.Hour), now)
	return secret, cookie
}

func TestUpgradeFrom01KeepsEveryoneAndTheirCredentials(t *testing.T) {
	t.Parallel()
	var secret, cookie string
	e := newEnvWith(t, func(path string) { secret, cookie = seed01x(t, path) })
	if _, err := e.store.UpdateSettings(context.Background(), func(s *store.Settings) error {
		s.SetupComplete, s.ACMEEmail, s.UIHost, s.UIProtectWithAuthelia = true, "ops@example.com", uiHost, false
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// The session opened before the upgrade still works, and its User is
	// now the Owner and an Administrator.
	old := e.edgeClient()
	old.cookie = cookie
	if got, want := rightsOf(t, old.do("GET", "/api/auth/session", nil)), "admin admin groups=[admins] admin=true proxy=false owner=true"; got != want {
		t.Fatalf("old session:\n got  %s\n want %s", got, want)
	}

	// Password and authenticator still sign in; the passkey is still there.
	c := e.edgeClient()
	if r := e.login(c, secret); r.Status != 200 {
		t.Fatalf("login after upgrade: %d %s", r.Status, r.Raw)
	}
	keys := c.do("GET", "/api/account/passkeys", nil)
	if keys.Status != 200 || !strings.Contains(string(keys.Raw), "Laptop") {
		t.Fatalf("passkeys after upgrade: %d %s", keys.Status, keys.Raw)
	}

	// Every other User is an Administrator too, but not the Owner.
	e.setAutheliaProtection(true)
	if got, want := rightsOf(t, e.autheliaClient("bob").do("GET", "/api/auth/session", nil)), "bob bob groups=[admins] admin=true proxy=false owner=false"; got != want {
		t.Fatalf("bob:\n got  %s\n want %s", got, want)
	}
}

// Upgrading from 0.2.1: every admins-only route becomes Restricted to the
// admins Group, nothing else changes, and the same Users get in.
func TestUpgradeTurnsAdminsOnlyRoutesIntoRestrictedToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		seed01x(t, path)
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		now := time.Now().UTC()
		for _, rt := range [][2]string{{"ops", "admins"}, {"blog", "none"}, {"photos", "authelia"}} {
			if _, err := db.Exec(`INSERT INTO routes(name, host, kind, target, auth, created_at, updated_at) VALUES (?, ?, 'spa', ?, ?, ?, ?)`,
				rt[0], rt[0]+".example.com", `{"folder":"`+rt[0]+`"}`, rt[1], now, now); err != nil {
				t.Fatal(err)
			}
		}
	})
	ctx := context.Background()
	if _, err := e.store.UpdateSettings(ctx, func(s *store.Settings) error {
		s.SetupComplete, s.ACMEEmail, s.UIHost, s.UIProtectWithAuthelia = true, "ops@example.com", uiHost, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.addUser("carol", "family")

	bob := e.autheliaClient("bob")
	got := map[string]string{}
	for _, rt := range bob.do("GET", "/api/routes", nil).array() {
		got[rt["name"].(string)] = rt["auth"].(string) + " " + fmt.Sprint(rt["allow_list"].(map[string]any)["groups"])
	}
	want := map[string]string{
		"ops":    "restricted [map[id:1 name:admins]]",
		"blog":   "none []",
		"photos": "authelia []",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("routes after the upgrade:\n got  %v\n want %v", got, want)
	}
	if tiles := fmtList(hubTitles(bob.do("GET", "/api/hub", nil))); tiles != "[blog ops photos]" {
		t.Errorf("bob (admins): %s", tiles)
	}
	if tiles := fmtList(hubTitles(e.autheliaClient("carol").do("GET", "/api/hub", nil))); tiles != "[blog photos]" {
		t.Errorf("carol (family): %s", tiles)
	}
}

// Upgrading from 0.2.2: settings saved without an Authelia section read as
// what 0.2.2 hard-coded, and Authelia's configuration does not change by a
// single byte (testdata/authelia-0.2.2.yml was rendered by 0.2.2's code), except for
// authentication_backend.password_change, added on purpose since.
func TestUpgradeFrom022LeavesAutheliaConfigurationUnchanged(t *testing.T) {
	t.Parallel()
	const old = 4
	e := newEnvWith(t, func(path string) {
		seed01x(t, path)
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', ?)`,
			`{"setup_complete":true,"acme_email":"ops@example.com","ui_host":"`+uiHost+`","ui_protect_with_authelia":true,"auth_subdomain":"auth"}`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO domains(name, wildcard, created_at, updated_at) VALUES ('example.com', 0, ?, ?)`, time.Now().UTC(), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		content, err := testBox().Seal([]byte(`{"config":"dGhlbWU6IGRhcmsK","users":"dXNlcnM6IHt9Cg=="}`), "config-history:authelia")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO config_history(id, component, created_at, actor, reason, content, status) VALUES (?, 'authelia', ?, 'admin', 'before', ?, 'applied')`,
			old, time.Now().UTC(), content); err != nil {
			t.Fatal(err)
		}
	})
	if r := e.signedIn("bob").do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	want, err := os.ReadFile("testdata/authelia-0.2.2.yml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Authelia's configuration changed:\n%s", got)
	}

	// No Overrides, and the versions made before still open.
	sum := e.signedIn("bob").do("GET", "/api/config/summary", nil)
	if got := fmt.Sprint(sum.Body["overrides"]); got != "map[authelia:map[set:false] caddy:map[set:false]]" {
		t.Errorf("Overrides after the upgrade: %s", got)
	}
	r := e.signedIn("bob").do("GET", fmt.Sprintf("/api/config/versions/%d", old), nil)
	if r.Status != 200 || r.Body["content"] != "theme: dark\n\n---\nusers: {}\n" {
		t.Errorf("version made before the upgrade: %d %s", r.Status, r.Raw)
	}
}
