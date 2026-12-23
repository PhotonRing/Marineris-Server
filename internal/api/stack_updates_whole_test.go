package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// Images of the stack "blog" below, by the place of the service: what it runs
// at first, and what the registry gives once there is something newer.
func ran(n int) string     { return imageNo(0x10 + n) }
func newerOf(n int) string { return imageNo(0x20 + n) }

// serviceEnv is a server with the stack "blog" deployed, whose services are
// given by name with the rest of their definition. The image of each is in the
// fake registry, which has nothing newer yet.
type serviceEnv struct {
	*env
	t        *testing.T
	admin    *client
	services []string
}

func newServiceEnv(t *testing.T, services ...string) *serviceEnv {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	s := &serviceEnv{env: e, t: t, admin: admin}
	compose := "services:\n"
	for n, service := range services {
		name, rest, _ := strings.Cut(service, " ")
		s.services = append(s.services, name)
		e.engine.has(s.image(name), ran(n), staysUp)
		e.engine.publishes(s.image(name), ran(n), staysUp)
		compose += fmt.Sprintf("  %s: {image: '%s'%s}\n", name, s.image(name), rest)
	}
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": compose})
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	s.registry.requests()
	return s
}

func (s *serviceEnv) image(service string) string { return s.registry.image(service + ":1") }

func (s *serviceEnv) no(service string) int { return slices.Index(s.services, service) }

// newer makes the registry publish a newer image for a service.
func (s *serviceEnv) newer(service string, life []moment) {
	s.engine.publishes(s.image(service), newerOf(s.no(service)), life)
}

func mustAccepted(t *testing.T, c *client, path string) resp {
	t.Helper()
	r := c.do("POST", path, nil)
	if r.Status != http.StatusAccepted {
		t.Fatalf("%s: %d %s", path, r.Status, r.Raw)
	}
	return r
}

// update makes the Update of the stack, or of one service, and returns what is
// shown once it is over.
func (s *serviceEnv) update(service string) string {
	s.t.Helper()
	path := "/api/stacks/blog/update"
	if service != "" {
		path = "/api/stacks/blog/services/" + service + "/update"
	}
	mustAccepted(s.t, s.admin, path)
	s.srv.Wait()
	return updateShown(s.admin)
}

// containers are those of the services, by name.
func (s *serviceEnv) containers() map[string]string {
	out := map[string]string{}
	for _, name := range s.services {
		out[name] = s.engine.containerOf("blog", name)
	}
	return out
}

// replaced returns the services whose container is no longer the one before.
func (s *serviceEnv) replaced(before map[string]string) (out []string) {
	for _, name := range s.services {
		if s.engine.containerOf("blog", name) != before[name] {
			out = append(out, name)
		}
	}
	return out
}

// did returns the downloads and replacements since the last time.
func (s *serviceEnv) did() (out []string) {
	for _, call := range s.stacks.calls {
		if strings.HasPrefix(call, "download:") || strings.HasPrefix(call, "replace") {
			out = append(out, strings.Replace(call, ":blog", "", 1))
		}
	}
	s.stacks.calls = nil
	return out
}

