package api

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// changed makes a request that must succeed, and returns its answer.
func changed(t *testing.T, c *client, method, path string, body any) map[string]any {
	t.Helper()
	r := c.do(method, path, body)
	if r.Status != 200 {
		t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
	return r.Body
}

// lastClientAudit is the newest audit entry about a client.
func (e *env) lastClientAudit() string {
	e.t.Helper()
	return e.audited("oidc_client.", "%[1]s %[2]s %[3]s %[4]v %[5]s")[0]
}

func TestTheNameAndDomainOfAnOIDCClientChange(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	other := changed(t, owner, "POST", "/api/domains", map[string]any{"name": "other.org"})["id"]
	path, secret := mustCreateClient(t, owner, cloudClient(domain, nil))
	bob := e.signedIn("bob") // an Administrator

	got := changed(t, bob, "PUT", path, map[string]any{"name": " Cloud ", "domain_id": other})
	if got["name"] != "Cloud" || got["domain"] != "other.org" || got["issuer"] != "https://auth.other.org" || got["client_id"] != "nextcloud" {
		t.Errorf("answer: %v", got)
	}
	if read := changed(t, bob, "GET", path, nil); fmt.Sprint(read) != fmt.Sprint(got) {
		t.Errorf("read:\n got  %v\n want %v", read, got)
	}
	if c := e.autheliaFile(); !strings.Contains(c, "client_name: Cloud\n") || !hashOf(t, hashIn(t, c), secret) {
		t.Errorf("Authelia is given\n%s", c)
	}
	if got, want := e.lastClientAudit(), "bob oidc_client.update Family cloud true client ID nextcloud; name: Family cloud → Cloud; domain: example.com → other.org"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}

	// Saved again as it is: nothing happens.
	entries, restarts := len(e.audited("oidc_client.", "%[2]s")), e.restarts()
	changed(t, bob, "PUT", path, map[string]any{"name": "Cloud", "domain_id": other})
	if len(e.audited("oidc_client.", "%[2]s")) != entries || e.restarts() != restarts {
		t.Error("a save without a change was applied or audited")
	}

	// Its domain is removed: it can be renamed without one, then gets another.
	changed(t, owner, "DELETE", fmt.Sprintf("/api/domains/%v", other), nil)
	if got := changed(t, bob, "PUT", path, map[string]any{"name": "Files", "domain_id": nil}); got["name"] != "Files" || got["domain"] != "" {
		t.Errorf("renamed without a domain: %v", got)
	}
	if got := changed(t, bob, "PUT", path, map[string]any{"name": "Files", "domain_id": domain}); got["issuer"] != "https://auth.example.com" {
		t.Errorf("another domain: %v", got)
	}
	if got, want := e.lastClientAudit(), "bob oidc_client.update Files true client ID nextcloud; domain: none → example.com"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}
}

func TestWhatAnUpdateOfAnOIDCClientRefuses(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	before, config, restarts := string(owner.do("GET", path, nil).Raw), e.autheliaFile(), e.restarts()
	for name, tc := range map[string]struct {
		method, path string
		body         map[string]any
		status       int
		why          string
	}{
		"client ID":             {"PUT", path, map[string]any{"name": "Cloud", "domain_id": domain, "client_id": "other"}, 400, "client_id"},
		"type":                  {"PUT", path, map[string]any{"name": "Cloud", "domain_id": domain, "public": true}, 400, "public"},
		"Callback addresses":    {"PUT", path, map[string]any{"name": "Cloud", "domain_id": domain, "callback_addresses": []string{"https://evil.example/"}}, 400, "callback_addresses"},
		"state":                 {"PUT", path, map[string]any{"name": "Cloud", "domain_id": domain, "enabled": false}, 400, "enabled"},
		"no name":               {"PUT", path, map[string]any{"domain_id": domain}, 400, "name: must be 1-64"},
		"unknown domain":        {"PUT", path, map[string]any{"name": "Cloud", "domain_id": 99}, 400, "domain_id: choose one of your domains"},
		"domain taken away":     {"PUT", path, map[string]any{"name": "Cloud"}, 400, "domain_id: choose one of your domains"},
		"wildcard":              {"PUT", path + "/callback-addresses", map[string]any{"callback_addresses": []string{"https://*.example.com/cb"}}, 400, "wildcards"},
		"no Callback address":   {"PUT", path + "/callback-addresses", map[string]any{}, 400, "at least one"},
		"unknown client":        {"PUT", clientsPath + "/99", map[string]any{"name": "Cloud", "domain_id": domain}, 404, "not_found"},
		"unknown client's key":  {"POST", clientsPath + "/99/secret", nil, 404, "not_found"},
		"unknown client is off": {"POST", clientsPath + "/99/disable", nil, 404, "not_found"},
	} {
		if r := owner.do(tc.method, tc.path, tc.body); r.Status != tc.status || !strings.Contains(string(r.Raw), tc.why) {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	if string(owner.do("GET", path, nil).Raw) != before || e.autheliaFile() != config || e.restarts() != restarts {
		t.Error("a refused change changed something")
	}
}

func TestTheCallbackAddressesOfAnOIDCClientChange(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"callback_addresses": []string{"https://cloud.example.com/old"}}))
	got := changed(t, owner, "PUT", path+"/callback-addresses", map[string]any{"callback_addresses": []string{" https://cloud.example.com/new ", "app.cloud:///cb"}})
	if fmt.Sprint(got["callback_addresses"]) != "[https://cloud.example.com/new app.cloud:///cb]" {
		t.Errorf("answer: %v", got)
	}
	if c := e.autheliaFile(); strings.Contains(c, "cloud.example.com/old") || !strings.Contains(c, "https://cloud.example.com/new") || !strings.Contains(c, "app.cloud:///cb") {
		t.Errorf("Authelia is given\n%s", c)
	}
	if got, want := e.lastClientAudit(), testUser+" oidc_client.callbacks Family cloud true client ID nextcloud; Callback addresses: https://cloud.example.com/old → https://cloud.example.com/new, app.cloud:///cb"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}
}

