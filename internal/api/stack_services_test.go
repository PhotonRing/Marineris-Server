package api

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const testCompose = `services:
  helper:
    image: alpine:3
  jellyfin:
    image: jellyfin/jellyfin:10.11
    environment:
      TZ: UTC
`

func TestStackServices(t *testing.T) {
	t.Parallel()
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
	must("POST", "/api/stacks", map[string]any{"name": "media", "compose": testCompose})

	// Services in file order, with their containers and status; without a
	// label or a route, the first service is the main one.
	r := must("GET", "/api/stacks/media/services", nil)
	if r.Body["main"] != "helper" || r.Body["state"] != "partial" {
		t.Fatalf("summary: %s", r.Raw)
	}
	svcs := r.Body["services"].([]any)
	j := svcs[1].(map[string]any)
	if j["name"] != "jellyfin" || j["state"] != "running" || len(j["containers"].([]any)) != 1 || j["image"] != "jellyfin/jellyfin:10.11" {
		t.Fatalf("jellyfin: %v", j)
	}
	if h := svcs[0].(map[string]any); h["state"] != "stopped" {
		t.Fatalf("helper: %v", h)
	}
	list := must("GET", "/api/stacks", nil)
	if !strings.Contains(string(list.Raw), `"state":"partial"`) || !strings.Contains(string(list.Raw), `"main":"helper"`) {
		t.Fatalf("stack list: %s", list.Raw)
	}

	// Edit a service: the compose file changes, the other service does not.
	r = must("PUT", "/api/stacks/media/services/jellyfin", map[string]any{
		"environment": []map[string]any{{"key": "TZ", "value": "Europe/Paris"}},
		"ports":       []string{"8096:8096"},
		"deploy":      true,
	})
	compose := r.Body["compose"].(string)
	if !strings.Contains(compose, `TZ: "Europe/Paris"`) || !strings.Contains(compose, `"8096:8096"`) || !strings.Contains(compose, "image: alpine:3") {
		t.Fatalf("compose after edit:\n%s", compose)
	}
	// Labels and typed mounts; a new named volume is declared in the file.
	r = must("PUT", "/api/stacks/media/services/jellyfin", map[string]any{
		"labels": []map[string]any{{"key": "io.marineris.main", "value": "true"}},
		"mounts": []map[string]any{{"type": "volume", "source": "library", "target": "/config"}, {"type": "bind", "source": "/srv/films", "target": "/films", "read_only": true}},
	})
	compose = r.Body["compose"].(string)
	for _, want := range []string{"- library:/config", "- /srv/films:/films:ro", "library: {}", `io.marineris.main: "true"`} {
		if !strings.Contains(compose, want) {
			t.Fatalf("missing %q in\n%s", want, compose)
		}
	}
	sum := must("GET", "/api/stacks/media/services", nil)
	if sum.Body["main"] != "jellyfin" || !strings.Contains(string(sum.Raw), `"volumes":["library"]`) || !strings.Contains(string(sum.Raw), `"bind_roots":["/srv"]`) {
		t.Fatalf("summary after labels and mounts: %s", sum.Raw)
	}
	if r := admin.do("PUT", "/api/stacks/media/services/jellyfin", map[string]any{"mounts": []map[string]any{{"type": "bind", "source": "/etc", "target": "/x"}}}); r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("bind mount of /etc: %d %s", r.Status, r.Raw)
	}
	if r := admin.do("PUT", "/api/stacks/media/services/jellyfin", map[string]any{"labels": []map[string]any{{"key": "io.marineris.system", "value": "true"}}}); r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("system label: %d %s", r.Status, r.Raw)
	}

	// The policy still applies.
	if r := admin.do("PUT", "/api/stacks/media/services/jellyfin", map[string]any{"volumes": []string{"/var/run/docker.sock:/var/run/docker.sock"}}); r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("docker socket accepted: %d %s", r.Status, r.Raw)
	}
	if r := admin.do("PUT", "/api/stacks/media/services/nope", map[string]any{"image": "x"}); r.Status != http.StatusNotFound {
		t.Fatalf("unknown service: %d", r.Status)
	}
	if r := admin.do("PUT", "/api/stacks/media/services/jellyfin", map[string]any{"privileged": true}); r.Status != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", r.Status)
	}

	// Actions apply to the service's containers only.
	must("POST", "/api/stacks/media/services/jellyfin/restart", nil)
	must("POST", "/api/stacks/media/services/jellyfin/recreate", nil)
	must("POST", "/api/stacks/media/restart", nil)
	e.srv.Wait()
	e.docker.mu.Lock()
	var stackActions []string
	for _, a := range e.docker.actions {
		if strings.Contains(a, ":media-") {
			stackActions = append(stackActions, a)
		}
	}
	e.docker.mu.Unlock()
	if got := strings.Join(stackActions, ","); got != "restart:media-jellyfin-1,restart:media-helper-1,restart:media-jellyfin-1" {
		t.Fatalf("docker actions: %s", got)
	}

	// Icons: upload, served (sandboxed), shown as the service's, removed.
	must("PUT", "/api/stacks/media/icons/jellyfin", map[string]string{"data": pngPixel})
	r = must("GET", "/api/stacks/media/services", nil)
	icon, _ := r.Body["services"].([]any)[1].(map[string]any)["icon"].(string)
	if !strings.HasPrefix(icon, "/api/stacks/media/icons/jellyfin/image?v=") {
		t.Fatalf("icon url %q", icon)
	}
	if r := must("GET", icon, nil); r.Header.Get("Content-Type") != "image/png" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("icon headers %v", r.Header)
	}
	must("DELETE", "/api/stacks/media/icons/jellyfin", nil)
	must("PUT", "/api/stacks/media/icons/jellyfin", map[string]string{"data": pngPixel})
	must("DELETE", "/api/stacks/media", nil)
	if _, err := e.store.GetImage(t.Context(), "service", "media/jellyfin"); err == nil {
		t.Fatal("icons of a deleted stack are kept")
	}
}