func wantList(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestAStackIsUpdatedOnlyWhereTheImageChanged(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [db]", "db ", "cache ")
	s.newer("app", staysUp)
	before := s.containers()
	if got := s.update(""); got != updates.Updated {
		t.Fatal(got)
	}
	wantList(t, "replaced", s.replaced(before), "app")
	wantList(t, "calls", s.did(), "download [app]", "replace [app]")
	u := mustDo(t, s.admin, "GET", "/api/stacks/blog/services", nil).Body["update"].(map[string]any)
	if got := fmt.Sprint(u["services"], u["updated"]); got != "[db app cache] [app]" {
		t.Errorf("services and updated: %s", got)
	}
	if p, err := s.store.PreviousImages(t.Context(), "blog"); err != nil || len(p) != 1 || p["app"].ID != ran(0) {
		t.Errorf("Previous images: %+v %v", p, err)
	}

	before = s.containers()
	if got := s.update(""); got != updates.UpToDate {
		t.Errorf("again: %s", got)
	}
	wantList(t, "replaced again", s.replaced(before))
	wantList(t, "calls again", s.did())
	if p, _ := s.store.PreviousImages(t.Context(), "blog"); p["app"].ID != ran(0) {
		t.Errorf("Previous images after an update that changed nothing: %+v", p)
	}
}

// Each service is replaced once those it needs have started properly, also when
// a service left alone is in between.
func TestServicesAreUpdatedInTheOrderOfTheirDependencies(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [between]", "between , depends_on: [db]", "db ")
	s.newer("app", staysUp)
	s.newer("db", healthyAfter(time.Minute))
	var db []string
	s.engine.onReplace = func() {
		for _, c := range s.engine.list() {
			if c.Stack == "blog" && c.Service == "db" {
				db = append(db, c.Health)
			}
		}
	}
	if got := s.update(""); got != updates.Updated {
		t.Fatal(got)
	}
	wantList(t, "calls", s.did(), "download [db]", "download [app]", "replace [db]", "replace [app]")
	wantList(t, "health of db at each replacement", db, "", "healthy")
}

func TestServicesThatShareANamespaceFollow(t *testing.T) {
	t.Parallel()
	services := []string{"browser , network_mode: 'service:vpn'", "debug , pid: 'service:browser'", "memory , ipc: 'service:vpn'", "other , depends_on: [vpn]", "vpn "}
	for name, tc := range map[string]struct {
		asked string
		life  []moment
		want  string
	}{
		"the stack":             {"", staysUp, "updated"},
		"the service alone":     {"vpn", staysUp, "updated"},
		"a return, too":         {"vpn", unhealthy, "returned (vpn: its healthcheck fails)"},
		"a return of the stack": {"", unhealthy, "returned (vpn: its healthcheck fails)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, services...)
			s.newer("vpn", tc.life)
			// Another stack has moved the name of the image of one of them.
			s.engine.has(s.image("browser"), imageNo(9), unhealthy)
			before := s.containers()
			if got := s.update(tc.asked); got != tc.want {
				t.Fatal(got)
			}
			wantList(t, "cut off", s.engine.cutOff("blog"))
			wantList(t, "replaced", s.replaced(before), "browser", "debug", "memory", "vpn")
			for _, name := range []string{"browser", "debug", "memory", "other"} {
				if got := s.engine.running("blog", name); got != ran(s.no(name)) {
					t.Errorf("%s runs %s", name, got)
				}
			}
			if got := s.engine.tagged(s.image("browser")); got != imageNo(9) {
				t.Errorf("the name another stack moved now leads to %s", got)
			}
			if tc.asked != "" {
				u := mustDo(t, s.admin, "GET", "/api/stacks/blog/services", nil).Body["update"].(map[string]any)
				if got := fmt.Sprint(u["services"]); got != "[vpn]" {
					t.Errorf("services: %s", got)
				}
			}
			p, err := s.store.PreviousImages(t.Context(), "blog")
			if err != nil || p["browser"].ID != "" {
				t.Errorf("Previous images: %+v %v", p, err)
			}
		})
	}
}

// One that follows is judged too, and fails the Update.
func TestAFollowerThatDoesNotStartReturnsTheUpdate(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "vpn ")
	s.newer("vpn", staysUp)
	lives := func(life []moment) {
		s.engine.mu.Lock()
		defer s.engine.mu.Unlock()
		s.engine.lives[ran(0)] = life
	}
	s.engine.onReplace = func() {
		switch {
		case updateShown(s.admin) == updates.StepReturning:
			lives(staysUp)
		case s.engine.running("blog", "vpn") == newerOf(1):
			lives(ends(time.Second, 7)) // it does not get along with the newer one
		}
	}
	if got := s.update("vpn"); got != "returned (browser: it stopped with exit code 7)" {
		t.Fatal(got)
	}
	wantList(t, "cut off", s.engine.cutOff("blog"))
	if got := s.engine.running("blog", "vpn"); got != ran(1) {
		t.Errorf("the vpn runs %s", got)
	}
}

