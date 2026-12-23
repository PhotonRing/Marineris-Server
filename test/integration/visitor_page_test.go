//go:build integration

package integration

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const bannedText = "You are temporarily blocked"

// bannedVisitorPage bans this client with cscli: it reads the page and its
// own address on every kind of site, also while Marineris is stopped. An app's
// own 403 and the rate limit's 429 stay as they are, banned or not. Part of
// TestStack, with CrowdSec on and the route "web" served.
func bannedVisitorPage(t *testing.T, a *api) {
	const app = "it-refusing"
	compose := `services:
  web:
    image: caddy:2.11-alpine
    container_name: ` + app + `
    command: ["caddy", "respond", "--listen", ":8000", "--status", "403", "the app's own refusal"]
    networks: [default, apps]
networks:
  apps:
    external: true
    name: marineris-apps
`
	a.must("POST", "/api/stacks", map[string]any{"name": "it-refusing", "compose": compose})
	a.must("POST", "/api/stacks/it-refusing/deploy", nil)
	target := map[string]any{"container": app, "port": 8000}
	var routes []string
	for name, limit := range map[string]any{"refusing": nil, "limited": map[string]any{"events": 1, "window": "1h"}} {
		created := a.must("POST", "/api/routes", map[string]any{"name": name, "host": name + "." + zone, "kind": "container",
			"target": target, "auth": "none", "enabled": true, "rate_limit": limit})
		routes = append(routes, fmt.Sprintf("/api/routes/%.0f", created["id"]))
	}
	defer func() {
		for _, r := range routes {
			a.must("DELETE", r, nil)
		}
		a.must("DELETE", "/api/stacks/it-refusing", nil)
	}()

	// want waits for an answer: certificates and Bans take a moment.
	want := func(what, host string, status int, text string) {
		t.Helper()
		if err := poll(2*time.Minute, func() error {
			got, body, _ := edgeGet(t, "https://"+host+"."+zone+"/", nil)
			if got != status || (text == "" && body != "") || !strings.Contains(body, text) {
				return fmt.Errorf("%d %q", got, body)
			}
			return nil
		}); err != nil {
			crowdsecDiagnostics(t)
			t.Fatalf("%s: %v", what, err)
		}
	}
	others := func() {
		t.Helper()
		want("the app's own 403", "refusing", 403, "the app's own refusal")
		want("the rate limit's 429", "limited", 429, "")
	}
	others()

	ip := clientIPSeenByCaddy(t)
	docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "add", "--ip", ip, "--duration", "10m", "--reason", "it-secret-reason")
	lift := func() {
		_ = exec.Command("docker", "exec", "marineris-crowdsec", "cscli", "decisions", "delete", "--ip", ip).Run()
	}
	defer lift()
	page := func(when string) {
		t.Helper()
		// "auth" is the portal; "refusing" and "limited" would answer 403 and 429.
		for _, host := range []string{"web", "secure", "auth", "refusing", "limited"} {
			want("a banned visitor of "+host+" "+when, host, 403, bannedText)
			_, body, header := edgeGet(t, "https://"+host+"."+zone+"/", nil)
			if !strings.Contains(body, ">"+ip+"<") || strings.Contains(body, "it-secret-reason") {
				t.Errorf("the page of %s %s: %q", host, when, body)
			}
			if header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(header.Get("Content-Type"), "text/html") {
				t.Errorf("the page of %s %s: headers %v", host, when, header)
			}
		}
	}
	page("while Marineris runs")

	docker(t, "stop", "marineris")
	func() {
		defer func() {
			docker(t, "start", "marineris")
			waitFor(t, "marineris after its restart", 2*time.Minute, func() error {
				// Not a.do, which ends the test while the port is closed.
				if out, err := exec.Command("curl", "-fsS", "-m", "5", localURL+"/api/health").CombinedOutput(); err != nil {
					return fmt.Errorf("%w: %s", err, out)
				}
				return nil
			})
		}()
		page("while Marineris is stopped")
	}()

	lift()
	want("the visitor once the Ban is lifted", "web", 200, "hello user")
	others()
}