func TestStackRenameAndRouteIcons(t *testing.T) {
	t.Parallel()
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
	e.stacks.server = volumesDocker{volumes: []docker.Volume{{Name: "media_library", Driver: "local", Stack: "media"}}}
	must("POST", "/api/domains", map[string]any{"name": "example.com"})
	must("POST", "/api/stacks", map[string]any{"name": "media", "compose": testCompose + "volumes:\n  library: {}\n", "env": "TZ=UTC\n"})
	must("PUT", "/api/stacks/media/icons/jellyfin", map[string]string{"data": pngPixel})
	rt := must("POST", "/api/routes", map[string]any{"name": "films", "host": "films.example.com", "kind": "container",
		"target": map[string]any{"container": "media-jellyfin-1", "port": 8096}, "auth": "none", "enabled": true})
	routeID := int64(rt.Body["id"].(float64))

	iconURL := func(id int64) string {
		t.Helper()
		for _, r := range must("GET", "/api/routes", nil).array() {
			if int64(r["id"].(float64)) == id {
				return r["icon"].(string)
			}
		}
		t.Fatalf("route %d not listed", id)
		return ""
	}
	served := func(id int64) string {
		t.Helper()
		r := admin.do("GET", fmt.Sprintf("/api/hub/icons/%d/image", id), nil)
		if r.Status != http.StatusOK {
			return ""
		}
		return string(r.Raw)
	}

	// Automatic: a route to a stack's container shows its service's icon,
	// without a copy of its own.
	if rt.Body["hub"].(map[string]any)["has_icon"] != false || iconURL(routeID) == "" || served(routeID) == "" {
		t.Fatalf("automatic icon: %s %q", rt.Raw, iconURL(routeID))
	}
	// It follows the service: a new service icon changes the route's.
	before := iconURL(routeID)
	must("PUT", "/api/stacks/media/icons/jellyfin", map[string]string{"data": "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="})
	if iconURL(routeID) == before || !strings.Contains(served(routeID), "<svg") {
		t.Fatal("the route does not follow its service's icon")
	}
	// An icon of its own replaces it; removing it goes back to the service's.
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", routeID), map[string]string{"data": pngPixel})
	if strings.Contains(served(routeID), "<svg") {
		t.Fatal("the route's own icon is not used")
	}
	must("DELETE", fmt.Sprintf("/api/routes/%d/icon", routeID), nil)
	if !strings.Contains(served(routeID), "<svg") {
		t.Fatal("back to automatic: the service's icon is not used")
	}

	// Explicit links: to a stack (its main service) or a service, checked.
	icons := must("GET", "/api/stack-icons", nil)
	if !strings.Contains(string(icons.Raw), `"stack":"media","service":"jellyfin"`) || strings.Contains(string(icons.Raw), `"service":"helper"`) {
		t.Fatalf("stack icons (services with an icon of their own): %s", icons.Raw)
	}
	for _, bad := range []map[string]string{{"stack": "media", "service": "nope"}, {"stack": "nope"}} {
		if r := admin.do("PUT", fmt.Sprintf("/api/routes/%d/icon", routeID), bad); r.Status != http.StatusBadRequest {
			t.Fatalf("link to %v: %d %s", bad, r.Status, r.Raw)
		}
	}
	other := must("POST", "/api/routes", map[string]any{"name": "web", "host": "web.example.com", "kind": "container",
		"target": map[string]any{"container": "web", "port": 80}, "auth": "none", "enabled": true})
	otherID := int64(other.Body["id"].(float64))
	if iconURL(otherID) != "" {
		t.Fatal("a route to a container outside the stacks has no icon by default")
	}
	// It has no stack: it cannot link to one, but a link made before that
	// rule keeps working.
	if r := admin.do("PUT", fmt.Sprintf("/api/routes/%d/icon", otherID), map[string]string{"stack": "media", "service": "jellyfin"}); r.Status != http.StatusBadRequest {
		t.Fatalf("link from a route without a stack: %d %s", r.Status, r.Raw)
	}
	if err := e.store.SetRouteIconLink(t.Context(), otherID, "media/jellyfin"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(served(otherID), "<svg") {
		t.Fatal("linked icon not served")
	}

	// 0.1.3 migration: a route's own icon moves to its service when the
	// service has none, and the route follows it.
	helper := must("POST", "/api/routes", map[string]any{"name": "helper", "host": "helper.example.com", "kind": "container",
		"target": map[string]any{"container": "media-helper-1", "port": 80}, "auth": "none", "enabled": true})
	helperID := int64(helper.Body["id"].(float64))
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", helperID), map[string]string{"data": pngPixel})
	if done, err := e.srv.MoveRouteIconsToServices(t.Context()); err != nil || !done {
		t.Fatalf("migration: %v %v", done, err)
	}
	if _, err := e.store.GetImage(t.Context(), "service", "media/helper"); err != nil {
		t.Fatal("the route icon did not move to its service")
	}
	if r, _ := e.store.GetRoute(t.Context(), helperID); r.Hub.HasIcon || served(helperID) == "" {
		t.Fatal("the route still has its own copy, or shows nothing")
	}
	// A route whose service already had an icon keeps its own.
	must("PUT", fmt.Sprintf("/api/routes/%d/icon", routeID), map[string]string{"data": pngPixel})
	if done, _ := e.srv.MoveRouteIconsToServices(t.Context()); !done {
		t.Fatal("the migration runs once")
	}
	if r, _ := e.store.GetRoute(t.Context(), routeID); !r.Hub.HasIcon {
		t.Fatal("a deliberate route icon was removed")
	}
	if err := e.store.SetRouteIconLink(t.Context(), otherID, "media"); err != nil {
		t.Fatal(err)
	}

	// Rename: refused names and conflicts first.
	must("POST", "/api/stacks", map[string]any{"name": "other", "compose": testCompose})
	for name, code := range map[string]int{"Bad Name": 400, "other": 409, "": 400} {
		if r := admin.do("POST", "/api/stacks/media/rename", map[string]string{"name": name}); r.Status != code {
			t.Errorf("rename to %q: %d %s", name, r.Status, r.Raw)
		}
	}
	must("POST", "/api/stacks/media/rename", map[string]string{"name": "films"})
	if got := e.stacks.calls; !slices.Equal(got, []string{"move:media:films", "remove:media", "deploy:films"}) {
		t.Errorf("rename: %v", got)
	}
	if r := admin.do("GET", "/api/stacks/media", nil); r.Status != http.StatusNotFound {
		t.Fatal("the old name still exists")
	}
	st := must("GET", "/api/stacks/films", nil)
	// The stack was deployed: its volumes keep their data under the old names,
	// the .env is still readable, the icons followed and the route too.
	if !strings.Contains(st.Body["compose"].(string), "name: media_library") || st.Body["env"] != "TZ=UTC\n" {
		t.Fatalf("renamed stack: %s", st.Raw)
	}
	if _, err := e.store.GetImage(t.Context(), "service", "films/jellyfin"); err != nil {
		t.Fatal("the service icon did not follow the rename")
	}
	if r, _ := e.store.GetRoute(t.Context(), otherID); r.Hub.IconLink != "films" {
		t.Fatalf("the route icon link did not follow the rename: %q", r.Hub.IconLink)
	}
	routes := must("GET", "/api/routes", nil)
	if !strings.Contains(string(routes.Raw), `"container":"films-jellyfin-1"`) {
		t.Fatalf("route target not renamed: %s", routes.Raw)
	}
	must("POST", "/api/stacks/films/start", nil)
}

// A stopped stack has no container, and still has volumes to take along. It is
// not deployed under its new name.
func TestAStoppedStackIsRenamedWithItsVolumes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "idle", Compose: testCompose}); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("POST", "/api/stacks/idle/rename", map[string]string{"name": "films"}); r.Status != http.StatusOK {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	if got := e.stacks.calls; !slices.Equal(got, []string{"move:idle:films", "remove:idle"}) {
		t.Errorf("rename: %v", got)
	}
}