// hashIn returns the hash of the only client's secret in a configuration.
func hashIn(t *testing.T, config string) string {
	t.Helper()
	_, after, found := strings.Cut(config, "client_secret: ")
	if !found {
		t.Fatalf("no client in\n%s", config)
	}
	line, _, _ := strings.Cut(after, "\n")
	return strings.Trim(line, `'"`)
}

func TestTheClientSecretIsReplaced(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, old := mustCreateClient(t, owner, cloudClient(domain, nil))
	r := owner.do("POST", path+"/secret", nil)
	secret, _ := r.Body["client_secret"].(string)
	if r.Status != 200 || len(secret) < 43 || secret == old || r.Body["issuer"] != "https://auth.example.com" {
		t.Fatalf("answer: %d %s", r.Status, r.Raw)
	}
	hash := hashIn(t, e.autheliaFile())
	if !hashOf(t, hash, secret) || hashOf(t, hash, old) {
		t.Error("Authelia does not run with the new secret alone")
	}
	if got, want := e.lastClientAudit(), testUser+" oidc_client.secret Family cloud true client ID nextcloud"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}
	for _, get := range []string{clientsPath, path, "/api/audit", "/api/config/components/authelia/current"} {
		if raw := string(owner.do("GET", get, nil).Raw); strings.Contains(raw, secret) || strings.Contains(raw, hash) {
			t.Errorf("GET %s shows the secret or its hash", get)
		}
	}
	if log := e.log.String(); strings.Contains(log, secret) || strings.Contains(log, hash) {
		t.Error("the log has the secret or its hash")
	}
}

func TestAnOIDCClientIsTurnedOffAndOn(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	without := e.autheliaFile()
	path, secret := mustCreateClient(t, owner, cloudClient(domain, nil))
	other, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos", "name": "Photos"}))
	keys := e.oidcSecrets()

	if got := changed(t, owner, "POST", other+"/disable", nil); got["enabled"] != false {
		t.Errorf("answer: %v", got)
	}
	if c := e.autheliaFile(); strings.Contains(c, "photos") || !hasNextcloud(c) || e.oidcSecrets() != keys {
		t.Errorf("one of two is off:\n%s", c)
	}
	config := e.autheliaFile()

	// The last one: as if there had never been a client.
	changed(t, owner, "POST", path+"/disable", nil)
	if e.autheliaFile() != without || e.oidcSecrets() != "" {
		t.Errorf("both are off: second file %q, configuration\n%s", e.oidcSecrets(), e.autheliaFile())
	}
	if got, want := e.lastClientAudit(), testUser+" oidc_client.disable Family cloud true client ID nextcloud; state: on → off"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}

	// Off, it can still be changed, and Authelia is left alone.
	restarts := e.restarts()
	changed(t, owner, "PUT", path, map[string]any{"name": "Cloud", "domain_id": domain})
	if e.restarts() != restarts || e.autheliaFile() != without {
		t.Error("a change to a client that is off reached Authelia")
	}
	changed(t, owner, "PUT", path, map[string]any{"name": "Family cloud", "domain_id": domain})

	if got := changed(t, owner, "POST", path+"/enable", nil); got["enabled"] != true {
		t.Errorf("answer: %v", got)
	}
	if e.autheliaFile() != config || e.oidcSecrets() != keys || !hashOf(t, hashIn(t, config), secret) {
		t.Error("on again: not the same keys, secret or configuration")
	}
	if got, want := e.lastClientAudit(), testUser+" oidc_client.enable Family cloud true client ID nextcloud; state: off → on"; got != want {
		t.Errorf("audit:\n got  %s\n want %s", got, want)
	}
	entries := len(e.audited("oidc_client.", "%[2]s"))
	changed(t, owner, "POST", path+"/enable", nil)
	if len(e.audited("oidc_client.", "%[2]s")) != entries {
		t.Error("turning on a client that is on was audited")
	}
}

