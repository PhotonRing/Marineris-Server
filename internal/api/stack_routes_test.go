package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const routedCompose = `services:
  web: {image: "shop/web:1"}
  api: {image: "shop/api:1", container_name: shop-api}
`

// routedStack is a stack "shop" that runs, with routes to its containers, whose
// containers go when it is stopped or renamed.
type routedStack struct {
	*env
	t     *testing.T
	admin *client
}

func newRoutedStack(t *testing.T) *routedStack {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	s := &routedStack{e, t, admin}
	e.engine.has("shop/web:1", imageNo(1), staysUp)
	e.engine.has("shop/api:1", imageNo(2), staysUp)
	e.engine.replicas["web"] = 2
	e.stacks.onCall = func(call string) {
		if name, ok := strings.CutPrefix(call, "stop stack:"); ok {
			e.engine.removes(name)
		}
		if names, ok := strings.CutPrefix(call, "move:"); ok {
			from, _, _ := strings.Cut(names, ":")
			e.engine.removes(from)
		}
	}
	s.must("POST", "/api/domains", map[string]any{"name": "example.com"})
	s.must("POST", "/api/stacks", map[string]any{"name": "shop", "compose": routedCompose})
	s.must("POST", "/api/stacks/shop/deploy", nil)
	return s
}

func (s *routedStack) must(method, path string, body any) resp {
	s.t.Helper()
	r := s.admin.do(method, path, body)
	if r.Status != http.StatusOK {
		s.t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
	return r
}

func (s *routedStack) rename(from, to string) {
	s.t.Helper()
	s.must("POST", "/api/stacks/"+from+"/rename", map[string]string{"name": to})
}

// route makes a route to a container, attached to the apps network.
func (s *routedStack) route(name, container string) int64 {
	s.t.Helper()
	r := s.must("POST", "/api/routes", map[string]any{"name": name, "host": name + ".example.com", "kind": "container", "connect_network": true,
		"target": map[string]any{"container": container, "port": 80, "upstream_tls": true}, "auth": "none", "enabled": true,
		"hub": map[string]any{"visibility": "everyone", "title": "My " + name}})
	return int64(r.Body["id"].(float64))
}

// leads checks where a route leads, in the database and in Caddy.
func (s *routedStack) leads(id int64, container string) {
	s.t.Helper()
	rt, err := s.store.GetRoute(s.t.Context(), id)
	if err != nil {
		s.t.Fatal(err)
	}
	if rt.Target.Container != container {
		s.t.Errorf("route %s leads to %s, not %s", rt.Name, rt.Target.Container, container)
	}
	if rt.Target.Port != 80 || !rt.Target.UpstreamTLS || rt.Auth != store.AuthNone || rt.Hub.Visibility != store.HubEveryone || rt.Hub.Title != "My "+rt.Name {
		s.t.Errorf("the other settings of route %s changed: %+v", rt.Name, rt)
	}
	s.caddy.mu.Lock()
	defer s.caddy.mu.Unlock()
	if !strings.Contains(string(s.caddy.running), container+":80") {
		s.t.Errorf("Caddy does not lead to %s", container)
	}
}

// reachable checks that a container runs on the apps network.
func (s *routedStack) reachable(container string, want bool) {
	s.t.Helper()
	for _, c := range s.engine.list() {
		if c.Name == container {
			if c.Routable != want {
				s.t.Errorf("%s on the apps network: %v", container, c.Routable)
			}
			return
		}
	}
	s.t.Errorf("no container %s", container)
}

func TestRoutesFollowARename(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*routedStack){
		"while it runs": func(s *routedStack) { s.rename("shop", "store") },
		"stopped": func(s *routedStack) {
			s.must("POST", "/api/stacks/shop/down", nil)
			s.rename("shop", "store")
			s.must("POST", "/api/stacks/store/deploy", nil)
		},
		"stopped, twice": func(s *routedStack) {
			s.must("POST", "/api/stacks/shop/down", nil)
			s.rename("shop", "shop-web")
			s.rename("shop-web", "store")
			s.must("POST", "/api/stacks/store/deploy", nil)
		},
		"with a deployment that fails": func(s *routedStack) {
			s.engine.replaceErr[imageNo(1)] = errors.New("no space left")
			if r := s.admin.do("POST", "/api/stacks/shop/rename", map[string]string{"name": "store"}); r.Status == http.StatusOK {
				s.t.Error("the deployment did not fail")
			}
			delete(s.engine.replaceErr, imageNo(1))
			s.must("POST", "/api/stacks/store/deploy", nil)
		},
		"with a deployment that fails, then service by service": func(s *routedStack) {
			s.engine.replaceErr[imageNo(1)] = errors.New("no space left")
			s.admin.do("POST", "/api/stacks/shop/rename", map[string]string{"name": "store"})
			delete(s.engine.replaceErr, imageNo(1))
			s.must("POST", "/api/stacks/store/services/web/recreate", nil)
			s.must("POST", "/api/stacks/store/services/api/recreate", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newRoutedStack(t)
			first, second, named := s.route("first", "shop-web-1"), s.route("second", "shop-web-2"), s.route("named", "shop-api")
			change(s)
			s.leads(first, "store-web-1")
			s.leads(second, "store-web-2")
			s.leads(named, "shop-api")
			for _, c := range []string{"store-web-1", "store-web-2", "shop-api"} {
				s.reachable(c, true)
			}
		})
	}
}

