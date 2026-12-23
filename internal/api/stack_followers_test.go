package api

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// withFollowers are services that use the namespaces of "vpn", directly or not, and
// one that only starts after it.
var withFollowers = []string{"browser , network_mode: 'service:vpn'", "debug , pid: 'service:browser'", "memory , ipc: 'service:vpn'", "other , depends_on: [vpn]", "vpn "}

// recreations are the ways to recreate the service "vpn" alone.
var recreations = map[string]func(*serviceEnv) resp{
	"recreate": func(s *serviceEnv) resp {
		return s.admin.do("POST", "/api/stacks/blog/services/vpn/recreate", nil)
	},
	"save and recreate": func(s *serviceEnv) resp {
		return s.admin.do("PUT", "/api/stacks/blog/services/vpn", map[string]any{"restart": "always", "deploy": true})
	},
}

func TestServicesThatShareANamespaceAreRecreatedToo(t *testing.T) {
	t.Parallel()
	for name, recreate := range recreations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, withFollowers...)
			s.engine.halt("blog", "exited", "memory")
			// Another stack has moved the name of the image of one of them.
			s.engine.has(s.image("browser"), imageNo(9), staysUp)
			before := s.containers()
			if r := recreate(s); r.Status != 200 {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			wantList(t, "cut off", s.engine.cutOff("blog"))
			wantList(t, "replaced", s.replaced(before), "browser", "debug", "memory", "vpn")
			if got := s.engine.running("blog", "browser"); got != ran(0) {
				t.Errorf("browser runs %s", got)
			}
			if got := s.engine.tagged(s.image("browser")); got != imageNo(9) {
				t.Errorf("the name another stack moved now leads to %s", got)
			}
			if got := s.engine.stateOf("blog", "memory"); got != "created" {
				t.Errorf("the stopped service is %s", got)
			}
			wantList(t, "audit log", s.audited("stack.recreate", "%s %s %s %v %s"), "admin stack.recreate blog/vpn true recreated too: browser, debug, memory")
		})
	}
}

func TestAServiceWithoutFollowersIsRecreatedAlone(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, withFollowers...)
	for service, want := range map[string][]string{"other": {"other"}, "debug": {"debug"}, "browser": {"browser", "debug"}} {
		before := s.containers()
		mustDo(t, s.admin, "POST", "/api/stacks/blog/services/"+service+"/recreate", nil)
		wantList(t, "replaced with "+service, s.replaced(before), want...)
		wantList(t, "cut off", s.engine.cutOff("blog"))
	}
}

// What the recreation is about is done; the answer and the audit log say which
// service is not.
func TestAFollowerThatCannotBeRecreatedIsNamed(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, withFollowers...)
	s.engine.replaceErr[ran(0)] = errors.New("no space left on device")
	r := s.admin.do("POST", "/api/stacks/blog/services/vpn/recreate", nil)
	if r.Status != 502 || !strings.Contains(string(r.Raw), "browser: no space left on device") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	got := s.audited("stack.recreate", "%[3]s %[4]v %[5]s")
	if len(got) != 1 || !strings.HasPrefix(got[0], "blog/vpn false recreated too: debug, memory; ") || !strings.Contains(got[0], "browser: no space left on device") {
		t.Errorf("audit log: %q", got)
	}
}

