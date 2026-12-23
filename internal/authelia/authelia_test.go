package authelia

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/store"
)

func input() Input {
	st := store.DefaultSettings()
	return Input{
		Settings: st,
		Domains:  []string{"friend.org", "example.com"},
		Protected: []Resource{
			{Host: "media.example.com"}, {Host: "marineris.example.com", Restricted: true, Subjects: []string{"group:admins"}}, {Host: "media.example.com"},
		},
		Users: []User{{
			Username:     "admin",
			Email:        "ops@example.com",
			PasswordHash: "$argon2id$v=19$m=65536,t=3,p=4$7HaZUTElEKhzWhfeyxxt0w$T4isZDdylQMx/ZZO5CmOPmqFw2Ak6II5wAxIq9BcZNU",
			Groups:       []string{"admins"},
		}},
	}
}

func TestRenderSecureDefaults(t *testing.T) {
	cfg, users, err := Render(input())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(cfg, &doc); err != nil {
		t.Fatal(err)
	}
	ac := doc["access_control"].(map[string]any)
	if ac["default_policy"] != "deny" {
		t.Fatal("default policy must be deny")
	}
	rules := ac["rules"].([]any)
	if len(rules) != 3 {
		t.Fatalf("want admins-allow, deny and two_factor rules, got %v", rules)
	}
	for _, r := range rules {
		if r.(map[string]any)["policy"] == "bypass" || r.(map[string]any)["policy"] == "one_factor" {
			t.Fatalf("weak rule %v", r)
		}
	}
	// Sessions in Valkey (they survive Authelia's restarts); its password
	// comes from a file, like the other secrets.
	sess := doc["session"].(map[string]any)["redis"].(map[string]any)
	if sess["host"] != SessionStoreHost || sess["port"] != 6379 || sess["password"] != nil {
		t.Fatalf("session store: %v", sess)
	}
	if !strings.Contains(string(cfg), "enable_passkey_login: true") {
		t.Fatal("passkey login not enabled")
	}
	for _, secret := range []string{"jwt_secret", "encryption_key", "secret:"} {
		if strings.Contains(string(cfg), secret) {
			t.Fatalf("secret %q rendered into config; it must come from *_FILE env", secret)
		}
	}
	if !strings.Contains(string(cfg), "authelia_url: https://auth.example.com") || !strings.Contains(string(cfg), "authelia_url: https://auth.friend.org") {
		t.Fatal("session cookies missing")
	}
	if !strings.Contains(string(users), "admin:") || !strings.Contains(string(users), "$argon2id$") {
		t.Fatal("users file incomplete")
	}
}