// The stack is stopped: only DeployedAt and the volumes tell that it has data.
func TestARenameNamesTheVolumesTheStackHas(t *testing.T) {
	t.Parallel()
	const before = "services: {app: {image: x, volumes: ['data:/data', 'new:/new']}}\nvolumes:\n  data: {}\n  new: {}\n"
	for name, c := range map[string]struct {
		deployed, pinned bool
	}{"stopped": {true, true}, "never deployed": {false, false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			admin, _ := e.completeSetup()
			// books_data is there either way: a deleted stack can have left it.
			e.stacks.server = volumesDocker{volumes: []docker.Volume{{Name: "books_data", Driver: "local", Stack: "books"}}}
			if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "books", Compose: before}); err != nil {
				t.Fatal(err)
			}
			if c.deployed {
				if err := e.store.MarkStackDeployed(t.Context(), "books"); err != nil {
					t.Fatal(err)
				}
			}
			if r := admin.do("POST", "/api/stacks/books/rename", map[string]string{"name": "films"}); r.Status != http.StatusOK {
				t.Fatalf("rename: %d %s", r.Status, r.Raw)
			}
			st, err := e.store.GetStack(t.Context(), "films")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(st.Compose, "name: books_data"); got != c.pinned || strings.Contains(st.Compose, "books_new") || !c.pinned && st.Compose != before {
				t.Errorf("renamed stack:\n%s", st.Compose)
			}
			// What a later deletion with its volumes goes by.
			var former map[string]string
			if c.pinned {
				former = map[string]string{"books_data": "books"}
			}
			list, err := e.stacks.stored(t.Context())
			if err != nil || len(list) != 1 || list[0].Name != "films" || string(list[0].Compose) != st.Compose || !maps.Equal(list[0].FormerVolumes, former) {
				t.Errorf("stored: %+v, %v, want the former volumes %v", list, err, former)
			}
		})
	}
}

