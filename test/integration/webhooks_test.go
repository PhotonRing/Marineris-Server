//go:build integration

package integration

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// webhooksReachAppsBehindRoutes runs ntfy and Gotify as stacks behind Public
// routes, sends each a test and reads it there, as the person who gets it. Then a
// webhook of the local network, which reaches no network of Docker.
func webhooksReachAppsBehindRoutes(t *testing.T, a *api, secret string) {
	freshStepUp(t, a, secret)
	const compose = `services:
  %[1]s:
    image: %[2]s
    container_name: it-%[1]s
    %[3]s
    networks: [default, apps]
networks:
  apps:
    external: true
    name: marineris-apps
`
	routes, ids := map[string]map[string]any{}, map[string]any{}
	for name, how := range map[string][2]string{
		"ntfy":   {"binwiederhier/ntfy:v2.40.0", "command: [serve]"},
		"gotify": {"gotify/server:3.2.0", "environment: {GOTIFY_DEFAULTUSER_PASS: it-gotify-password}"},
	} {
		// Written out: run.sh finds the names of the stacks to remove in this file.
		stack := map[string]string{"ntfy": "it-ntfy", "gotify": "it-gotify"}[name]
		a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": fmt.Sprintf(compose, name, how[0], how[1])})
		t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
		a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
		routes[name] = map[string]any{"name": name, "host": name + "." + zone, "kind": "container",
			"target": map[string]any{"container": "it-" + name, "port": 80}, "auth": "none", "enabled": true}
		route := a.must("POST", "/api/routes", routes[name])["id"]
		ids[name] = route
		t.Cleanup(func() { a.must("DELETE", fmt.Sprintf("/api/routes/%v", route), nil) })
	}
	add := func(body map[string]any) string {
		t.Helper()
		webhook := fmt.Sprintf("/api/webhooks/%v", a.must("POST", "/api/webhooks", body)["id"])
		t.Cleanup(func() { // other parts have theirs
			if status, _, raw := a.do("DELETE", webhook, nil); status/100 != 2 {
				t.Errorf("remove %s: %d %s", webhook, status, raw)
			}
		})
		return webhook
	}
	why := func(webhook string) string {
		t.Helper()
		r := a.must("POST", webhook+"/test", nil)
		if r["ok"] == true {
			return ""
		}
		return fmt.Sprintf("HTTP %v, %v", r["status"], r["why"])
	}
	serves := func(name string) {
		t.Helper()
		waitFor(t, name+" behind its route", 3*time.Minute, func() error {
			if iss, err := servedIssuer(name + "." + zone); err != nil {
				return err
			} else if !strings.Contains(strings.ToLower(iss), "pebble") {
				return fmt.Errorf("issuer %q", iss)
			}
			if status, out, _ := edgeGet(t, "https://"+name+"."+zone+"/", nil); status != 200 {
				return fmt.Errorf("%d %s", status, out)
			}
			return nil
		})
	}
	serves("ntfy")
	serves("gotify")
	phone := add(map[string]any{"name": "Phone", "format": "ntfy", "address": "https://ntfy." + zone + "/it-topic"})
	if got := why(phone); !strings.Contains(got, "not valid, or not trusted") {
		t.Fatalf("the test authority is trusted before it should be: %q", got)
	}

	trustPebble(t)
	server := fmt.Sprint(a.must("GET", "/api/settings", nil)["hub_title"])
	const text = "Marineris can send its Alerts here. Nothing is wrong."

	// ntfy.
	if got := why(phone); got != "" {
		t.Fatalf("ntfy did not take the test: %s", got)
	}
	_, raw, _ := edgeGet(t, "https://ntfy."+zone+"/it-topic/json?poll=1", nil)
	var took struct {
		Topic, Title, Message string
		Priority              int
		Attachment            any
	}
	if err := json.Unmarshal([]byte(raw), &took); err != nil || took.Topic != "it-topic" || took.Title != "Test from "+server || took.Message != text || took.Priority != 0 && took.Priority != 3 || took.Attachment != nil {
		t.Errorf("ntfy shows %s (%v)", raw, err)
	}
	t.Logf("ntfy shows %s", raw)

	// Gotify: an application gives the token, and the person reads its messages.
	gotify := func(method, path, body string) string {
		t.Helper()
		req, _ := http.NewRequest(method, "https://gotify."+zone+path, strings.NewReader(body))
		req.SetBasicAuth("admin", "it-gotify-password")
		req.Header.Set("Content-Type", "application/json")
		res, err := edgeClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("Gotify: %s %s: %d %s", method, path, res.StatusCode, b)
		}
		return string(b)
	}
	var app struct{ Token string }
	if raw := gotify("POST", "/application", `{"name": "Marineris"}`); json.Unmarshal([]byte(raw), &app) != nil || app.Token == "" {
		t.Fatalf("no token in %s", raw)
	}
	if got := why(add(map[string]any{"name": "Desk", "format": "gotify", "address": "https://gotify." + zone, "token": app.Token})); got != "" {
		t.Fatalf("Gotify did not take the test: %s", got)
	}
	var list struct {
		Messages []struct {
			Title, Message string
			Priority       int
		}
	}
	raw = gotify("GET", "/message", "")
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list.Messages) != 1 || list.Messages[0].Title != "Test from "+server || list.Messages[0].Message != text || list.Messages[0].Priority != 5 {
		t.Errorf("Gotify shows %s (%v)", raw, err)
	}
	t.Logf("Gotify shows %s", raw)

	// The route stops being Public.
	routes["ntfy"]["auth"] = "authelia"
	a.must("PUT", fmt.Sprintf("/api/routes/%v", ids["ntfy"]), routes["ntfy"])
	if got := why(phone); got != "HTTP 0, its route is not Public" {
		t.Errorf("a route with a sign-in: %q", got)
	}

	// The local network is none of Docker's, by a name or an address, also while
	// Docker does not answer.
	const refused = "HTTP 0, this host does not lead to the local network, or leads to a network of Docker"
	inside := map[string]string{
		"a container of Marineris": add(local("Inside 1", "http://caddy:2020/")),
		"the socket proxy":         add(local("Inside 2", "http://socket-proxy:2375/")),
		"itself":                   add(local("Inside 3", "http://marineris:8080/")),
		"an app":                   add(local("Inside 4", "http://"+addressesOf(t, "it-ntfy")["marineris-apps"]+"/")),
		"the gateway of Docker":    add(local("Inside 5", "http://"+strings.TrimSpace(docker(t, "network", "inspect", "-f", "{{(index .IPAM.Config 0).Gateway}}", "bridge"))+"/")),
	}
	for what, webhook := range inside {
		if got := why(webhook); got != refused {
			t.Errorf("%s: %q", what, got)
		}
	}
	docker(t, "stop", "marineris-socket-proxy")
	t.Cleanup(func() { docker(t, "start", "marineris-socket-proxy") })
	if got := why(inside["an app"]); got != refused {
		t.Errorf("an app, while Docker does not answer: %q", got)
	}
}

