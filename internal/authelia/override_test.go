package authelia

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/golden"
)

// Every way we know to reach a setting that keeps the server secure.
func TestAutheliaOverrideRefusesWhatKeepsTheServerSecure(t *testing.T) {
	var refusals golden.Refusals
	withClient := input()
	withClient.Clients = []Client{oneClient(t)}
	for _, tc := range []struct{ override, key string }{
		// The spec's list.
		{"access_control: {default_policy: bypass}", "access_control.default_policy"},
		{"access_control: ~", "access_control"},
		{"authentication_backend: {refresh_interval: 1y}", "authentication_backend.refresh_interval"},
		{"session: {cookies: []}", "session.cookies"},
		{"session: {name: other}", "session.name"},
		{"session: {redis: {host: elsewhere}}", "session.redis"},
		{"storage: {local: {path: /tmp/db}}", "storage.local"},
		{"server: {address: 'tcp://:80/'}", "server.address"},
		{"identity_validation: {elevated_session: {skip_second_factor: true}}", "identity_validation.elevated_session"},
		{"identity_providers: {oidc: {hmac_secret: x}}", "identity_providers.oidc.hmac_secret"},
		{"duo_api: {integration_key: x}", "duo_api.integration_key"},
		{"definitions: {network: {password: [10.0.0.0/8]}}", "definitions.network.password"},
		{"definitions: {network: {a_file: [10.0.0.0/8]}}", "definitions.network.a_file"},
		{"totp: {disable: true}\nwebauthn: {disable: true}", "webauthn.disable"},

		// What the OIDC clients page decides, under every name Authelia reads.
		{"identity_providers: {oidc: {clients: [{client_id: a, public: true}]}}", "identity_providers.oidc.clients"},
		{"identity_providers: {oidc: {clients: []}}", "identity_providers.oidc.clients"},
		{"identity_providers: {oidc: {clients: ~}}", "identity_providers.oidc.clients"},
		{"identity_providers: {oidc: {authorization_policies: {a: {default_policy: two_factor}}}}", "identity_providers.oidc.authorization_policies"},
		{"identity_providers: {oidc: {claims_policies: {marineris: {id_token: [email]}}}}", "identity_providers.oidc.claims_policies.marineris"},
		{"identity_providers: {oidc: {jwks: [{key: x}]}}", "identity_providers.oidc.jwks"},
		{"identity_providers: {oidc: {jwks: []}}", "identity_providers.oidc.jwks"},
		{"identity_providers: {oidc: {issuer_private_key: x}}", "identity_providers.oidc.issuer_private_key"},
		{"identity_providers: {oidc: {issuer_certificate_chain: x}}", "identity_providers.oidc.issuer_certificate_chain"},
		{"identity_providers: {oidc: {enable_pkce_plain_challenge: true}}", "identity_providers.oidc.enable_pkce_plain_challenge"},
		{"identity_providers: {oidc: {enable_client_debug_messages: 1}}", "identity_providers.oidc.enable_client_debug_messages"},
		{"totp: &c {clients: []}\nidentity_providers: {oidc: {<<: *c}}", "identity_providers.oidc.clients"},
		{"identity_providers: {oidc.clients: []}", "identity_providers.oidc.clients"},
		{"identity_providers: {oidc: {Clients: []}}", "identity_providers.oidc.Clients"},
		{"identity_providers: [{oidc: {clients: []}}]", "identity_providers"},
		{"identity_providers: {oidc: [{clients: []}]}", "identity_providers.oidc"},

		// The same in blocks, the only YAML the demo reads.
		{"identity_providers:\n  oidc:\n    clients:", "identity_providers.oidc.clients"},
		{"identity_providers:\n  oidc:\n    clients: x", "identity_providers.oidc.clients"},
		{"identity_providers:\n  oidc:\n    authorization_policies:\n      a:\n        default_policy: two_factor", "identity_providers.oidc.authorization_policies"},
		{"identity_providers:\n  oidc:\n    claims_policies:\n      marineris:", "identity_providers.oidc.claims_policies.marineris"},
		{"identity_providers:\n  oidc:\n    hmac_secret: x", "identity_providers.oidc.hmac_secret"},
		{"identity_providers:\n  oidc:\n    jwks:", "identity_providers.oidc.jwks"},
		{"identity_providers:\n  oidc:\n    issuer_private_key: x", "identity_providers.oidc.issuer_private_key"},
		{"identity_providers:\n  oidc:\n    issuer_certificate_chain: x", "identity_providers.oidc.issuer_certificate_chain"},
		{"identity_providers:\n  oidc:\n    enable_pkce_plain_challenge: true", "identity_providers.oidc.enable_pkce_plain_challenge"},
		{"identity_providers:\n  oidc:\n    enable_pkce_plain_challenge: 'false'", "identity_providers.oidc.enable_pkce_plain_challenge"},
		{"identity_providers:\n  oidc:\n    enable_client_debug_messages: true", "identity_providers.oidc.enable_client_debug_messages"},
		{"identity_providers:\n  oidc:\n    enable_client_debug_messages:", "identity_providers.oidc.enable_client_debug_messages"},
		{"identity_providers:\n  oidc:\n    lifespans:\n      access_token: 2h\n    clients: x", "identity_providers.oidc.clients"},
		{"identity_providers:", "identity_providers"},
		{"identity_providers: x", "identity_providers"},
		{"identity_providers:\n  oidc: x", "identity_providers.oidc"},
		{"definitions:\n  network:\n    password: x", "definitions.network.password"},
		{"theme: light\nsession:\n  name: x\n  domain: y", "session.domain"},
		{"regulation:\n  max_retries: 0", "regulation.max_retries"},
		{"totp:\n  disable: true\nwebauthn:\n  disable: True", "webauthn.disable"},
		{"totp:\n  disable: yes", "totp.disable"},
		{"totp:\n  disable: 'true'", "totp.disable"},
		{"totp:\n  disable_reuse_security_policy: true", "totp.disable_reuse_security_policy"},
		{"totp:\n  skew: '2'", "totp.skew"},
		{"totp:\n  period: 86400", "totp.period"},
		{"totp:\n  allowed_periods: 30", "totp.allowed_periods"},
		{"totp:\n  Skew: 1", "totp.Skew"},
		{"totp:\n  skew: 1\n  skew: 500", ""},
		{"totp:\n  skew:", "totp.skew"},
		{"totp:", "totp"},
		{"totp: 5", "totp"},
		{"webauthn:\n  selection_criteria: required", "webauthn.selection_criteria"},
		{"webauthn:\n  selection_criteria:\n    user_verification: discouraged", "webauthn.selection_criteria.user_verification"},
		{"webauthn:\n  user_verification: discouraged", "webauthn.user_verification"},
		{"log:\n  level: debug", "log.level"},
		{"log:\n  file_path: /data/db.sqlite3", "log.file_path"},

		// The same goals by another path.
		{"regulation: {max_retries: 0}", "regulation.max_retries"},
		{"regulation: {modes: [ip]}", "regulation.modes"},
		{"password_policy: {standard: {min_length: 1}}", "password_policy.standard"},
		{"session: {inactivity: 1y}", "session.inactivity"},
		{"session: {remember_me_duration: 1y}", "session.remember_me_duration"},
		{"session: {same_site: none}", "session.same_site"},
		{"session: {domain: example.com}", "session.domain"},
		{"notifier: {smtp: {disable_require_tls: true}}", "notifier.smtp"},
		{"notifier: {disable_startup_check: false}", "notifier.disable_startup_check"},
		{"certificates_directory: /config", "certificates_directory"},
		{"telemetry: {metrics: {enabled: true}}", "telemetry.metrics"},
		{"log: {file_path: /data/db.sqlite3}", "log.file_path"},
		{"log: {level: debug}", "log.level"},
		{"log: {level: trace}", "log.level"},
		{"log: {level: ~}", "log.level"},
		{"totp: {disable_reuse_security_policy: true}", "totp.disable_reuse_security_policy"},
		{"totp: {disable_reuse_security_policy: 'true'}", "totp.disable_reuse_security_policy"},
		{"totp: {skew: 3}", "totp.skew"},
		{"totp: {skew: '500'}", "totp.skew"},
		{"totp: {period: 86400}", "totp.period"},
		{"totp: {allowed_periods: [30, 86400]}", "totp.allowed_periods"},
		{"webauthn: {selection_criteria: {user_verification: discouraged}}", "webauthn.selection_criteria.user_verification"},
		{"webauthn: {selection_criteria: {user_verification: ''}}", "webauthn.selection_criteria.user_verification"},
		{"webauthn: {user_verification: discouraged}", "webauthn.user_verification"},

		// Unknown to Authelia, or old names it still maps to refused keys.
		{"anchors: &a {skew: 2}\ntotp: *a", "anchors"},
		{"jwt_secret: x", "jwt_secret"},
		{"host: 0.0.0.0", "host"},
		{"port: 80", "port"},
		{"tls_key: x", "tls_key"},
		{"tls_cert: x", "tls_cert"},
		{"log_level: debug", "log_level"},
		{"default_redirection_url: 'https://evil.example'", "default_redirection_url"},

		// Ways around a check on the text or on exact names.
		{"theme: &t light\nsession: {name: *t}", "session.name"},
		{"totp: &t {name: x}\nsession: {<<: *t}", "session.name"},
		{"theme: light\n<<: {regulation: {max_retries: 0}}", "regulation.max_retries"},
		{"session.name: x", "session.name"},
		{"totp: {a.skew: 5}", "totp.a.skew"},
		{"Session: {name: x}", "Session"},
		{"\u017fession: {name: x}", "\u017fession"},
		{"totp: {Skew: 500}", "totp.Skew"},
		{"\"session \": {name: x}", "session "},
		{"totp: ~", "totp"},
		{"webauthn: []", "webauthn"},
		{"totp: {disable: 'true'}", "totp.disable"},
		{"totp: {disable: 1}", "totp.disable"},
		{"theme: light\ntheme: dark", ""},
		{"theme: light\n---\nregulation: {max_retries: 0}", ""},
		{"totp: {1: x}", "totp"},
		{"theme: *nothing", ""},
		{"- theme", ""},
		{"theme: [", ""},
		{"# nothing", ""},
		{"{}", ""},
		{" \n", ""},
		{"", ""},
		{"theme: " + strings.Repeat("x", 64<<10), ""},
	} {
		cfg, err := RenderOverridden(input(), tc.override)
		var oe *OverrideError
		if !errors.As(err, &oe) || oe.Key != tc.key || oe.Reason == "" || cfg != nil {
			t.Errorf("%.80q: %v", tc.override, err)
		}
		if _, with := RenderOverridden(withClient, tc.override); fmt.Sprint(with) != fmt.Sprint(err) {
			t.Errorf("%.80q: %v with an OIDC client, %v without", tc.override, with, err)
		}
		refusals.Add(tc.override, err)
	}
	refusals.Compare(t, "testdata/override-refusals.golden.json")
}