// Every change that fails, in Authelia or in the database, leaves the client
// and Authelia's files as they were, and says why.
func TestAFailedChangeKeepsTheOIDCClient(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		method, path string
		body         map[string]any
		action       string
	}{
		"update":    {"PUT", "", map[string]any{"name": "Cloud", "domain_id": nil}, "update"},
		"callbacks": {"PUT", "/callback-addresses", map[string]any{"callback_addresses": []string{"https://cloud.example.com/new"}}, "callbacks"},
		"secret":    {"POST", "/secret", nil, "secret"},
		"disable":   {"POST", "/disable", nil, "disable"},
		"enable":    {"POST", "/enable", nil, "enable"},
	} {
		for _, unhealthy := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, unhealthy=%v", name, unhealthy), func(t *testing.T) {
				t.Parallel()
				e, owner, domain := oidcEnv(t)
				path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
				body := maps.Clone(tc.body)
				if name == "update" {
					body["domain_id"] = domain
				}
				if name == "enable" {
					changed(t, owner, "POST", path+"/disable", nil)
				}
				before, config, second := string(owner.do("GET", path, nil).Raw), e.autheliaFile(), e.oidcSecrets()
				reason := "previous configuration restored"
				if unhealthy {
					e.unhealthyWhen(func(now string) bool { return now != config })
				} else {
					reason = "internal error"
					if _, err := e.openDB().Exec(`CREATE TRIGGER full BEFORE UPDATE ON oidc_clients BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
						t.Fatal(err)
					}
				}
				r := owner.do(tc.method, path+tc.path, body)
				if r.Status < 500 || !strings.Contains(string(r.Raw), reason) || r.Body["client_secret"] != nil {
					t.Errorf("answer: %d %s", r.Status, r.Raw)
				}
				if now := string(owner.do("GET", path, nil).Raw); now != before {
					t.Errorf("the client changed:\n was %s\n is  %s", before, now)
				}
				if e.autheliaFile() != config || e.oidcSecrets() != second {
					t.Error("Authelia's files are not restored")
				}
				if got := e.audited("oidc_client.", "%[2]s %[4]v")[0]; got != "oidc_client."+tc.action+" false" {
					t.Errorf("audit: %s", got)
				}
			})
		}
	}
}

// Callback addresses and the secret need a recent step-up; the rest does not.
// None is for a User who is not an Administrator.
func TestWhoMayChangeAnOIDCClient(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	stale, carol := e.autheliaClient("bob"), e.signedIn("carol")
	stale.do("GET", "/api/auth/session", nil)
	var asked []string
	for _, tc := range []struct {
		method, path string
		body         map[string]any
	}{
		{"PUT", "", map[string]any{"name": "Cloud", "domain_id": domain}},
		{"PUT", "/callback-addresses", map[string]any{"callback_addresses": []string{"https://cloud.example.com/new"}}},
		{"POST", "/secret", nil},
		{"POST", "/disable", nil},
		{"POST", "/enable", nil},
	} {
		if r := carol.do(tc.method, path+tc.path, tc.body); r.Status != 403 || r.code() != "not_allowed" {
			t.Errorf("carol, %s %s: %d %s", tc.method, tc.path, r.Status, r.Raw)
		}
		if r := stale.do(tc.method, path+tc.path, tc.body); r.code() == "reauth_required" {
			asked = append(asked, tc.path)
		} else if r.Status != 200 {
			t.Errorf("bob, %s %s: %d %s", tc.method, tc.path, r.Status, r.Raw)
		}
	}
	if !slices.Equal(asked, []string{"/callback-addresses", "/secret"}) {
		t.Errorf("step-up asked for %v", asked)
	}
}