// A rename that is not stored gives the stack its volumes back.
func TestARenameThatIsNotStoredIsUndone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	if r := admin.do("POST", "/api/stacks", map[string]any{"name": "media", "compose": testCompose}); r.Status != http.StatusOK {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	e.stacks.onCall = func(call string) {
		if call == "move:media:films" {
			if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "films", Compose: testCompose}); err != nil {
				t.Error(err)
			}
		}
	}
	if r := admin.do("POST", "/api/stacks/media/rename", map[string]string{"name": "films"}); r.Status == http.StatusOK {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	if got := e.stacks.calls; !slices.Equal(got, []string{"move:media:films", "move:films:media"}) {
		t.Errorf("rename: %v", got)
	}
}

// A stack deployed on one of Marineris's networks by an earlier version is
// refused from now on, but can still be opened, fixed, stopped and deleted.
func TestAStackOnAMarinerisNetworkCanLeaveIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	const compose = "services:\n  app:\n    image: x\n    networks: [ui]\nnetworks:\n  ui: {external: true, name: marineris_ui}\n"
	deployed := func(name string) {
		t.Helper()
		if err := e.store.CreateStack(t.Context(), &store.Stack{Name: name, Compose: compose}); err != nil {
			t.Fatal(err)
		}
	}
	must := func(method, path string, body any) {
		t.Helper()
		if r := admin.do(method, path, body); r.Status != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
		}
	}

	deployed("old")
	must("GET", "/api/stacks/old", nil)
	must("GET", "/api/stacks/old/services", nil)
	must("POST", "/api/stacks/old/down", nil)
	if r := admin.do("PUT", "/api/stacks/old/services/app", map[string]any{"image": "y"}); r.Status != http.StatusUnprocessableEntity || !strings.Contains(string(r.Raw), "marineris_ui") {
		t.Fatalf("editing the service without leaving the network: %d %s", r.Status, r.Raw)
	}
	must("PUT", "/api/stacks/old/services/app", map[string]any{"networks": []string{"default"}})
	must("DELETE", "/api/stacks/old", nil)

	deployed("older")
	must("PUT", "/api/stacks/older", map[string]any{"name": "older", "compose": "services: {app: {image: x}}\n", "env": ""})
	must("DELETE", "/api/stacks/older", nil)
}

// Docker is starting it again: it is not stopped, and can be.
func TestAServiceThatRestartsInALoopIsStarting(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.engine.halt("blog", "restarting", "app")
	r := mustDo(t, m.admin, "GET", "/api/stacks/blog/services", nil)
	for _, v := range r.Body["services"].([]any) {
		v := v.(map[string]any)
		want := "running"
		if v["name"] == "app" {
			want = "starting"
		}
		if v["state"] != want {
			t.Errorf("%v is %v, want %s", v["name"], v["state"], want)
		}
	}
	if r.Body["state"] != "starting" {
		t.Errorf("the stack is %v", r.Body["state"])
	}
}