// Authelia re-reads a User on every request, so disabling them or changing
// their Groups takes effect on their next request, open session included.
func TestRenderRefreshesUsersOnEveryRequest(t *testing.T) {
	in := input()
	in.Users = append(in.Users, User{Username: "carol", DisplayName: "Carol", Email: "c@example.com",
		PasswordHash: in.Users[0].PasswordHash, Groups: []string{"family"}, Disabled: true})
	cfg, users, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Backend struct {
			RefreshInterval string `yaml:"refresh_interval"`
		} `yaml:"authentication_backend"`
	}
	if err := yaml.Unmarshal(cfg, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Backend.RefreshInterval != "always" {
		t.Fatalf("refresh_interval = %q", doc.Backend.RefreshInterval)
	}
	var u struct {
		Users map[string]struct {
			Disabled bool     `yaml:"disabled"`
			Groups   []string `yaml:"groups"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(users, &u); err != nil {
		t.Fatal(err)
	}
	if c := u.Users["carol"]; !c.Disabled || len(c.Groups) != 1 || c.Groups[0] != "family" {
		t.Fatalf("carol: %+v", c)
	}
	if u.Users["admin"].Disabled {
		t.Fatal("admin rendered disabled")
	}
}

func TestRenderPlaceholderBeforeSetup(t *testing.T) {
	in := input()
	in.Domains, in.Protected, in.Users = nil, nil, nil
	cfg, _, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), PlaceholderDomain) {
		t.Fatal("placeholder cookie domain missing")
	}
	_, users, _ := Render(in)
	var doc struct {
		Users map[string]struct {
			Disabled bool   `yaml:"disabled"`
			Password string `yaml:"password"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(users, &doc); err != nil {
		t.Fatal(err)
	}
	p, ok := doc.Users[PlaceholderUser]
	if len(doc.Users) != 1 || !ok || !p.Disabled {
		t.Fatalf("expected exactly one disabled placeholder user, got %+v", doc.Users)
	}
}

func TestRenderRejectsInjection(t *testing.T) {
	for _, mut := range []func(*Input){
		func(in *Input) { in.Domains = []string{"example.com\npolicy: bypass"} },
		func(in *Input) { in.Protected = []Resource{{Host: "*.example.com"}} },
		func(in *Input) { in.Protected = []Resource{{Host: "a.example.com", PathPrefix: "/x$|.*"}} },
		func(in *Input) {
			in.Protected = []Resource{{Host: "a.example.com", Restricted: true, Subjects: []string{"group:a b"}}}
		},
		func(in *Input) { in.Users[0].PasswordHash = "" },
		func(in *Input) { in.Settings.AuthSubdomain = "a b" },
	} {
		in := input()
		mut(&in)
		if _, _, err := Render(in); err == nil {
			t.Error("invalid input accepted")
		}
	}
}

// TestSubjectsUseTheNameValidators: an Allow-list subject is a Group or a
// User whose name passes the same validator as when it was created; the
// built-in Groups are subjects too.
func TestSubjectsUseTheNameValidators(t *testing.T) {
	for sub, ok := range map[string]bool{
		"group:admins":                    true,
		"group:proxy-admins":              true,
		"group:family":                    true,
		"user:lea":                        true,
		"user:jean.dupont":                true,
		"group:Family":                    false, // Group names are lowercase
		"group:a":                         false, // too short
		"group:a.b":                       false, // '.' is not allowed in a Group name
		"user:Lea":                        false, // Usernames are lowercase
		"user:lea@home":                   false,
		"user:" + strings.Repeat("a", 33): false,
		"lea":                             false,
		"role:admins":                     false,
	} {
		in := input()
		in.Protected = []Resource{{Host: "a.example.com", Restricted: true, Subjects: []string{sub}}}
		_, _, err := Render(in)
		if (err == nil) != ok {
			t.Errorf("subject %q: accepted=%v, want %v (err %v)", sub, err == nil, ok, err)
		}
	}
}

// TestRestrictedRules checks rule order: specific paths before whole hosts,
// and a Restricted resource denies everyone outside its Allow-list before a
// broader two-factor rule of the same host can let them in; an empty
// Allow-list leaves only the deny rule.
func TestRestrictedRules(t *testing.T) {
	in := input()
	in.Protected = []Resource{
		{Host: "apps.example.com"},
		{Host: "apps.example.com", PathPrefix: "/admin", Restricted: true, Subjects: []string{"group:admins"}},
		{Host: "apps.example.com", PathPrefix: "/admin/public"},
		{Host: "ops.example.com", Restricted: true, Subjects: []string{"group:admins", "group:family", "user:lea"}},
		{Host: "ops.example.com"}, // the stricter duplicate wins
		{Host: "void.example.com", Restricted: true},
	}
	cfg, _, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		AccessControl struct {
			Rules []struct {
				Domain    []string `yaml:"domain"`
				Resources []string `yaml:"resources"`
				Subject   []string `yaml:"subject"`
				Policy    string   `yaml:"policy"`
			} `yaml:"rules"`
		} `yaml:"access_control"`
	}
	if err := yaml.Unmarshal(cfg, &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range doc.AccessControl.Rules {
		got = append(got, strings.Join(r.Domain, ",")+" "+strings.Join(r.Resources, ",")+" "+strings.Join(r.Subject, ",")+" "+r.Policy)
	}
	want := []string{
		`apps.example.com ^/admin/public([/?#].*)?$  two_factor`,
		`apps.example.com ^/admin([/?#].*)?$ group:admins two_factor`,
		`apps.example.com ^/admin([/?#].*)?$  deny`,
		`apps.example.com   two_factor`,
		`ops.example.com  group:admins,group:family,user:lea two_factor`,
		`ops.example.com   deny`,
		`void.example.com   deny`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// While the Hub is open, one rule comes before the web interface's own; the
// rest of the configuration does not change.
func TestAnOpenHubAddsOneRuleBeforeTheWebInterfaces(t *testing.T) {
	const host = "marineris.example.com"
	render := func(open bool) string {
		in := input()
		in.Protected = []Resource{{Host: "media.example.com"}, {Host: host, OpenHub: open}, {Host: "apps.example.com"}}
		cfg, _, err := Render(in)
		if err != nil {
			t.Fatal(err)
		}
		return string(cfg)
	}
	const rule = `        - domain:
            - marineris.example.com
          methods:
            - GET
            - HEAD
          policy: bypass
          resources:
            - ^/(\?.*)?$
            - ^/assets/[A-Za-z0-9_-]+\.(css|js)$
            - ^/branding/(theme\.json|favicon-32\.png|icon-192\.png|background\.webp|wordmark\.svg)$
            - ^/api/visitors/hub$
            - ^/api/visitors/icons/[0-9]+/image(\?.*)?$
            - ^/api/visitors/brand/(favicon|logo|background)(\?.*)?$
`
	const own = "        - domain:\n            - " + host + "\n          policy: two_factor\n"
	open, closed := render(true), render(false)
	if !strings.Contains(open, rule+own) {
		t.Errorf("open:\n%s\nwant, before the two-factor rule:\n%s", open, rule)
	}
	if strings.Replace(open, rule, "", 1) != closed || strings.Contains(closed, "bypass") {
		t.Errorf("closed:\n%s", closed)
	}
}

// TestAutheliaValidateConfig runs the real `authelia validate-config` in
// Docker when MARINERIS_TEST_DOCKER=1 (CI integration job).
func TestAutheliaValidateConfig(t *testing.T) {
	if os.Getenv("MARINERIS_TEST_DOCKER") != "1" {
		t.Skip("MARINERIS_TEST_DOCKER not set")
	}
	image := os.Getenv("MARINERIS_AUTHELIA_IMAGE")
	if image == "" {
		image = "authelia/authelia:4.39"
	}
	// The other form of every setting: "remember me" on, a minimum score.
	tuned := input()
	tuned.Settings.Authelia.RememberMe = 7 * day
	tuned.Settings.Authelia.PasswordMinScore = 3
	withEmail := func(security string, port int) Input {
		in := input()
		in.Settings.Email = &store.ServerEmail{Host: "smtp.example.com", Port: port, Security: security,
			Username: "server@example.com", Sender: `"Marineris" <server@example.com>`}
		return in
	}
	withClient := input()
	secret, hash, err := NewClientSecret()
	if err != nil || secret == "" {
		t.Fatal(err)
	}
	withClient.Clients = []Client{{ID: "nextcloud", Name: "Family cloud (home)", SecretHash: hash, SecretMethod: SecretMethods[0], PKCE: true,
		Callbacks: []string{"https://cloud.example.com/apps/user_oidc/code?a=b%20c", "http://localhost:8080/", "app.cloud:///callback"}},
		// A dot separates the keys of Authelia's configuration.
		{ID: "photos.example.com", Name: "Photos", SecretHash: hash, SecretMethod: SecretMethods[0], PKCE: true,
			Callbacks: []string{"https://photos.example.com/cb"}, Restricted: true, Subjects: []string{"group:family", "user:lea"}},
		{ID: "nobody", Name: "Nobody", SecretHash: hash, SecretMethod: SecretMethods[0], PKCE: true,
			Callbacks: []string{"https://nobody.example.com/cb"}, Restricted: true}}
	openHub := input()
	openHub.Protected = []Resource{{Host: "marineris.example.com", OpenHub: true}}
	// Each option, on its own and all of them.
	base := withClient.Clients[0]
	withOptions := input()
	for id, change := range map[string]func(*Client){
		"no-pkce": func(c *Client) { c.PKCE = false },
		"claims":  func(c *Client) { c.IDTokenClaims = true },
		"refresh": func(c *Client) { c.RefreshTokens = true },
		"post":    func(c *Client) { c.SecretMethod = "client_secret_post" },
		"public":  func(c *Client) { c.Public, c.SecretHash, c.SecretMethod = true, "", "" },
		"all": func(c *Client) {
			c.PKCE, c.IDTokenClaims, c.RefreshTokens, c.SecretMethod = false, true, true, "client_secret_post"
		},
		"all-open": func(c *Client) {
			c.Public, c.SecretHash, c.SecretMethod, c.IDTokenClaims, c.RefreshTokens = true, "", "", true, true
		},
	} {
		c := base
		c.ID = id
		change(&c)
		withOptions.Clients = append(withOptions.Clients, c)
	}
	// What an Override may set.
	const override = `theme: auto
default_2fa_method: totp
totp: {issuer: Olympus, skew: 2, period: 60, allowed_periods: [30, 60], secret_size: 40}
webauthn: {timeout: 2m, selection_criteria: {user_verification: required}, filtering: {prohibit_backup_eligibility: true}}
log: {level: warn, format: text}
ntp: {max_desync: 5s}
privacy_policy: {enabled: true, policy_url: 'https://example.com/privacy'}
definitions: {network: {home: [192.168.1.0/24]}}
`
	const oidcOverride = `identity_providers:
  oidc:
    lifespans: {access_token: 2h, refresh_token: 1w, custom: {long: {id_token: 3h}}}
    enable_pkce_plain_challenge: false
    minimum_parameter_entropy: 16
    cors: {endpoints: [token, userinfo], allowed_origins_from_client_redirect_uris: true}
`
	for name, in := range map[string]Input{
		"configured": input(), "overridden": input(), "tuned": tuned, "open Hub": openHub, "placeholder": {Settings: store.DefaultSettings()},
		"email over TLS": withEmail(store.EmailTLS, 465), "email over STARTTLS": withEmail(store.EmailSTARTTLS, 587),
		"OIDC client": withClient, "OIDC client, overridden": withClient, "OIDC clients with options": withOptions, "OIDC part without a client": input(),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg, users, err := Render(in)
			switch name {
			case "overridden":
				cfg, err = RenderOverridden(in, override)
			case "OIDC client, overridden", "OIDC part without a client":
				cfg, err = RenderOverridden(in, oidcOverride)
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(dir, "configuration.yml"), cfg, 0o644)
			_ = os.WriteFile(filepath.Join(dir, "users_database.yml"), users, 0o644)
			// Marineris writes the portal's logo and favicon here (asset_path).
			_ = os.Mkdir(filepath.Join(dir, "assets"), 0o755)
			sec := filepath.Join(dir, "secrets")
			_ = os.Mkdir(sec, 0o755)
			for _, f := range []string{"jwt", "session", "storage", SessionStorePasswordFile, SMTPPasswordFile} {
				_ = os.WriteFile(filepath.Join(sec, f), []byte(strings.Repeat("x", 64)), 0o644)
			}
			second := ""
			if UsesOIDC(cfg) {
				keys, err := NewOIDCKeys()
				if err != nil {
					t.Fatal(err)
				}
				file, err := RenderOIDCKeys(keys)
				if err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(sec, OIDCFile), file, 0o644)
				second = "/secrets/" + OIDCFile
			}
			args := []string{"run", "--rm", "-v", dir + ":/config:ro", "-v", sec + ":/secrets:ro"}
			if in.Settings.Email != nil {
				args = append(args, "-e", SMTPPasswordEnv("/secrets"))
			}
			out, err := exec.Command("docker", append(args, append(EnvArgs("/secrets"), image, "authelia", "validate-config", "--config", ConfigFiles("/config/configuration.yml", second))...)...).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "without errors") {
				t.Fatalf("authelia rejected config: %v\n%s\n%s", err, out, cfg)
			}
		})
	}
}

// The default settings render exactly what 0.2.2 did, when these values were
// hard-coded (testdata/*-0.2.2.yml were rendered by its code), except for
// authentication_backend.password_change, added on purpose since.
func TestDefaultsRenderAsBeforeTheyCouldBeEdited(t *testing.T) {
	for name, in := range map[string]Input{"configured": input(), "placeholder": {Settings: store.DefaultSettings()}} {
		cfg, _, err := Render(in)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + name + "-0.2.2.yml")
		if err != nil {
			t.Fatal(err)
		}
		if string(cfg) != string(want) {
			t.Errorf("%s changed:\n%s", name, cfg)
		}
	}
}
