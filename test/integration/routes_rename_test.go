//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// routesFollowARename renames a stack in every state. Its containers are only on
// its own network in the file: the Routes page attached them to the apps network.
func routesFollowARename(t *testing.T, a *api) {
	t.Helper()
	const compose = `services:
  web:
    image: caddy:2.11-alpine
    command: ["caddy", "respond", "--listen", ":8000", "hello from web"]
  named:
    image: caddy:2.11-alpine
    container_name: it-routes-named
    command: ["caddy", "respond", "--listen", ":8000", "hello from named"]
`
	a.must("POST", "/api/stacks", map[string]any{"name": "it-routes", "compose": compose})
	a.must("POST", "/api/stacks/it-routes/deploy", nil)
	for name, container := range map[string]string{"web": "it-routes-web-1", "named": "it-routes-named"} {
		id := a.must("POST", "/api/routes", map[string]any{"name": "renamed-" + name, "host": "renamed-" + name + "." + zone, "kind": "container",
			"connect_network": true, "target": map[string]any{"container": container, "port": 8000}, "auth": "none", "enabled": true})["id"]
		defer a.must("DELETE", fmt.Sprintf("/api/routes/%.0f", id), nil)
	}
	answer := func(when string) {
		t.Helper()
		for _, name := range []string{"web", "named"} {
			waitFor(t, "the route to "+name+" "+when, 3*time.Minute, func() error {
				if status, body, _ := edgeGet(t, "https://renamed-"+name+"."+zone+"/", nil); status != 200 || !strings.Contains(body, "hello from "+name) {
					return fmt.Errorf("HTTP %d: %s", status, body)
				}
				return nil
			})
		}
	}
	answer("before any rename")

	a.must("POST", "/api/stacks/it-routes/down", nil)
	a.must("POST", "/api/stacks/it-routes/rename", map[string]any{"name": "it-routes-second"})
	a.must("POST", "/api/stacks/it-routes-second/rename", map[string]any{"name": "it-routes-third"})
	a.must("POST", "/api/stacks/it-routes-third/deploy", nil)
	answer("after Stop, two renames and Deploy")

	a.must("POST", "/api/stacks/it-routes-third/rename", map[string]any{"name": "it-routes-second"})
	answer("after a rename while it runs")

	a.must("POST", "/api/stacks/it-routes-second/down", nil)
	a.must("POST", "/api/stacks/it-routes-second/deploy", nil)
	answer("after Stop and Deploy")
	a.must("DELETE", "/api/stacks/it-routes-second", nil)
	if left := docker(t, "ps", "-aq", "--filter", "name=it-routes"); strings.TrimSpace(left) != "" {
		t.Errorf("containers left by the deleted stack: %s", left)
	}
}