func TestWhatARegistryDoesNotSayIsDownloadedThenCompared(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "a ", "b ", "c ", "kept , pull_policy: never")
	for _, name := range []string{"a", "b"} {
		s.registry.refuse(s.image(name), http.StatusUnauthorized) // Docker may have another way
	}
	s.newer("a", staysUp)
	s.newer("kept", staysUp)
	before := s.containers()
	if got := s.update(""); got != updates.Updated {
		t.Fatal(got)
	}
	wantList(t, "calls", s.did(), "download [a]", "download [b]", "replace [a]")
	wantList(t, "replaced", s.replaced(before), "a")
	if asked := s.registry.requests(); slices.Contains(asked, s.image("kept")) {
		t.Errorf("asked for %q", asked)
	}
	// The answer to the check before is not one.
	s.registry.refuse(s.image("c"), http.StatusBadGateway)
	s.newer("c", staysUp)
	if got := s.update("c"); got != updates.Updated || s.engine.running("blog", "c") != newerOf(2) {
		t.Errorf("the registry was unavailable: %s", got)
	}
	s.did()
	if got := s.update("kept"); got != updates.UpToDate {
		t.Errorf("one that is never downloaded: %s", got)
	}
	wantList(t, "calls", s.did())
}

func TestAnImagePinnedByDigestIsLeftOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	pinned := e.registry.image("app") + "@" + older
	e.engine.has(pinned, older, staysUp)
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": "services: {app: {image: '" + pinned + "'}}\n"})
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	mustAccepted(t, admin, "/api/stacks/blog/update")
	e.srv.Wait()
	if got := updateShown(admin); got != updates.UpToDate || slices.ContainsFunc(e.stacks.calls, func(c string) bool { return strings.HasPrefix(c, "download:") }) {
		t.Errorf("%s, calls %q", got, e.stacks.calls)
	}
}

// A download that fails names its service, and undoes those before it.
func TestAFailedDownloadOfAStackPutsEveryTagBack(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "a ", "b ")
	s.newer("a", staysUp)
	s.newer("b", staysUp)
	s.engine.onDownload = func() {
		if s.engine.tagged(s.image("a")) == newerOf(0) {
			s.engine.mu.Lock()
			defer s.engine.mu.Unlock()
			s.engine.downloadErr = errors.New("connection reset by peer")
		}
	}
	before := s.containers()
	if got := s.update(""); got != "download_failed (b: connection reset by peer)" {
		t.Error(got)
	}
	wantList(t, "replaced", s.replaced(before))
	for n, name := range s.services {
		if got := s.engine.tagged(s.image(name)); got != ran(n) {
			t.Errorf("the name of %s leads to %s", name, got)
		}
	}
	wantList(t, "audit log", s.audited("stack.update.", "%s %s %s %v %s"), "admin stack.update.end blog false nothing was replaced; b: connection reset by peer", "admin stack.update.start blog true a, b")
}

func TestOneFailureReturnsEveryServiceOfTheUpdate(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [db]", "db ", "late , depends_on: [app]", "same ")
	s.newer("app", unhealthy)
	s.newer("db", staysUp)
	s.newer("late", staysUp)
	before := s.containers()
	if got := s.update(""); got != "returned (app: its healthcheck fails)" {
		t.Fatal(got)
	}
	// The turn of "late" had not come: its container never changed.
	wantList(t, "replaced", s.replaced(before), "app", "db")
	for n, name := range s.services {
		if runs, tag := s.engine.running("blog", name), s.engine.tagged(s.image(name)); runs != ran(n) || tag != ran(n) {
			t.Errorf("%s runs %s, and its name leads to %s", name, runs, tag)
		}
	}
	if p, err := s.store.PreviousImages(t.Context(), "blog"); err != nil || len(p) != 0 {
		t.Errorf("Previous images: %+v %v", p, err)
	}
}

