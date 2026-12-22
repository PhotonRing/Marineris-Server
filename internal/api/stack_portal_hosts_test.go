package api

import (
	"slices"
	"strings"
	"testing"
)

// mustDo sends a request that has to succeed.
func mustDo(t *testing.T, c *client, method, path string, body any) {
	t.Helper()
	if r := c.do(method, path, body); r.Status != 200 {
		t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
}

func setPortalSubdomain(t *testing.T, owner *client, subdomain string) {
	t.Helper()
	st := owner.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["auth_subdomain"] = subdomain
	mustDo(t, owner, "PUT", "/api/settings", st)
}

// answersTo is a stack whose container answers to a name.
func answersTo(name string) string {
	return "services: {app: {image: x, networks: {default: {aliases: ['" + name + "']}}}}"
}

func TestNoStackTakesTheNameOfAPortalHost(t *testing.T) {
	t.Parallel()
	_, owner := namesEnv(t, projectDocker{})
	for _, d := range []string{"example.com", "other.org"} {
		mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": d})
	}
	for _, host := range []string{"auth.example.com", "auth.other.org", "Auth.Example.COM", "auth.example.com."} {
		for setting, compose := range map[string]string{
			"name":                     "services: {'" + host + "': {image: x}}",
			"container_name":           "services: {app: {image: x, container_name: '" + host + "'}}",
			"hostname":                 "services: {app: {image: x, hostname: '" + host + "'}}",
			"networks.default.aliases": answersTo(host),
		} {
			r := owner.do("POST", "/api/stacks/check", map[string]any{"name": "media", "compose": compose})
			findings, _ := r.Body["findings"].([]any)
			if r.Status != 200 || r.Body["policy"] != "refused" || len(findings) != 1 {
				t.Errorf("%s %s: %d %s", setting, host, r.Status, r.Raw)
				continue
			}
			f := findings[0].(map[string]any)
			if f["setting"] != setting || f["value"] != host || f["level"] != "refused" || !strings.Contains(f["message"].(string), "sign-in portal") {
				t.Errorf("%s %s: %v", setting, host, f)
			}
		}
	}
	for _, name := range []string{"auth", "auth.example.net", "app.example.com", "auth.example.com.lan"} {
		r := owner.do("POST", "/api/stacks/check", map[string]any{"name": "media", "compose": answersTo(name)})
		if r.Status != 200 || r.Body["policy"] != "clear" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
}

// Stacks saved before a host became the portal's are judged with the hosts of
// the moment: on the list, on their page and when they are deployed.
func TestStacksAreJudgedWithTheCurrentPortalHosts(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{})
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	names := map[string]string{"first": "auth.example.com", "second": "auth.other.org", "third": "login.other.org"}
	composes := map[string]string{}
	for stack, name := range names {
		composes[stack] = answersTo(name)
	}
	storeStacks(t, e, composes)
	judged := func(when string, want map[string]string) {
		t.Helper()
		wantMarks(t, owner, want)
		for name, policy := range want {
			if got := policyOf(t, owner, name); got != policy {
				t.Errorf("%s: the page of %s says %s, want %s", when, name, got, policy)
			}
			e.stacks.calls = nil
			r := owner.do("POST", "/api/stacks/"+name+"/deploy", nil)
			if policy == "clear" {
				if r.Status != 200 || !slices.Contains(reached(e), "deploy:"+name) {
					t.Errorf("%s: deploy %s: %d %s", when, name, r.Status, r.Raw)
				}
				continue
			}
			if r.Status != 422 || r.code() != "policy" || len(e.stacks.calls) != 0 {
				t.Errorf("%s: deploy %s: %d %s, reached %v", when, name, r.Status, r.Raw, e.stacks.calls)
			}
			// The Owner cannot accept it either.
			body := shown(t, owner, name)
			body["settings"] = []map[string]any{{"service": "app", "setting": "networks.default.aliases", "value": names[name]}}
			if r := owner.do("POST", "/api/stacks/"+name+"/accept", body); r.Status < 400 {
				t.Errorf("%s: accept %s: %d %s", when, name, r.Status, r.Raw)
			}
		}
	}
	judged("one domain", map[string]string{"first": "refused", "second": "clear", "third": "clear"})
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "other.org"})
	judged("domain added", map[string]string{"first": "refused", "second": "refused", "third": "clear"})
	setPortalSubdomain(t, owner, "login")
	judged("subdomain changed", map[string]string{"first": "clear", "second": "clear", "third": "refused"})
}