func TestARefusedRecreationLeavesTheFollowers(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, withFollowers...)
	st, err := s.store.GetStack(t.Context(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": strings.Replace(st.Compose, "vpn: {", "vpn: {privileged: true, ", 1)})
	before := s.containers()
	if r := s.admin.do("POST", "/api/stacks/blog/services/vpn/recreate", nil); r.Status == 200 {
		t.Errorf("recreated: %s", r.Raw)
	}
	wantList(t, "replaced", s.replaced(before))
}

// A follower is made from the saved file, as the service is: with the image that
// the file names by now. The rest of the file still waits.
func TestAFollowerGetsTheChangesOfTheFile(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "other ", "vpn ")
	next := s.registry.image("browser:2")
	s.engine.publishes(next, imageNo(7), staysUp)
	st, err := s.store.GetStack(t.Context(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	compose := strings.Replace(st.Compose, s.image("browser"), next, 1)
	pending := func() any {
		return mustDo(t, s.admin, "GET", "/api/stacks/blog/services", nil).Body["pending_changes"]
	}
	mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": compose})
	mustDo(t, s.admin, "POST", "/api/stacks/blog/services/vpn/recreate", nil)
	if got := s.engine.running("blog", "browser"); got != imageNo(7) {
		t.Errorf("browser runs %s", got)
	}
	if pending() != true {
		t.Error("the file counts as applied, though one service was left")
	}
	mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": compose + "# note\n"})
	mustDo(t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
	if pending() != false {
		t.Error("pending after Apply changes")
	}
}

func TestApplyingChangesOfOneServiceKeepsItsFollowers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	s := &serviceEnv{env: e, t: t, admin: admin, services: []string{"browser", "vpn"}}
	for n, name := range s.services {
		e.engine.has(s.image(name), ran(n), staysUp)
	}
	// Compose does not know that this one follows.
	compose := fmt.Sprintf("services:\n  browser: {image: '%s', network_mode: 'container:blog-vpn-1'}\n  vpn: {image: '%s'}\n", s.image("browser"), s.image("vpn"))
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": compose})
	mustAccept(t, admin, "blog")
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	e.engine.has(s.image("vpn"), imageNo(8), staysUp)
	before := s.containers()
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	wantList(t, "replaced", s.replaced(before), "browser", "vpn")
	wantList(t, "cut off", e.engine.cutOff("blog"))
	if got := e.audited("stack.deploy", "%[5]s"); !slices.Contains(got, "recreated too: browser") {
		t.Errorf("audit log: %q", got)
	}
}

// Docker gives a container new namespaces each time it starts.
func TestFollowersJoinAServiceThatStartsAgain(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		calls []string
		want  []string // restarted besides
	}{
		"stop then start":            {[]string{"services/vpn/stop", "services/vpn/start"}, []string{"blog-browser-1", "blog-debug-1"}},
		"restart":                    {[]string{"services/vpn/restart"}, []string{"blog-browser-1", "blog-debug-1"}},
		"start while it runs":        {[]string{"services/vpn/start"}, nil},
		"stop, then start the stack": {[]string{"services/vpn/stop", "start"}, []string{"blog-browser-1", "blog-debug-1"}},
		"from the Containers page":   {[]string{"/api/containers/blog-vpn-1/restart"}, []string{"blog-browser-1", "blog-debug-1"}},
		"the stack":                  {[]string{"restart"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, withFollowers...)
			if name != "stop, then start the stack" && name != "the stack" {
				s.engine.halt("blog", "exited", "memory")
			}
			before := s.containers()
			for _, call := range tc.calls {
				if !strings.HasPrefix(call, "/") {
					call = "/api/stacks/blog/" + call
				}
				mustDo(t, s.admin, "POST", call, nil)
			}
			wantList(t, "replaced", s.replaced(before))
			wantList(t, "cut off", s.engine.cutOff("blog"))
			if name == "stop, then start the stack" {
				tc.want = []string{"blog-browser-1", "blog-debug-1", "blog-memory-1"}
			} else if name != "the stack" && s.engine.stateOf("blog", "memory") != "exited" {
				t.Error("the stopped service was started")
			}
			got := s.audited("container.restart", "%[3]s")
			got = slices.DeleteFunc(got, func(target string) bool { return target == "blog-vpn-1" })
			slices.Sort(got)
			wantList(t, "restarted too", got, tc.want...)
		})
	}
}

// The person is told before.
func TestAServiceTellsItsFollowers(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, withFollowers...)
	got := map[string]string{}
	for _, v := range mustDo(t, s.admin, "GET", "/api/stacks/blog/services", nil).Body["services"].([]any) {
		v := v.(map[string]any)
		got[fmt.Sprint(v["name"])] = fmt.Sprint(v["followers"])
	}
	for service, want := range map[string]string{"vpn": "[browser debug memory]", "browser": "[debug]", "debug": "[]", "other": "[]"} {
		if got[service] != want {
			t.Errorf("%s: %s, want %s", service, got[service], want)
		}
	}
}

// A rename takes the whole stack down first: its new containers all join those of
// the same deployment, and none is made twice.
func TestARenamedStackHasNoFollowerToRecreate(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, withFollowers...)
	mustDo(t, s.admin, "POST", "/api/stacks/blog/rename", map[string]any{"name": "diary"})
	wantList(t, "cut off", s.engine.cutOff("diary"))
	wantList(t, "recreated", slices.DeleteFunc(slices.Clone(s.stacks.calls), func(c string) bool { return !strings.HasPrefix(c, "replace") }))
	wantList(t, "renames in the audit log", s.audited("stack.rename", "%[3]s %[4]v %[5]s"), "blog true renamed to diary")
	if got := s.audited("stack.deploy", "%[3]s"); slices.Contains(got, "diary") {
		t.Errorf("deployments in the audit log: %q", got)
	}
}