// Two services of one image: each returns to what it ran.
func TestServicesOfOneImageReturnToWhatEachRan(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	image, oldest := e.registry.image("app:1"), imageNo(8)
	e.engine.has(image, oldest, staysUp)
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": "services: {a: {image: '" + image + "'}, b: {image: '" + image + "'}}\n"})
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	e.engine.has(image, older, staysUp)
	mustDo(t, admin, "POST", "/api/stacks/blog/services/b/recreate", nil)
	e.engine.publishes(image, newer, unhealthy)
	mustAccepted(t, admin, "/api/stacks/blog/update")
	e.srv.Wait()
	if got := updateShown(admin); !strings.HasPrefix(got, updates.Returned) {
		t.Fatal(got)
	}
	if a, b := e.engine.running("blog", "a"), e.engine.running("blog", "b"); a != oldest || b != older {
		t.Errorf("a runs %s, b runs %s", a, b)
	}
	if got := strings.Count(strings.Join(e.stacks.calls, ","), "download:"); got != 1 {
		t.Errorf("%d downloads", got)
	}
}

// A return goes to its end: nothing stays on an image that is undone.
func TestAReturnThatFailsReturnsTheOthersAllTheSame(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [db]", "db ")
	s.newer("app", unhealthy)
	s.newer("db", staysUp)
	s.engine.onReplace = func() {
		if updateShown(s.admin) == updates.StepReturning {
			s.engine.mu.Lock()
			defer s.engine.mu.Unlock()
			s.engine.lives[ran(1)] = ends(time.Second, 4)
		}
	}
	if got := s.update(""); got != "return_failed (app: its healthcheck fails) (db: it stopped with exit code 4)" {
		t.Fatal(got)
	}
	if got := s.engine.running("blog", "app"); got != ran(0) {
		t.Errorf("the app runs %s", got)
	}
	wantList(t, "audit log", s.audited("stack.update.", "%s %s %s %v %s"),
		"admin stack.update.return blog false db: 212121212121 to 111111111111, app: 202020202020 to 101010101010; db: it stopped with exit code 4",
		"admin stack.update.end blog false db: 111111111111 to 212121212121, app: 101010101010 to 202020202020; app: its healthcheck fails",
		"admin stack.update.start blog true db, app")
}

func TestTheUpdatesOfTheServerWaitForEachOther(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	for _, name := range []string{"second", "third"} {
		mustDo(t, s.admin, "POST", "/api/stacks", map[string]any{"name": name, "compose": "services: {app: {image: '" + s.image("app") + "'}}\n"})
		mustDo(t, s.admin, "POST", "/api/stacks/"+name+"/deploy", nil)
	}
	begun, finish := make(chan struct{}), make(chan struct{})
	s.engine.onDownload = func() {
		if s.engine.tagged(s.image("app")) == ran(0) {
			close(begun)
			<-finish
		}
	}
	step := func(stack string) string {
		u := mustDo(t, s.admin, "GET", "/api/stacks/"+stack+"/services", nil).Body["update"].(map[string]any)
		return fmt.Sprintf("%v/%v", u["step"], u["outcome"])
	}
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	<-begun
	for _, name := range []string{"second", "third"} {
		r := mustAccepted(t, s.admin, "/api/stacks/"+name+"/update")
		if got := r.Body["update"].(map[string]any)["step"]; got != updates.StepWaiting || step(name) != "waiting/<nil>" {
			t.Errorf("%s: %v, then %s", name, got, step(name))
		}
	}
	// One that waits refuses changes, and another Update.
	for _, path := range []string{"/deploy", "/update"} {
		if r := s.admin.do("POST", "/api/stacks/second"+path, nil); r.code() != "update_running" {
			t.Errorf("%s while it waits: %d %s", path, r.Status, r.Raw)
		}
	}
	if got := step("blog"); got != "downloading/<nil>" {
		t.Errorf("the first one: %s", got)
	}
	close(finish)
	s.srv.Wait()
	var order []string
	for _, call := range s.stacks.calls {
		if name, ok := strings.CutPrefix(call, "replace:"); ok {
			order = append(order, name)
		}
	}
	wantList(t, "replaced", order, "blog [app]", "second [app]", "third [app]")
	for _, name := range []string{"blog", "second", "third"} {
		if step(name) != "<nil>/updated" || s.engine.running(name, "app") != newerOf(0) {
			t.Errorf("%s: %s, runs %s", name, step(name), s.engine.running(name, "app"))
		}
	}
	// The name led to the newer image when the turn of the second one came.
	u, err := s.store.GetUpdate(t.Context(), "second")
	if err != nil || u.Services[0].Tagged != newerOf(0) || u.Services[0].Ran != ran(0) {
		t.Errorf("recorded: %+v %v", u, err)
	}
}

