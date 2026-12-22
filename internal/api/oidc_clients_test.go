package api

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/configmgr"
)

const clientsPath = "/api/oidc-clients"

func (e *env) readFile(dir, name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// oidcSecrets reads Authelia's second configuration file.
func (e *env) oidcSecrets() string {
	e.t.Helper()
	fi, err := os.Stat(filepath.Join(e.srv.Config.AutheliaSecrets(), "oidc.yml"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		e.t.Fatalf("second configuration file: %v %v", fi, err)
	}
	return e.readFile(e.srv.Config.AutheliaSecrets(), "oidc.yml")
}

// keysIn returns the HMAC secret and the signing key of the second file.
func keysIn(t *testing.T, file string) (hmac, key string) {
	t.Helper()
	var doc struct {
		IdentityProviders struct {
			OIDC struct {
				HMAC string `yaml:"hmac_secret"`
				JWKS []struct {
					Algorithm string `yaml:"algorithm"`
					Key       string `yaml:"key"`
				} `yaml:"jwks"`
			} `yaml:"oidc"`
		} `yaml:"identity_providers"`
	}
	if err := yaml.Unmarshal([]byte(file), &doc); err != nil {
		t.Fatal(err)
	}
	oidc := doc.IdentityProviders.OIDC
	if len(oidc.HMAC) < 64 || len(oidc.JWKS) != 1 || oidc.JWKS[0].Algorithm != "RS256" {
		t.Fatalf("the second file lacks a secret:\n%s", file)
	}
	block, _ := pem.Decode([]byte(oidc.JWKS[0].Key))
	if block == nil {
		t.Fatal("the signing key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if rk, ok := k.(*rsa.PrivateKey); err != nil || !ok || rk.N.BitLen() < 2048 {
		t.Fatalf("the signing key is not RSA of 2048 bits or more: %v", err)
	}
	return oidc.HMAC, oidc.JWKS[0].Key
}

// oidcEnv is appliedEnv with the domain example.com; it returns its ID.
func oidcEnv(t *testing.T) (*env, *client, int64) {
	t.Helper()
	e, owner := appliedEnv(t)
	r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"})
	if r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	e.networkCalls()
	return e, owner, int64(r.Body["id"].(float64))
}

// cloudClient is a valid creation with changes.
func cloudClient(domain int64, changes map[string]any) map[string]any {
	b := map[string]any{"client_id": "nextcloud", "name": "Family cloud", "domain_id": domain, "auth": "authelia",
		"callback_addresses": []string{"https://cloud.example.com/apps/user_oidc/code", "app.cloud:///callback"}}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

func mustCreateClient(t *testing.T, c *client, body map[string]any) (path, secret string) {
	t.Helper()
	r := c.do("POST", clientsPath, body)
	if r.Status != 200 {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	secret, _ = r.Body["client_secret"].(string)
	return fmt.Sprintf("%s/%v", clientsPath, r.Body["id"]), secret
}

// hashOf tells whether hash is that of secret, computed from Authelia's
// description of the format.
func hashOf(t *testing.T, hash, secret string) bool {
	t.Helper()
	p := strings.Split(hash, "$")
	if len(p) != 5 || p[1] != "pbkdf2-sha512" {
		t.Fatalf("not a PBKDF2-SHA512 hash: %q", hash)
	}
	dec := func(s string) []byte {
		b, err := base64.RawStdEncoding.DecodeString(strings.ReplaceAll(s, ".", "+"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	n, _ := strconv.Atoi(p[2])
	want := dec(p[4])
	got, err := pbkdf2.Key(sha512.New, secret, dec(p[3]), n, len(want))
	return err == nil && slices.Equal(got, want)
}

func TestAnOIDCClientReachesAuthelia(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	before := e.autheliaFile()
	if strings.Contains(before, "identity_providers") || e.oidcSecrets() != "" {
		t.Fatal("precondition: no OIDC without a client")
	}

	bob := e.signedIn("bob") // an Administrator
	path, secret := mustCreateClient(t, bob, cloudClient(domain, nil))
	if b, err := base64.RawURLEncoding.DecodeString(secret); err != nil || len(b) < 32 {
		t.Fatalf("Client secret of %d bytes: %v", len(b), err)
	}
	config := e.autheliaFile()
	var doc struct {
		IdentityProviders struct {
			OIDC map[string]any `yaml:"oidc"`
		} `yaml:"identity_providers"`
	}
	if err := yaml.Unmarshal([]byte(config), &doc); err != nil {
		t.Fatal(err)
	}
	clients := doc.IdentityProviders.OIDC["clients"].([]any)
	got := clients[0].(map[string]any)
	if hash := got["client_secret"].(string); !hashOf(t, hash, secret) {
		t.Error("the hash is not that of the secret")
	}
	delete(got, "client_secret")
	want := "map[authorization_policy:two_factor client_id:nextcloud client_name:Family cloud consent_mode:pre-configured grant_types:[authorization_code] " +
		"pkce_challenge_method:S256 pre_configured_consent_duration:1y public:false redirect_uris:[https://cloud.example.com/apps/user_oidc/code app.cloud:///callback] " +
		"require_pkce:true response_types:[code] scopes:[openid profile email groups] token_endpoint_auth_method:client_secret_basic]"
	if fmt.Sprint(got) != want || len(clients) != 1 || len(doc.IdentityProviders.OIDC) != 1 {
		t.Errorf("Authelia is given\n %v\nwant\n %s", doc.IdentityProviders.OIDC, want)
	}
	hmac, key := keysIn(t, e.oidcSecrets())

	r := bob.do("GET", path, nil)
	if r.Status != 200 || r.Body["client_id"] != "nextcloud" || r.Body["name"] != "Family cloud" || r.Body["enabled"] != true ||
		r.Body["domain"] != "example.com" || r.Body["issuer"] != "https://auth.example.com" ||
		fmt.Sprint(r.Body["callback_addresses"]) != "[https://cloud.example.com/apps/user_oidc/code app.cloud:///callback]" {
		t.Errorf("read: %d %s", r.Status, r.Raw)
	}

	// A second client, and the first one gone: the same keys.
	other, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos", "name": "Photos"}))
	if list := bob.do("GET", clientsPath, nil).array(); len(list) != 2 || list[0]["name"] != "Family cloud" || list[1]["name"] != "Photos" {
		t.Errorf("list: %v", list)
	}
	if r := bob.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if c := e.autheliaFile(); strings.Contains(c, "nextcloud") || !strings.Contains(c, "photos") {
		t.Errorf("after deleting the first:\n%s", c)
	}
	if h, k := keysIn(t, e.oidcSecrets()); h != hmac || k != key {
		t.Error("the keys changed")
	}

	// Without a client, as if there had never been one; with one again, the
	// same keys.
	if r := owner.do("DELETE", other, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if e.autheliaFile() != before || e.oidcSecrets() != "" {
		t.Errorf("after the last client: second file %q, configuration\n%s", e.oidcSecrets(), e.autheliaFile())
	}
	if r := owner.do("GET", other, nil); r.Status != 404 {
		t.Errorf("read after deletion: %d", r.Status)
	}
	mustCreateClient(t, owner, cloudClient(domain, nil))
	if h, k := keysIn(t, e.oidcSecrets()); h != hmac || k != key {
		t.Error("the keys changed with a new first client")
	}

	log := e.audited("oidc_client.", "%[1]s %[2]s %[3]s %[4]v %[5]s")
	slices.Reverse(log)
	if want := "bob oidc_client.create Family cloud true client ID nextcloud; domain example.com; Callback addresses: https://cloud.example.com/apps/user_oidc/code, app.cloud:///callback; access: any User"; log[0] != want {
		t.Errorf("audit:\n got  %s\n want %s", log[0], want)
	}
	if want := "bob oidc_client.delete Family cloud true client ID nextcloud"; log[2] != want {
		t.Errorf("audit:\n got  %s\n want %s", log[2], want)
	}
}

// The helper containers read the second file on the same condition as
// Authelia itself.
func TestAutheliaCommandsReadTheSecondFile(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	configOf := func() string {
		e.docker.mu.Lock()
		defer e.docker.mu.Unlock()
		cmd := e.docker.lastRun.Cmd
		return strings.Join(cmd[1:3], " ") + ": " + cmd[slices.Index(cmd, "--config")+1]
	}
	registerCarol := func() {
		t.Helper()
		if err := e.store.SetAutheliaTOTP(t.Context(), must1(e.store.GetUserByName(t.Context(), "carol")).ID, ""); err != nil {
			t.Fatal(err)
		}
		if err := e.configs.SyncAutheliaTOTP(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	registerCarol()
	if got := configOf(); got != "storage user: /config/configuration.yml" {
		t.Errorf("without a client: %s", got)
	}

	var candidate string
	e.docker.onRun = func() {
		b, _ := os.ReadFile(filepath.Join(e.srv.Config.AutheliaSecrets(), "oidc-candidate.yml"))
		candidate = string(b)
	}
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	if got := configOf(); got != "validate-config --config: /config/configuration.yml,/secrets/oidc-candidate.yml" {
		t.Errorf("validation: %s", got)
	}
	if candidate != e.oidcSecrets() {
		t.Error("another second file was validated than the installed one")
	}
	if _, err := os.Stat(filepath.Join(e.srv.Config.AutheliaSecrets(), "oidc-candidate.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the candidate is left behind: %v", err)
	}
	registerCarol()
	if got := configOf(); got != "storage user: /config/configuration.yml,/secrets/oidc.yml" {
		t.Errorf("with a client: %s", got)
	}
	if r := owner.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if got := configOf(); got != "validate-config --config: /config/configuration.yml" {
		t.Errorf("validation without a client: %s", got)
	}
}

func must1[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Nobody reads the signing key, the HMAC secret or a Client secret; the hash of
// the latter is hidden wherever a configuration is shown.
func TestOIDCSecretsAreNeverShown(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, secret := mustCreateClient(t, owner, cloudClient(domain, nil))
	hmac, key := keysIn(t, e.oidcSecrets())
	keyLine := strings.Split(key, "\n")[5] // as it shows in any layout
	hash := e.autheliaFile()
	hash = hash[strings.Index(hash, "$pbkdf2-sha512$"):]
	hash = hash[:strings.IndexAny(hash, "'\"\n")]

	shown := map[string]string{"log": e.log.String()}
	for _, get := range []string{clientsPath, path, "/api/audit", "/api/settings", "/api/config/summary",
		"/api/config/components/authelia/current", "/api/config/components/authelia/history",
		fmt.Sprintf("/api/config/versions/%d", e.lastApplied(configmgr.Authelia))} {
		for _, name := range []string{testUser, "bob"} {
			r := e.signedIn(name).do("GET", get, nil)
			if r.Status != 200 {
				t.Fatalf("GET %s: %d %s", get, r.Status, r.Raw)
			}
			shown[name+" "+get] = string(r.Raw)
		}
	}
	r := owner.do("POST", "/api/config/components/authelia/preview", map[string]any{"override": "identity_providers: {oidc: {lifespans: {access_token: 2h}}}"})
	if r.Status != 200 || r.Body["valid"] != true || !strings.Contains(string(r.Raw), "access_token") {
		t.Fatalf("preview: %d %s", r.Status, r.Raw)
	}
	shown["preview"] = string(r.Raw)
	stored, err := e.configs.Content(must1(e.store.LastAppliedConfig(t.Context(), configmgr.Authelia)))
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range shown {
		for what, value := range map[string]string{"HMAC secret": hmac, "signing key": keyLine, "Client secret": secret, "hash": hash} {
			if strings.Contains(text, value) {
				t.Errorf("%s shows the %s", where, what)
			}
		}
	}
	for where, text := range map[string]string{"configuration.yml": e.autheliaFile(), "the sealed history": string(stored),
		"the database": e.readFile(filepath.Dir(e.srv.Config.DBPath()), "marineris.db") + e.readFile(filepath.Dir(e.srv.Config.DBPath()), "marineris.db-wal")} {
		for what, value := range map[string]string{"HMAC secret": hmac, "signing key": keyLine, "Client secret": secret} {
			if strings.Contains(text, value) {
				t.Errorf("%s holds the %s", where, what)
			}
		}
	}
	if cur := shown[testUser+" /api/config/components/authelia/current"]; !strings.Contains(cur, "client_secret: ••••redacted••••") {
		t.Errorf("the configuration shown: %s", cur)
	}
}

func TestOIDCClientInputIsChecked(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	mustCreateClient(t, owner, cloudClient(domain, nil))
	installed, restarts := e.autheliaFile(), e.restarts()
	many := []string{}
	for i := range 21 {
		many = append(many, fmt.Sprintf("https://app.example.com/%d", i))
	}
	for name, tc := range map[string]struct {
		changes map[string]any
		field   string
		why     string
	}{
		"ID taken":             {map[string]any{"name": "Other"}, "client_id", "already"},
		"ID with other case":   {map[string]any{"client_id": "NextCloud"}, "client_id", "lowercase"},
		"no ID":                {map[string]any{"client_id": ""}, "client_id", "2-64"},
		"no name":              {map[string]any{"client_id": "x1", "name": " "}, "name", "1-64"},
		"name with a line":     {map[string]any{"client_id": "x1", "name": "a\nb"}, "name", "1-64"},
		"unknown domain":       {map[string]any{"client_id": "x1", "domain_id": 99}, "domain_id", "domains"},
		"no Callback address":  {map[string]any{"client_id": "x1", "callback_addresses": []string{}}, "callback_addresses", "at least one"},
		"many":                 {map[string]any{"client_id": "x1", "callback_addresses": many}, "callback_addresses", "at most 20"},
		"wildcard":             {map[string]any{"client_id": "x1", "callback_addresses": []string{"https://ok.example.com/", "https://*.example.com/cb"}}, "callback_addresses", "wildcards"},
		"http":                 {map[string]any{"client_id": "x1", "callback_addresses": []string{"http://app.example.com/cb"}}, "callback_addresses", "must use https"},
		"a scheme browser run": {map[string]any{"client_id": "x1", "callback_addresses": []string{"javascript:alert(1)"}}, "callback_addresses", "javascript"},
	} {
		r := owner.do("POST", clientsPath, cloudClient(domain, tc.changes))
		details, _ := r.Body["details"].(map[string]any)
		if r.Status != 400 || details["field"] != tc.field || !strings.Contains(string(r.Raw), tc.why) {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	if len(owner.do("GET", clientsPath, nil).array()) != 1 || e.autheliaFile() != installed || e.restarts() != restarts {
		t.Error("a refused client changed something")
	}
	if r := e.signedIn("carol").do("GET", clientsPath, nil); r.Status != 403 || r.code() != "not_allowed" {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
}

// unhealthyWhen makes Authelia fail to start with some configurations. As the
// real one, it must never start with a client and no keys, nor the reverse.
func (e *env) unhealthyWhen(bad func(config string) bool) {
	e.configs.AutheliaHealth = func(context.Context) error {
		config := e.autheliaFile()
		if strings.Contains(config, "identity_providers") != (e.oidcSecrets() != "") {
			e.t.Error("Authelia started with a client and no keys, or the reverse")
		}
		if bad(config) {
			return errors.New("connection refused")
		}
		return nil
	}
}

func hasNextcloud(config string) bool { return strings.Contains(config, "nextcloud") }

func TestAFailedOIDCClientLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fail   func(*env)
		reason string
	}{
		"refused by Authelia": {func(e *env) { e.autheliaRefuses("identity_providers: oidc: no", "nextcloud") }, "identity_providers: oidc: no"},
		"unhealthy":           {func(e *env) { e.unhealthyWhen(hasNextcloud) }, "previous configuration restored"},
		"not stored": {func(e *env) {
			if _, err := e.openDB().Exec(`CREATE TRIGGER full BEFORE INSERT ON oidc_clients BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
				e.t.Fatal(err)
			}
		}, "internal error"},
	} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, first=%v", name, first), func(t *testing.T) {
				t.Parallel()
				e, owner, domain := oidcEnv(t)
				want := 0
				if !first {
					mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos", "name": "Photos"}))
					want = 1
				}
				config, second := e.autheliaFile(), e.oidcSecrets()
				tc.fail(e)
				r := owner.do("POST", clientsPath, cloudClient(domain, nil))
				if r.Status < 500 || !strings.Contains(string(r.Raw), tc.reason) || r.Body["client_secret"] != nil || strings.Contains(string(r.Raw), "compose.yml") {
					t.Errorf("answer: %d %s", r.Status, r.Raw)
				}
				if n := len(owner.do("GET", clientsPath, nil).array()); n != want {
					t.Errorf("%d clients", n)
				}
				if e.autheliaFile() != config || e.oidcSecrets() != second {
					t.Error("Authelia's files are not restored")
				}
				if log := e.audited("oidc_client.create", "%[3]s %[4]v"); log[0] != "Family cloud false" {
					t.Errorf("audit: %v", log)
				}
			})
		}
	}
}

func TestAFailedDeletionKeepsTheOIDCClient(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	config, second := e.autheliaFile(), e.oidcSecrets()
	e.unhealthyWhen(func(config string) bool { return !hasNextcloud(config) })
	if r := owner.do("DELETE", path, nil); r.Status != 502 {
		t.Errorf("delete: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", path, nil); r.Status != 200 || e.autheliaFile() != config || e.oidcSecrets() != second {
		t.Errorf("after a failed deletion: %d %s", r.Status, r.Raw)
	}
}

// A second file that was lost comes back with the next apply, though the
// configuration is the same.
func TestALostSigningKeyIsWrittenAgain(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	mustCreateClient(t, owner, cloudClient(domain, nil))
	second, restarts := e.oidcSecrets(), e.restarts()
	if err := os.WriteFile(filepath.Join(e.srv.Config.AutheliaSecrets(), "oidc.yml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.configs.ApplyAll(t.Context(), "system", "startup"); err != nil {
		t.Fatal(err)
	}
	if e.oidcSecrets() != second || e.restarts() != restarts+1 {
		t.Errorf("not repaired, %d restarts", e.restarts()-restarts)
	}
}

// Deleting a domain leaves its clients without one; a deletion that fails
// gives it back to them.
func TestDeletingTheDomainOfAnOIDCClient(t *testing.T) {
	t.Parallel()
	e, owner, _ := oidcEnv(t)
	r := owner.do("POST", "/api/domains", map[string]any{"name": "other.org"})
	domain := int64(r.Body["id"].(float64))
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	remove := func() resp { return owner.do("DELETE", fmt.Sprintf("/api/domains/%d", domain), nil) }

	// Without the domain, the portal has one address less.
	e.unhealthyWhen(func(config string) bool { return !strings.Contains(config, "auth.other.org") })
	if r := remove(); r.Status != 502 {
		t.Errorf("a deletion that fails: %d %s", r.Status, r.Raw)
	}
	if b := owner.do("GET", path, nil).Body; b["domain"] != "other.org" || b["domain_id"] != float64(domain) {
		t.Errorf("after a deletion that failed: %v", b)
	}
	e.unhealthyWhen(func(string) bool { return false })
	if r := remove(); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if b := owner.do("GET", path, nil).Body; b["domain"] != "" || b["domain_id"] != nil || b["issuer"] != "" || b["enabled"] != true {
		t.Errorf("after the deletion: %v", b)
	}
	if got := clientWarnings(owner.do("GET", path, nil)); !slices.Equal(got, []string{"no_domain []"}) {
		t.Errorf("warnings: %q", got)
	}
	if !hasNextcloud(e.autheliaFile()) {
		t.Error("the client is gone from Authelia")
	}
}

// A compose.yml older than 0.2.5 does not give Authelia the second file: a
// client is refused before anything is installed, with an Override or not, and
// sign-in goes on.
func TestAnOldComposeFileIsNamed(t *testing.T) {
	t.Parallel()
	for _, override := range []string{"", "theme: light"} {
		t.Run("Override "+override, func(t *testing.T) {
			t.Parallel()
			e, owner, domain := oidcEnv(t)
			if override != "" {
				mustSave(t, owner, override)
			}
			e.docker.autheliaCommand = []string{"/bin/sh", "-c", "exec /app/entrypoint.sh"}
			e.unhealthyWhen(hasNextcloud)
			config, restarts := e.autheliaFile(), e.restarts()
			// Every Administrator reads why: it quotes no Override.
			bob := e.signedIn("bob")
			r := bob.do("POST", clientsPath, cloudClient(domain, nil))
			if r.Status != 502 || !strings.Contains(string(r.Raw), "update compose.yml") {
				t.Errorf("%d %s", r.Status, r.Raw)
			}
			if n := len(owner.do("GET", clientsPath, nil).array()); n != 0 || e.autheliaFile() != config || e.oidcSecrets() != "" || e.restarts() != restarts {
				t.Errorf("%d clients, %d restarts, second file %q", n, e.restarts()-restarts, e.oidcSecrets())
			}
			if s := suspendedOf(t, owner); len(s) != 0 {
				t.Errorf("suspended: %v", s)
			}
			// What needs no second file still goes through.
			setPortalSubdomain(t, owner, "login")
			if !strings.Contains(e.autheliaFile(), "login.example.com") {
				t.Error("a change without a client did not reach Authelia")
			}
		})
	}
}

// Docker not describing Authelia's container is no reason to refuse a client.
func TestAnOIDCClientDoesNotNeedTheInspection(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	e.docker.inspectErr = errors.New("the daemon does not answer")
	mustCreateClient(t, owner, cloudClient(domain, nil))
	if !hasNextcloud(e.autheliaFile()) {
		t.Error("the client did not reach Authelia")
	}
}

// A restore brings back neither old clients nor the lack of new ones, also
// from a version of before 0.2.3, of which only the files are known.
func TestARestoreUsesThePresentOIDCClients(t *testing.T) {
	t.Parallel()
	for _, filesOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("files only: %v", filesOnly), func(t *testing.T) {
			t.Parallel()
			e, owner, domain := oidcEnv(t)
			without := e.lastApplied(configmgr.Authelia)
			path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
			with := e.lastApplied(configmgr.Authelia)
			restore := func(id int64) {
				t.Helper()
				if filesOnly {
					e.forgetInputs(id)
				}
				if r := owner.do("POST", fmt.Sprintf("/api/config/versions/%d/rollback", id), nil); r.Status != 200 {
					t.Fatalf("restore: %d %s", r.Status, r.Raw)
				}
			}
			restore(without)
			if !hasNextcloud(e.autheliaFile()) || e.oidcSecrets() == "" {
				t.Error("the restore removed a client")
			}
			if r := owner.do("DELETE", path, nil); r.Status != 200 {
				t.Fatalf("delete: %d %s", r.Status, r.Raw)
			}
			restore(with)
			if hasNextcloud(e.autheliaFile()) || e.oidcSecrets() != "" {
				t.Error("the restore brought back a deleted client")
			}
		})
	}
}

// Apps reach the portal through aliases of Caddy, one per portal host.
func TestCaddyAnswersToThePortalHostsOnTheAppsNetwork(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	const own = "marineris-caddy caddy"
	want := func(step, calls string) {
		t.Helper()
		if got := e.networkCalls(); got != calls {
			t.Errorf("%s:\n got  %q\n want %q", step, got, calls)
		}
	}
	moved := func(names string) string { return "leave marineris-caddy\njoin marineris-caddy as " + names }
	do := func(method, path string, body any) resp {
		t.Helper()
		r := owner.do(method, path, body)
		if r.Status != 200 {
			t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
		}
		return r
	}
	subdomain := func(sub string) {
		t.Helper()
		st := do("GET", "/api/settings", nil).Body
		delete(st, "setup_complete")
		st["auth_subdomain"] = sub
		do("PUT", "/api/settings", st)
	}

	other := do("POST", "/api/domains", map[string]any{"name": "other.org"})
	want("a domain without a client", "")
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	want("the first client", moved(own+" auth.example.com auth.other.org"))
	mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos"}))
	do("POST", "/api/config/apply", nil)
	want("nothing to change", "")
	do("DELETE", fmt.Sprintf("/api/domains/%v", other.Body["id"]), nil)
	want("a domain removed", moved(own+" auth.example.com"))

	// Names given by someone else stay, whatever they look like.
	e.docker.caddyAt.Aliases = append(e.docker.caddyAt.Aliases, "proxy.example.net")
	subdomain("login")
	want("another subdomain", moved(own+" proxy.example.net login.example.com"))

	// Docker fails once, then always: Caddy is not left alone.
	e.docker.failJoins = 1
	subdomain("auth")
	names := own + " proxy.example.net auth.example.com"
	want("a join that fails once", moved(names)+"\njoin marineris-caddy as "+names)
	e.docker.failJoins = -1
	subdomain("login")
	if got := e.networkCalls(); strings.Count(got, "join") < 2 || e.docker.caddyAt.Joined {
		t.Errorf("joins that fail: %s", got)
	}
	if !strings.Contains(e.log.String(), "could not rejoin the apps network") {
		t.Error("the failure is not in the log")
	}
	e.docker.failJoins = 0
	do("POST", "/api/config/apply", nil)
	want("the next apply", "join marineris-caddy as "+own+" proxy.example.net login.example.com")

	// Without a client, Caddy's network is left alone.
	do("DELETE", path, nil)
	for _, c := range do("GET", clientsPath, nil).array() {
		do("DELETE", fmt.Sprintf("%s/%v", clientsPath, c["id"]), nil)
	}
	subdomain("auth")
	want("without a client", "")
}

// Token lifetimes set in the Override reach Authelia while a client is enabled.
// Without one they are left out, the Override is not suspended, and they apply
// again with the next client.
func TestTokenLifetimesOutliveTheLastClient(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	const override = "theme: light\nidentity_providers: {oidc: {lifespans: {access_token: 2h, refresh_token: 1w}}}"
	check := func(when string, client bool) {
		t.Helper()
		doc := e.autheliaDoc()
		providers, _ := doc["identity_providers"].(map[string]any)
		oidc, _ := providers["oidc"].(map[string]any)
		want := "<nil>"
		if client {
			want = "map[access_token:2h refresh_token:1w]"
		}
		if got := fmt.Sprint(oidc["lifespans"]); got != want || (providers != nil) != client || doc["theme"] != "light" {
			t.Errorf("%s: lifespans %s, theme %v, identity_providers %v", when, got, doc["theme"], providers)
		}
		if (e.oidcSecrets() != "") != client {
			t.Errorf("%s: the second file does not follow the clients", when)
		}
		if s := suspendedOf(t, owner); len(s) != 0 {
			t.Errorf("%s: suspended: %v", when, s)
		}
		r := owner.do("POST", autheliaPreviewPath, map[string]any{"override": override})
		note, _ := r.Body["note"].(string)
		if r.Status != 200 || r.Body["valid"] != true || strings.Contains(note, "left out while no OIDC client is enabled") == client ||
			strings.Contains(fmt.Sprint(r.Body["diff"]), "access_token: 2h") != client {
			t.Errorf("%s: preview: %d %s", when, r.Status, r.Raw)
		}
	}
	mustSave(t, owner, override)
	check("without a client", false)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	check("with the first client", true)
	mustDo(t, owner, "POST", path+"/disable", nil)
	check("with the last client off", false)
	mustDo(t, owner, "POST", path+"/enable", nil)
	check("with it on again", true)
	if r := owner.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	check("after the last client", false)
	mustCreateClient(t, owner, cloudClient(domain, nil))
	check("with the next client", true)
	if r := owner.do("GET", autheliaOverridePath, nil); r.Body["text"] != override {
		t.Errorf("the Override changed: %s", r.Raw)
	}
}
