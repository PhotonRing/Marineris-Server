package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const toolsCompose = `services:
  app:
    image: nginx:1
`

// routeIconEnv has two stacks (media and tools), each with a service icon,
// and an administrator to set routes' icons.
func routeIconEnv(t *testing.T) (*env, func(method, path string, body any) resp, *client) {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	must := func(method, path string, body any) resp {
		t.Helper()
		r := admin.do(method, path, body)
		if r.Status != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
		}
		return r
	}
	must("POST", "/api/domains", map[string]any{"name": "example.com"})
	must("POST", "/api/stacks", map[string]any{"name": "media", "compose": testCompose})
	must("POST", "/api/stacks", map[string]any{"name": "tools", "compose": toolsCompose})
	must("PUT", "/api/stacks/media/icons/jellyfin", map[string]string{"data": pngPixel})
	must("PUT", "/api/stacks/tools/icons/app", map[string]string{"data": "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="})
	return e, must, admin
}

func newRoute(t *testing.T, must func(string, string, any) resp, name string, target map[string]any, kind string) int64 {
	t.Helper()
	rt := must("POST", "/api/routes", map[string]any{"name": name, "host": name + ".example.com", "kind": kind,
		"target": target, "auth": "none", "enabled": true})
	return int64(rt.Body["id"].(float64))
}

// iconLink is the stack or service a route's icon follows, as listed.
func iconLink(t *testing.T, must func(string, string, any) resp, id int64) string {
	t.Helper()
	for _, r := range must("GET", "/api/routes", nil).array() {
		if int64(r["id"].(float64)) == id {
			return r["hub"].(map[string]any)["icon_link"].(string)
		}
	}
	t.Fatalf("route %d not listed", id)
	return ""
}

func TestRouteIconLinksOnlyToItsOwnStack(t *testing.T) {
	t.Parallel()
	_, must, admin := routeIconEnv(t)
	films := newRoute(t, must, "films", map[string]any{"container": "media-jellyfin-1", "port": 8096}, "container")
	path := fmt.Sprintf("/api/routes/%d/icon", films)

	// Its own stack and its own stack's services are accepted.
	for _, link := range []map[string]string{{"stack": "media"}, {"stack": "media", "service": "jellyfin"}, {"stack": "media", "service": "helper"}} {
		must("PUT", path, link)
	}
	// Another stack, or another stack's service, is refused.
	for _, link := range []map[string]string{{"stack": "tools"}, {"stack": "tools", "service": "app"}} {
		r := admin.do("PUT", path, link)
		if r.Status != http.StatusBadRequest || r.field() != "stack" {
			t.Fatalf("link to %v: %d %s", link, r.Status, r.Raw)
		}
	}

	// A route with no stack (a container outside any stack, an external
	// URL) can link to no stack at all.
	web := newRoute(t, must, "web", map[string]any{"container": "web", "port": 80}, "container")
	ext := newRoute(t, must, "ext", map[string]any{"url": "https://192.0.2.10"}, "external")
	for _, id := range []int64{web, ext} {
		r := admin.do("PUT", fmt.Sprintf("/api/routes/%d/icon", id), map[string]string{"stack": "media"})
		if r.Status != http.StatusBadRequest || r.field() != "stack" {
			t.Fatalf("route %d without a stack linked: %d %s", id, r.Status, r.Raw)
		}
	}
}

func TestMovingARouteToAnotherStackDropsTheOldLink(t *testing.T) {
	t.Parallel()
	_, must, admin := routeIconEnv(t)
	films := newRoute(t, must, "films", map[string]any{"container": "media-jellyfin-1", "port": 8096}, "container")
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", films), map[string]string{"stack": "media", "service": "jellyfin"})

	// Same save: the target moves to the tools stack's container.
	must("PUT", fmt.Sprintf("/api/routes/%d", films), map[string]any{"name": "films", "host": "films.example.com", "kind": "container",
		"target": map[string]any{"container": "tools-app-1", "port": 80}, "auth": "none", "enabled": true})
	if link := iconLink(t, must, films); link != "" {
		t.Fatalf("the link to the old stack is kept: %v", link)
	}
	// The route then shows its new service's icon automatically.
	if icon := admin.do("GET", fmt.Sprintf("/api/hub/icons/%d/image", films), nil); !strings.Contains(string(icon.Raw), "<svg") {
		t.Fatalf("the hub does not serve the new service's icon: %d %s", icon.Status, icon.Raw)
	}

	// Moving off any stack drops a link too.
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", films), map[string]string{"stack": "tools"})
	must("PUT", fmt.Sprintf("/api/routes/%d", films), map[string]any{"name": "films", "host": "films.example.com", "kind": "container",
		"target": map[string]any{"container": "web", "port": 80}, "auth": "none", "enabled": true})
	if link := iconLink(t, must, films); link != "" {
		t.Fatalf("the link is kept off any stack: %v", link)
	}
}

func TestAnExistingCrossStackLinkStillResolves(t *testing.T) {
	t.Parallel()
	e, must, admin := routeIconEnv(t)
	films := newRoute(t, must, "films", map[string]any{"container": "media-jellyfin-1", "port": 8096}, "container")
	// A link made before the rule (an upgrade): not migrated.
	if err := e.store.SetRouteIconLink(t.Context(), films, "tools/app"); err != nil {
		t.Fatal(err)
	}
	if icon := admin.do("GET", fmt.Sprintf("/api/hub/icons/%d/image", films), nil); !strings.Contains(string(icon.Raw), "<svg") {
		t.Fatalf("the existing link is not served: %d %s", icon.Status, icon.Raw)
	}
	// Saving the route without moving it keeps the link.
	must("PUT", fmt.Sprintf("/api/routes/%d", films), map[string]any{"name": "films", "host": "films.example.com", "kind": "container",
		"target": map[string]any{"container": "media-jellyfin-1", "port": 8096}, "auth": "none", "enabled": true, "hub": map[string]any{"visibility": "users", "title": "Films"}})
	if link := iconLink(t, must, films); link != "tools/app" {
		t.Fatalf("an unrelated save drops the existing link: %v", link)
	}
}

func TestAMoveThatFailsToApplyKeepsTheIconLink(t *testing.T) {
	t.Parallel()
	e, must, admin := routeIconEnv(t)
	films := newRoute(t, must, "films", map[string]any{"container": "media-jellyfin-1", "port": 8096}, "container")
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", films), map[string]string{"stack": "media", "service": "jellyfin"})

	e.caddy.fail = fmt.Errorf("simulated Caddy failure")
	r := admin.do("PUT", fmt.Sprintf("/api/routes/%d", films), map[string]any{"name": "films", "host": "films.example.com", "kind": "container",
		"target": map[string]any{"container": "tools-app-1", "port": 80}, "auth": "none", "enabled": true})
	if r.Status != http.StatusBadGateway {
		t.Fatalf("expected an apply failure, got %d %s", r.Status, r.Raw)
	}
	e.caddy.fail = nil
	if link := iconLink(t, must, films); link != "media/jellyfin" {
		t.Fatalf("the rolled-back move dropped the link: %q", link)
	}
}