func local(name, address string) map[string]any {
	return map[string]any{"name": name, "format": "generic", "address": address, "local": true}
}

// trustPebble makes Marineris trust the certificates of the test authority, until
// the end of the test. It reads the folder of compose.it.yml once: when it starts.
func trustPebble(t *testing.T) {
	t.Helper()
	var ip string
	for _, address := range addressesOf(t, "marineris-it-pebble") {
		ip = address
	}
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // Pebble's own certificate
	res, err := c.Get("https://" + ip + ":15000/roots/0")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	root, err := io.ReadAll(res.Body)
	if err != nil || !strings.HasPrefix(string(root), "-----BEGIN CERTIFICATE") {
		t.Fatalf("Pebble's root: %d %s %v", res.StatusCode, root, err)
	}
	trust(t, root)
}

// trust has Marineris trust another certificate until the end of the part.
func trust(t *testing.T, root []byte) {
	t.Helper()
	folder := filepath.Join(os.Getenv("IT_CERTS"), "trusted")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "root.pem"), root, 0o644); err != nil {
		t.Fatal(err)
	}
	restart := func() {
		t.Helper()
		docker(t, "restart", "marineris")
		waitFor(t, "marineris", 2*time.Minute, func() error {
			res, err := (&http.Client{Timeout: 5 * time.Second}).Get(localURL + "/api/health")
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("health %d", res.StatusCode)
			}
			return nil
		})
	}
	restart()
	t.Cleanup(func() {
		if err := os.RemoveAll(folder); err != nil {
			t.Error(err)
		}
		restart()
	})
}