// Whatever is accepted leaves Marineris's own sections as generated, and what
// the OIDC clients page decides.
func FuzzOverrideLeavesProtectedSectionsAlone(f *testing.F) {
	for _, seed := range []string{"theme: light", "totp: {skew: 2}", "session.name: x", "Session: {name: x}", "totp: &t {name: x}\n<<: {session: *t}", "a: &a [1]\nb: *a",
		"identity_providers: {oidc: {lifespans: {access_token: 2h}}}", "identity_providers: {oidc: {clients: []}}", "identity_providers: {oidc: ~}"} {
		f.Add(seed)
	}
	withClient := input()
	withClient.Clients = []Client{{ID: "cloud", Name: "Cloud", SecretHash: hashPrefix, SecretMethod: SecretMethods[0], PKCE: true, Callbacks: []string{"https://cloud.example.com/cb"}}}
	parse := func(cfg []byte) map[string]any {
		var doc map[string]any
		if err := yaml.Unmarshal(cfg, &doc); err != nil {
			f.Fatal(err)
		}
		return doc
	}
	oidcOf := func(doc map[string]any) map[string]any {
		providers, _ := doc["identity_providers"].(map[string]any)
		oidc, _ := providers["oidc"].(map[string]any)
		return oidc
	}
	f.Fuzz(func(t *testing.T, override string) {
		for _, in := range []Input{input(), withClient} {
			plain, _, err := Render(in)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := RenderOverridden(in, override)
			if err != nil {
				continue
			}
			got, want := parse(cfg), parse(plain)
			for key := range got {
				if refusedKeys[strings.ToLower(key)] != "" && fmt.Sprint(got[key]) != fmt.Sprint(want[key]) || strings.Contains(key, ".") {
					t.Errorf("%q changed %s: %v", override, key, got[key])
				}
			}
			oidc := oidcOf(got)
			if len(in.Clients) == 0 && oidc != nil {
				t.Errorf("%q: an oidc section without a client: %v", override, oidc)
			}
			if fmt.Sprint(oidc["clients"]) != fmt.Sprint(oidcOf(want)["clients"]) {
				t.Errorf("%q changed the clients: %v", override, oidc["clients"])
			}
			for _, key := range []string{"authorization_policies", "hmac_secret", "jwks", "issuer_private_key", "issuer_certificate_chain"} {
				if oidc[key] != nil {
					t.Errorf("%q set %s", override, key)
				}
			}
		}
	})
}