func TestARenameLeavesTheOtherRoutes(t *testing.T) {
	t.Parallel()
	s := newRoutedStack(t)
	// Both stacks give their container the name shop-web-x-1.
	s.must("PUT", "/api/stacks/shop", map[string]any{"name": "shop", "compose": routedCompose + "  web-x: {image: \"shop/api:1\"}\n"})
	s.must("POST", "/api/stacks", map[string]any{"name": "shop-web", "compose": "services: {x: {image: \"shop/api:1\"}}\n"})
	s.must("POST", "/api/stacks/shop/down", nil)
	s.must("POST", "/api/stacks/shop-web/deploy", nil)
	s.docker.system = []docker.Container{{ID: "zz", Name: "shop-web-2", Networks: []string{}}} // started by hand meanwhile
	other, elsewhere, moved := s.route("other", "shop-web-x-1"), s.route("elsewhere", "shop-web-2"), s.route("moved", "shop-web-1")
	unknown := s.route("unknown", "shop-gone-1")
	s.must("PUT", "/api/routes/"+strconv.FormatInt(moved, 10), map[string]any{"name": "moved", "host": "moved.example.com", "kind": "container",
		"target": map[string]any{"container": "web", "port": 80, "upstream_tls": true}, "auth": "none", "enabled": true})
	check := func() {
		t.Helper()
		s.leads(other, "shop-web-x-1")
		s.leads(elsewhere, "shop-web-2")
		s.leads(moved, "web")
		s.leads(unknown, "shop-gone-1")
	}
	s.rename("shop", "store")
	check()
	// Stopped too, the other stack still has its name.
	s.rename("store", "shop")
	s.must("POST", "/api/stacks/shop-web/down", nil)
	s.rename("shop", "store")
	check()
}

// Caddy can be on a network of the app already, and a route that is off needs
// nothing: such a container is not put next to the other apps.
func TestADeploymentAttachesOnlyWhatARouteNeeds(t *testing.T) {
	t.Parallel()
	s := newRoutedStack(t)
	s.route("web", "shop-web-1")
	off := s.route("off", "shop-web-2")
	rt, err := s.store.GetRoute(t.Context(), off)
	if err != nil {
		t.Fatal(err)
	}
	rt.Enabled = false
	if err := s.store.UpdateRoute(t.Context(), rt); err != nil {
		t.Fatal(err)
	}
	again := func() {
		s.must("POST", "/api/stacks/shop/down", nil)
		s.must("POST", "/api/stacks/shop/deploy", nil)
	}
	again()
	s.reachable("shop-web-1", true)
	s.reachable("shop-web-2", false)
	s.reachable("shop-api", false)
	s.docker.system = []docker.Container{{ID: "ca", Name: "marineris-caddy", System: true, Networks: []string{"marineris-apps", "shop_default"}}}
	again()
	s.reachable("shop-web-1", false)
}