func TestStoppingMarinerisLeavesWhatWaitsRecorded(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	mustDo(t, s.admin, "POST", "/api/stacks", map[string]any{"name": "second", "compose": "services: {app: {image: '" + s.image("app") + "'}}\n"})
	mustDo(t, s.admin, "POST", "/api/stacks/second/deploy", nil)
	begun, finish := make(chan struct{}), make(chan struct{})
	s.engine.onDownload = func() { close(begun); <-finish }
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	<-begun
	mustAccepted(t, s.admin, "/api/stacks/second/update")
	done := make(chan struct{})
	go func() { s.srv.Stop(); close(done) }()
	for {
		if _, err := s.srv.updates.Start(t.Context(), updates.Request{Stack: "second"}); !errors.Is(err, store.ErrUpdateRunning) {
			break // the server refuses new ones
		}
		time.Sleep(time.Millisecond)
	}
	close(finish)
	<-done
	for stack, want := range map[string]string{"blog": updates.StepDownloading, "second": updates.StepWaiting} {
		if u, err := s.store.GetUpdate(t.Context(), stack); err != nil || u.Step != want || u.Outcome != "" {
			t.Errorf("%s: %+v %v", stack, u, err)
		}
	}
	if got := s.engine.running("second", "app"); got != ran(0) {
		t.Errorf("the second one runs %s", got)
	}
}

// Compose only puts new containers on the networks of the file.
func TestAnUpdateKeepsContainersOnTheAppsNetwork(t *testing.T) {
	t.Parallel()
	for name, life := range map[string][]moment{"updated": staysUp, "returned": unhealthy} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newRoutedStack(t)
			s.route("web", "shop-web-1")
			s.engine.attach("shop-web-2") // by hand, without a route
			s.engine.publishes("shop/web:1", imageNo(3), life)
			s.engine.publishes("shop/api:1", imageNo(2), staysUp)
			var watched []bool
			s.engine.clock.onSleep = func() {
				for _, c := range s.engine.list() {
					if c.Name == "shop-web-1" {
						watched = append(watched, c.Routable)
					}
				}
			}
			mustAccepted(t, s.admin, "/api/stacks/shop/update")
			s.srv.Wait()
			on := map[string]bool{}
			for _, c := range s.engine.list() {
				on[c.Name] = c.Routable
			}
			if !on["shop-web-1"] || !on["shop-web-2"] || on["shop-api"] {
				t.Errorf("on the apps network: %v", on)
			}
			// Its healthcheck may need it.
			if slices.Contains(watched, false) {
				t.Error("watched before it was back on the network")
			}
			u, err := s.store.GetUpdate(t.Context(), "shop")
			if err != nil || u.Outcome != name {
				t.Errorf("%+v %v", u, err)
			}
		})
	}
}

func TestAnUpdateIsAuditedFromItsStartToItsEnd(t *testing.T) {
	t.Parallel()
	const format = "%s %s %s %v %s"
	s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "vpn ")
	s.update("")
	wantList(t, "up to date", s.audited("stack.update", format),
		"admin stack.update.end blog true already up to date", "admin stack.update.start blog true vpn, browser")
	s.newer("vpn", staysUp)
	s.update("vpn")
	wantList(t, "updated", s.audited("stack.update", format)[:2],
		"admin stack.update.end blog true vpn: 111111111111 to 212121212121, browser: recreated with 101010101010", "admin stack.update.start blog/vpn true vpn")
	s.engine.publishes(s.image("vpn"), imageNo(0x31), unhealthy)
	s.update("vpn")
	wantList(t, "returned", s.audited("stack.update", format)[:3],
		"admin stack.update.return blog true vpn: 313131313131 to 212121212121, browser: recreated with 101010101010",
		"admin stack.update.end blog false vpn: 212121212121 to 313131313131, browser: recreated with 101010101010; vpn: its healthcheck fails",
		"admin stack.update.start blog/vpn true vpn")
}
