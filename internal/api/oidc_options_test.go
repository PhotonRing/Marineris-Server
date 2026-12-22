package api

import (
	"fmt"
	"strings"
	"testing"
)

// renderedClient is what Authelia is given about the only client, and the
// claims policies next to it.
func (e *env) renderedClient() (client map[string]any, policies string) {
	e.t.Helper()
	providers, _ := e.autheliaDoc()["identity_providers"].(map[string]any)
	oidc, _ := providers["oidc"].(map[string]any)
	clients, _ := oidc["clients"].([]any)
	if len(clients) != 1 {
		e.t.Fatalf("%d clients", len(clients))
	}
	return clients[0].(map[string]any), fmt.Sprint(oidc["claims_policies"])
}

const (
	noPolicy     = "<nil>"
	claimsPolicy = "map[marineris:map[id_token:[name preferred_username email email_verified groups]]]"
)

// options picks what the options decide of a client.
func options(client map[string]any) string {
	var out []string
	for _, k := range []string{"public", "require_pkce", "pkce_challenge_method", "token_endpoint_auth_method", "claims_policy", "scopes", "grant_types"} {
		out = append(out, fmt.Sprint(client[k]))
	}
	return strings.Join(out, " ")
}

func TestEachOptionOfAnOIDCClientReachesAuthelia(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, secret := mustCreateClient(t, owner, cloudClient(domain, nil))
	const plain = "[openid profile email groups] [authorization_code]"
	usual := "false true S256 client_secret_basic <nil> " + plain
	check := func(when, want, policies string) {
		t.Helper()
		c, p := e.renderedClient()
		if got := options(c); got != want || p != policies {
			t.Errorf("%s:\n got  %s, %s\n want %s, %s", when, got, p, want, policies)
		}
		if !hashOf(t, c["client_secret"].(string), secret) {
			t.Errorf("%s: another secret", when)
		}
	}
	check("by default", usual, noPolicy)
	if b := mustDo(t, owner, "GET", path, nil).Body; b["public"] != false || b["pkce"] != true || b["id_token_claims"] != false || b["refresh_tokens"] != false || b["secret_method"] != "client_secret_basic" {
		t.Errorf("read: %v", b)
	}

	for _, tc := range []struct {
		option         string
		on, off        any
		want, policies string
		audit          string
	}{
		// With a challenge method, Authelia would require PKCE all the same.
		{"pkce", false, true, "false false <nil> client_secret_basic <nil> " + plain, noPolicy, "PKCE: on → off"},
		{"id_token_claims", true, false, "false true S256 client_secret_basic marineris " + plain, claimsPolicy, "claims in the ID token: off → on"},
		{"refresh_tokens", true, false, "false true S256 client_secret_basic <nil> [openid profile email groups offline_access] [authorization_code refresh_token]", noPolicy, "refresh tokens: off → on"},
		{"secret_method", "client_secret_post", "client_secret_basic", "false true S256 client_secret_post <nil> " + plain, noPolicy, "secret sent with: client_secret_basic → client_secret_post"},
	} {
		body := map[string]any{"name": "Family cloud", "domain_id": domain, tc.option: tc.on}
		if got := mustDo(t, owner, "PUT", path, body).Body; got[tc.option] != tc.on {
			t.Errorf("%s: answer %v", tc.option, got)
		}
		check(tc.option, tc.want, tc.policies)
		if got, want := e.lastClientAudit(), testUser+" oidc_client.update Family cloud true client ID nextcloud; "+tc.audit; got != want {
			t.Errorf("audit:\n got  %s\n want %s", got, want)
		}
		// Left out, it stays.
		delete(body, tc.option)
		mustDo(t, owner, "PUT", path, body)
		check(tc.option+" left out", tc.want, tc.policies)
		body[tc.option] = tc.off
		mustDo(t, owner, "PUT", path, body)
		check(tc.option+" as before", usual, noPolicy)
	}
}