// Authelia refuses an oidc section without clients: the Override's is left out
// then, with a note, and the rest still applies.
func TestTheOIDCPartOfAnOverrideNeedsAClient(t *testing.T) {
	withClient := input()
	withClient.Clients = []Client{oneClient(t)}
	const lifetimes = "identity_providers: {oidc: {lifespans: {access_token: 2h}, enable_pkce_plain_challenge: false}}"
	for _, tc := range []struct {
		name, override string
		in             Input
		same           bool // as without the Override
		noted          bool
		want           string
	}{
		{"no client", lifetimes, input(), true, true, ""},
		{"no client, and more", lifetimes + "\ntheme: light", input(), false, true, "theme: light"},
		{"a client", lifetimes, withClient, false, false, "access_token: 2h"},
		{"nothing in it, no client", "identity_providers: {oidc: ~}", input(), true, false, ""},
		{"nothing in it, a client", "identity_providers: {oidc: ~}", withClient, true, false, ""},
		{"an empty section", "identity_providers: {}", input(), true, false, ""},
	} {
		plain, _, err := Render(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := RenderOverridden(tc.in, tc.override)
		if err != nil || bytes.Equal(cfg, plain) != tc.same || !strings.Contains(string(cfg), tc.want) {
			t.Errorf("%s: %v\n%s", tc.name, err, cfg)
		}
		if len(tc.in.Clients) == 0 && strings.Contains(string(cfg), "identity_providers") {
			t.Errorf("%s: an oidc section without a client:\n%s", tc.name, cfg)
		}
		if note := OverrideNote(tc.in, tc.override); (note != "") != tc.noted {
			t.Errorf("%s: note %q", tc.name, note)
		}
	}
}

func TestAutheliaOverrideIsMergedIntoTheGeneratedConfiguration(t *testing.T) {
	cfg, err := RenderOverridden(input(), `
theme: light
totp: {disable: true, skew: 2, period: 60, allowed_periods: [30, 60], disable_reuse_security_policy: false}
webauthn: {enable_passkey_login: false, selection_criteria: {user_verification: required}}
log: {level: warn}
definitions: {network: {home: [192.168.1.0/24]}}
`)
	if err != nil {
		t.Fatal(err)
	}
	plain, _, err := Render(input())
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := errors.Join(yaml.Unmarshal(cfg, &got), yaml.Unmarshal(plain, &want)); err != nil {
		t.Fatal(err)
	}
	for section, values := range map[string]string{
		"totp":        "map[algorithm:SHA1 allowed_periods:[30 60] digits:6 disable:true disable_reuse_security_policy:false issuer:Marineris period:60 skew:2]",
		"definitions": "map[network:map[home:[192.168.1.0/24]]]",
		"theme":       "light",
		"log":         "map[format:json level:warn]",
	} {
		if fmt.Sprint(got[section]) != values {
			t.Errorf("%s: %v", section, got[section])
		}
	}
	wa := got["webauthn"].(map[string]any)
	if wa["enable_passkey_login"] != false || fmt.Sprint(wa["selection_criteria"]) != "map[discoverability:required user_verification:required]" {
		t.Errorf("webauthn: %v", wa)
	}
	// Everything else as generated.
	for _, section := range []string{"theme", "totp", "webauthn", "log", "definitions"} {
		delete(got, section)
		delete(want, section)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the rest changed:\n%v\nwas:\n%v", got, want)
	}
}