func TestAnOIDCClientIsCreatedWithOptions(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	_, secret := mustCreateClient(t, owner, cloudClient(domain, map[string]any{
		"pkce": false, "id_token_claims": true, "refresh_tokens": true, "secret_method": "client_secret_post",
	}))
	c, policies := e.renderedClient()
	if got, want := options(c), "false false <nil> client_secret_post marineris [openid profile email groups offline_access] [authorization_code refresh_token]"; got != want || policies != claimsPolicy {
		t.Errorf("Authelia is given\n %s, %s\nwant\n %s", got, policies, want)
	}
	if !hashOf(t, c["client_secret"].(string), secret) {
		t.Error("the hash is not that of the secret")
	}
	want := "PKCE: off; claims in the ID token: on; refresh tokens: on; secret sent with: client_secret_post"
	if got := e.lastClientAudit(); !strings.HasSuffix(got, "app.cloud:///callback; access: any User; "+want) {
		t.Errorf("audit: %s", got)
	}
}

// A Public client never has a secret, and always uses PKCE, whatever the
// API is sent.
func TestAPublicClientHasNoSecretAndAlwaysUsesPKCE(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	r := owner.do("POST", clientsPath, cloudClient(domain, map[string]any{"public": true, "pkce": false, "secret_method": "client_secret_post"}))
	if _, has := r.Body["client_secret"]; r.Status != 200 || has || r.Body["public"] != true || r.Body["pkce"] != true || r.Body["secret_method"] != "" {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	path := fmt.Sprintf("%s/%v", clientsPath, r.Body["id"])
	if got := e.lastClientAudit(); !strings.HasSuffix(got, "client ID nextcloud; Public client; domain example.com; Callback addresses: https://cloud.example.com/apps/user_oidc/code, app.cloud:///callback; access: any User") {
		t.Errorf("audit: %s", got)
	}
	check := func(when string) {
		t.Helper()
		c, _ := e.renderedClient()
		if got := options(c); got != "true true S256 none <nil> [openid profile email groups] [authorization_code]" || c["client_secret"] != nil {
			t.Errorf("%s: Authelia is given %v", when, c)
		}
	}
	check("created")

	got := mustDo(t, owner, "PUT", path, map[string]any{"name": "Family cloud", "domain_id": domain, "pkce": false, "secret_method": "client_secret_basic"}).Body
	if got["pkce"] != true || got["secret_method"] != "" {
		t.Errorf("update: %v", got)
	}
	check("updated")
	config, entries := e.autheliaFile(), len(e.audited("oidc_client.", "%[2]s"))
	if r := owner.do("POST", path+"/secret", nil); r.Status != 409 || r.code() != "public_client" || r.Body["client_secret"] != nil {
		t.Errorf("replace the secret: %d %s", r.Status, r.Raw)
	}
	if e.autheliaFile() != config || len(e.audited("oidc_client.", "%[2]s")) != entries {
		t.Error("a refused replacement changed something")
	}

	// The other options are its own to choose.
	mustDo(t, owner, "PUT", path, map[string]any{"name": "Family cloud", "domain_id": domain, "id_token_claims": true, "refresh_tokens": true})
	c, policies := e.renderedClient()
	if got := options(c); got != "true true S256 none marineris [openid profile email groups offline_access] [authorization_code refresh_token]" || policies != claimsPolicy {
		t.Errorf("with options: %s, %s", got, policies)
	}
}

func TestAnUnknownWayToSendTheSecretIsRefused(t *testing.T) {
	t.Parallel()
	_, owner, domain := oidcEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	for _, method := range []string{"", "none", "client_secret_jwt"} {
		for _, r := range []resp{
			owner.do("POST", clientsPath, cloudClient(domain, map[string]any{"client_id": "x1", "secret_method": method})),
			owner.do("PUT", path, map[string]any{"name": "Cloud", "domain_id": domain, "secret_method": method}),
		} {
			if details, _ := r.Body["details"].(map[string]any); r.Status != 400 || details["field"] != "secret_method" {
				t.Errorf("%q: %d %s", method, r.Status, r.Raw)
			}
		}
	}
}
