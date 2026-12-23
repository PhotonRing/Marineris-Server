package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// goBack returns a service to its Previous image, and returns what is shown once
// it is over.
func (s *serviceEnv) goBack(service string) string {
	s.t.Helper()
	mustAccepted(s.t, s.admin, "/api/stacks/blog/services/"+service+"/return")
	s.srv.Wait()
	return updateShown(s.admin)
}

// previousShown is what the page of a stack says of the Previous image of a
// service: "none", "there" or "gone".
func previousShown(t *testing.T, c *client, stack, service string) string {
	t.Helper()
	for _, v := range mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["services"].([]any) {
		if s := v.(map[string]any); s["name"] == service {
			p, ok := s["previous_image"].(map[string]any)
			switch {
			case !ok:
				return "none"
			case p["gone"] == true:
				return "gone"
			}
			if at, err := time.Parse(time.RFC3339, fmt.Sprint(p["replaced_at"])); err != nil || at.IsZero() {
				t.Errorf("replaced at %v", p["replaced_at"])
			}
			return "there"
		}
	}
	t.Fatalf("no service %s in %s", service, stack)
	return ""
}

// availableShown is what the page says of the newer image of a service.
func availableShown(t *testing.T, c *client, stack, service string) string {
	t.Helper()
	for _, v := range mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["services"].([]any) {
		if s := v.(map[string]any); s["name"] == service {
			check := s["update_check"].(map[string]any)
			return fmt.Sprintf("%v %v", check["state"], check["left"])
		}
	}
	return ""
}

func TestAServiceReturnsToItsPreviousImage(t *testing.T) {
	t.Parallel()
	const format = "%s %s %s %v %s"
	s := newServiceEnv(t, "app , depends_on: [db]", "db ")
	if got := previousShown(t, s.admin, "blog", "app"); got != "none" {
		t.Errorf("before any update: %s", got)
	}
	s.newer("app", staysUp)
	s.newer("db", staysUp)
	if got := s.update(""); got != updates.Updated {
		t.Fatal(got)
	}
	if got := previousShown(t, s.admin, "blog", "app"); got != "there" {
		t.Errorf("after the update: %s", got)
	}
	before := s.containers()
	s.did()
	var steps []string
	s.engine.onReplace = func() { steps = append(steps, updateShown(s.admin)) }
	r := mustAccepted(t, s.admin, "/api/stacks/blog/services/app/return")
	if u := r.Body["update"].(map[string]any); u["return"] != true || u["step"] != updates.StepReturning || fmt.Sprint(u["services"], u["updated"]) != "[app] []" {
		t.Errorf("answered %v", u)
	}
	s.srv.Wait()
	if got := updateShown(s.admin); got != updates.Returned {
		t.Fatal(got)
	}
	wantList(t, "steps", steps, updates.StepReturning)
	wantList(t, "calls", s.did(), "replace [app]")
	wantList(t, "replaced", s.replaced(before), "app")
	kept := func(when string) {
		t.Helper()
		if runs, tag := s.engine.running("blog", "app"), s.engine.tagged(s.image("app")); runs != ran(0) || tag != ran(0) {
			t.Errorf("%s the app runs %s, and its name leads to %s", when, runs, tag)
		}
	}
	kept("after the return")
	wantList(t, "audit log", s.audited("stack.return", format),
		"admin stack.return.end blog true app: 202020202020 to 101010101010", "admin stack.return blog/app true app")
	if app, db := previousShown(t, s.admin, "blog", "app"), previousShown(t, s.admin, "blog", "db"); app != "none" || db != "there" {
		t.Errorf("Previous images: app %s, db %s", app, db)
	}
	if got := availableShown(t, s.admin, "blog", "app"); got != "update_available returned" {
		t.Errorf("the page says %s", got)
	}
	mustDo(t, s.admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
	kept(`after "Recreate"`)

	// Going forward again is an Update.
	if r := s.admin.do("POST", "/api/stacks/blog/services/app/return", nil); r.Status != http.StatusConflict || r.code() != "no_previous_image" {
		t.Errorf("a second return: %d %s", r.Status, r.Raw)
	}
	if got := s.update("app"); got != updates.Updated {
		t.Fatal(got)
	}
	if got := previousShown(t, s.admin, "blog", "app"); got != "there" {
		t.Errorf("after another update: %s", got)
	}
	if images, err := s.store.ServiceImages(t.Context(), "blog"); err != nil || images["app"].Left != nil {
		t.Errorf("after an update that succeeded: %+v %v", images["app"], err)
	}
}

func TestAReturnToAnImageThatDoesNotStartSaysSo(t *testing.T) {
	t.Parallel()
	for name, newerLife := range map[string][]moment{"the newer one works": staysUp, "neither works": {{state: "running"}, {after: time.Minute, state: "restarting"}}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ")
			s.newer("app", newerLife)
			if got := s.update(""); got != updates.Updated {
				t.Fatal(got)
			}
			s.engine.clock.mu.Lock()
			s.engine.clock.now = s.engine.clock.now.Add(time.Hour)
			s.engine.clock.mu.Unlock()
			s.engine.mu.Lock()
			s.engine.lives[ran(0)] = ends(time.Second, 4)
			s.engine.mu.Unlock()
			s.did()
			s.audited("", "")
			if got := s.goBack("app"); got != "return_failed (app: it stopped with exit code 4)" {
				t.Error(got)
			}
			wantList(t, "calls", s.did(), "replace [app]")
			if got := s.engine.running("blog", "app"); got != ran(0) {
				t.Errorf("the app runs %s", got)
			}
			if got := previousShown(t, s.admin, "blog", "app"); got != "none" {
				t.Errorf("Previous image: %s", got)
			}
			wantList(t, "audit log", s.audited("stack.return.end", "%s %s %s %v %s"),
				"admin stack.return.end blog false app: 202020202020 to 101010101010; app: it stopped with exit code 4")
		})
	}
}

func TestAReturnTakesTheServicesThatShareANamespaceAlong(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "vpn ")
	s.newer("vpn", staysUp)
	s.update("vpn")
	before := s.containers()
	if got := s.goBack("vpn"); got != updates.Returned {
		t.Fatal(got)
	}
	wantList(t, "cut off", s.engine.cutOff("blog"))
	wantList(t, "replaced", s.replaced(before), "browser", "vpn")
	if vpn, browser := s.engine.running("blog", "vpn"), s.engine.running("blog", "browser"); vpn != ran(1) || browser != ran(0) {
		t.Errorf("vpn runs %s, browser %s", vpn, browser)
	}
	if images, err := s.store.ServiceImages(t.Context(), "blog"); err != nil || images["browser"].Left != nil {
		t.Errorf("remembered of the one that follows: %+v %v", images["browser"], err)
	}
}

func TestAStoppedServiceReturnsWithoutBeingStarted(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.update("")
	s.engine.halt("blog", "exited", "app")
	if got := s.goBack("app"); got != updates.Returned || s.engine.stateOf("blog", "app") != "created" || s.engine.running("blog", "app") != ran(0) {
		t.Errorf("%s, %s", got, s.engine.stateOf("blog", "app"))
	}
}

func TestAPreviousImageThatIsGoneIsNotReturnedTo(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.update("")
	s.engine.loses(ran(0))
	if got := previousShown(t, s.admin, "blog", "app"); got != "gone" {
		t.Errorf("the page says %s", got)
	}
	if r := s.admin.do("POST", "/api/stacks/blog/services/app/return", nil); r.Status != http.StatusConflict || r.code() != "previous_image_gone" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if got := updateShown(s.admin); got != updates.Updated {
		t.Errorf("recorded: %s", got)
	}
}

// Another stack returned and moved the name, then someone recreated the
// service: it already runs its Previous image.
func TestAServiceThatRunsItsPreviousImageHasNothingToReturnTo(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.update("")
	if err := s.engine.tag(ran(0), s.image("app")); err != nil {
		t.Fatal(err)
	}
	mustDo(t, s.admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
	if got := previousShown(t, s.admin, "blog", "app"); got != "none" {
		t.Errorf("the page says %s", got)
	}
	if r := s.admin.do("POST", "/api/stacks/blog/services/app/return", nil); r.code() != "no_previous_image" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

// A return waits for the Updates before it, and looks again when its turn comes.
func TestAReturnWaitsForItsTurn(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]bool{"still there": false, "gone meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ")
			s.newer("app", staysUp)
			s.update("")
			other := s.registry.image("other:1")
			s.engine.has(other, imageNo(7), staysUp)
			s.engine.publishes(other, imageNo(8), staysUp)
			deployed(t, s.admin, "second", map[string]string{"app": "image: '" + other + "'"})
			begun, finish := make(chan struct{}), make(chan struct{})
			s.engine.onDownload = func() { close(begun); <-finish }
			mustAccepted(t, s.admin, "/api/stacks/second/update")
			<-begun
			r := mustAccepted(t, s.admin, "/api/stacks/blog/services/app/return")
			if u := r.Body["update"].(map[string]any); u["step"] != updates.StepWaiting || u["return"] != true {
				t.Errorf("answered %v", u)
			}
			if got := s.engine.running("blog", "app"); got != newerOf(0) {
				t.Errorf("while it waits the app runs %s", got)
			}
			if gone {
				s.engine.loses(ran(0))
			}
			close(finish)
			s.srv.Wait()
			images, err := s.store.ServiceImages(t.Context(), "blog")
			if err != nil {
				t.Fatal(err)
			}
			got, runs := updateShown(s.admin), s.engine.running("blog", "app")
			if !gone {
				if got != updates.Returned || runs != ran(0) || images["app"].Left == nil {
					t.Errorf("%s, runs %s, %+v", got, runs, images["app"])
				}
				return
			}
			// Nothing was done: nothing was left.
			if !strings.HasPrefix(got, updates.ReturnFailed) || runs != newerOf(0) || images["app"].Left != nil || images["app"].Previous == nil {
				t.Errorf("%s, runs %s, %+v", got, runs, images["app"])
			}
			if got := s.audited("stack.return.end", "%.0s%.0s%.0s%v %s"); len(got) != 1 || !strings.HasPrefix(got[0], "false nothing was replaced; app: ") {
				t.Errorf("audit log: %q", got)
			}
		})
	}
}

// What a restart in the middle needs is recorded before anything changes.
func TestAReturnIsRecordedBeforeItChangesAnything(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.update("")
	var u *store.Update
	s.engine.onReplace = func() { u, _ = s.store.GetUpdate(t.Context(), "blog") }
	s.goBack("app")
	if u == nil || !u.Return || u.Step != updates.StepReturning || u.Outcome != "" || len(u.Services) != 1 {
		t.Fatalf("recorded: %+v", u)
	}
	if app := u.Services[0]; app.Ran != ran(0) || app.New != newerOf(0) || !app.Replaced || app.State != updates.WasRunning {
		t.Errorf("recorded: %+v", app)
	}
}

// The image an Update failed with is remembered until one succeeds, with both
// image stores: the older one gives images another ID than their digest.
func TestTheImageOfAFailedUpdateIsRemembered(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, e *env, admin *client) {
		app, db := e.registry.image("app:1"), e.registry.image("db:1")
		e.engine.has(app, older, staysUp)
		e.engine.has(db, database, staysUp)
		deployed(t, admin, "blog", map[string]string{"app": "image: '" + app + "'", "db": "image: '" + db + "'"})
		e.engine.publishes(app, newer, staysUp)
		e.engine.publishes(db, database, staysUp)
		update := func(want string) {
			t.Helper()
			mustAccepted(t, admin, "/api/stacks/blog/update")
			e.srv.Wait()
			if got := updateShown(admin); !strings.HasPrefix(got, want) {
				t.Fatalf("%s, want %s", got, want)
			}
		}
		says := func(want string) {
			t.Helper()
			if got := availableShown(t, admin, "blog", "app"); got != want {
				t.Errorf("the page says %s, want %s", got, want)
			}
		}
		update(updates.Updated)
		broken := imageNo(9)
		e.engine.publishes(app, broken, unhealthy)
		update(updates.Returned)
		says("update_available update_failed")
		// The Previous image is still that of the last Update that succeeded.
		images, err := e.store.ServiceImages(t.Context(), "blog")
		if i := images["app"]; err != nil || i.Previous == nil || i.Previous.ID != older || i.Left == nil || !slices.Contains(i.Left.Digests, e.engine.digestOf(broken)) {
			t.Errorf("remembered: %+v %v", i, err)
		}
		if _, ok := images["db"]; ok {
			t.Errorf("remembered of the one that did not change: %+v", images["db"])
		}

		e.engine.publishes(app, imageNo(10), staysUp)
		checkNow(t, e, admin)
		says("update_available <nil>") // a newer one, not tried yet
		update(updates.Updated)
		says("up_to_date <nil>")
		if images, err := e.store.ServiceImages(t.Context(), "blog"); err != nil || images["app"].Left != nil {
			t.Errorf("after an update that succeeded: %+v %v", images["app"], err)
		}
	})
}

// The registry still gives the image that was left: with pull_policy: always,
// Compose would download it at each deployment.
func TestADeploymentDoesNotDownloadTheImageThatWasLeft(t *testing.T) {
	t.Parallel()
	for name, life := range map[string][]moment{"returned by hand": staysUp, "failed update": unhealthy} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app , pull_policy: always", "other , pull_policy: always")
			s.newer("app", life)
			s.update("app")
			if s.engine.running("blog", "app") == newerOf(0) {
				s.goBack("app")
			}
			s.newer("other", staysUp)
			for _, path := range []string{"services/app/recreate", "deploy"} {
				mustDo(t, s.admin, "POST", "/api/stacks/blog/"+path, nil)
				if runs, tag := s.engine.running("blog", "app"), s.engine.tagged(s.image("app")); runs != ran(0) || tag != ran(0) {
					t.Errorf("after %s the app runs %s, and its name leads to %s", path, runs, tag)
				}
			}
			if got := s.engine.running("blog", "other"); got != newerOf(1) {
				t.Errorf("the other service does not follow its file: it runs %s", got)
			}
			mustDo(t, s.admin, "POST", "/api/stacks/blog/rename", map[string]string{"name": "journal"})
			if got := s.engine.tagged(s.image("app")); got != ran(0) {
				t.Errorf("after a rename the name leads to %s", got)
			}
			if images, err := s.store.ServiceImages(t.Context(), "journal"); err != nil || images["app"].Left == nil {
				t.Errorf("after a rename: %+v %v", images, err)
			}
		})
	}
}

// What is remembered is that of an image name: it goes once another one is
// applied, or the service goes, and not before.
func TestWhatIsRememberedGoesWithTheImageName(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (s *serviceEnv, file func(app string, others ...string), remembered func(when, want string)) {
		s = newServiceEnv(t, "app , depends_on: [db]", "db ", "gone ")
		for _, name := range s.services {
			s.newer(name, staysUp)
		}
		s.update("")
		s.engine.publishes(s.image("db"), imageNo(9), unhealthy)
		s.update("db") // it fails: db has both a Previous image and one it left
		s.engine.publishes(s.registry.image("next:1"), imageNo(0x40), staysUp)
		file = func(app string, others ...string) {
			t.Helper()
			services := map[string]string{"app": "image: '" + s.registry.image(app) + "', depends_on: [db]"}
			for _, o := range others {
				name, image, _ := strings.Cut(o, "=")
				services[name] = "image: '" + s.registry.image(image) + "'"
			}
			mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": composeOf(services)})
		}
		remembered = func(when, want string) {
			t.Helper()
			images, err := s.store.ServiceImages(t.Context(), "blog")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, name := range s.services {
				if images[name].Previous != nil {
					got = append(got, name)
				}
				if images[name].Left != nil {
					got = append(got, name+" left")
				}
			}
			if strings.Join(got, ", ") != want {
				t.Errorf("%s: %q, want %q", when, got, want)
			}
		}
		remembered("at first", "app, db, db left, gone")
		return s, file, remembered
	}
	t.Run("deployed", func(t *testing.T) {
		t.Parallel()
		s, file, remembered := setup(t)
		file("next:1", "db=db:1")
		remembered("saved, not applied", "app, db, db left, gone")
		mustDo(t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
		remembered("applied", "db, db left")
		file("next:1", "db=next:1")
		mustDo(t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
		remembered("another image for db", "")
	})
	t.Run("one service recreated", func(t *testing.T) {
		t.Parallel()
		s, file, remembered := setup(t)
		file("next:1", "db=next:1", "gone=next:1")
		mustDo(t, s.admin, "POST", "/api/stacks/blog/services/db/recreate", nil)
		remembered("db alone", "app, gone")
		mustDo(t, s.admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
		remembered("app too", "gone")
	})
	t.Run("a service it needs", func(t *testing.T) {
		t.Parallel()
		s, file, remembered := setup(t)
		file("app:1", "db=next:1", "gone=gone:1")
		mustDo(t, s.admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
		remembered("app and the db it needs", "app, gone")
	})
	t.Run("deleted", func(t *testing.T) {
		t.Parallel()
		s, _, remembered := setup(t)
		mustDo(t, s.admin, "DELETE", "/api/stacks/blog", nil)
		remembered("with its stack", "")
	})
}

func TestAReturnByHandCutShortIsFinished(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cut func(s *serviceEnv)
		did []string // once resumed
	}{
		"during the replacement": {func(s *serviceEnv) { s.engine.onReplace = s.atStep(updates.StepReturning, 1, s.cut) }, []string{"replace [app]"}},
		"while it is watched":    {func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepReturning, 5, s.cut) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ")
			s.newer("app", staysUp)
			s.update("")
			tc.cut(s)
			mustAccepted(t, s.admin, "/api/stacks/blog/services/app/return")
			s.srv.Wait()
			s.restart()
			s.did()
			if got := updateShown(s.admin); got != updates.StepReturning {
				t.Fatalf("recorded at %s", got)
			}
			if got := s.resume(); got != updates.Returned {
				t.Error(got)
			}
			wantList(t, "calls", s.did(), tc.did...)
			s.wantReturnedByHand()
		})
	}
}

// wantReturnedByHand checks what a return of "app" by hand leaves.
func (s *serviceEnv) wantReturnedByHand() {
	s.t.Helper()
	if runs, tag := s.engine.running("blog", "app"), s.engine.tagged(s.image("app")); runs != ran(0) || tag != ran(0) {
		s.t.Errorf("the app runs %s, and its name leads to %s", runs, tag)
	}
	images, err := s.store.ServiceImages(s.t.Context(), "blog")
	if i := images["app"]; err != nil || i.Previous != nil || i.Left == nil || i.Left.Why != store.LeftByHand {
		s.t.Errorf("remembered: %+v %v", i, err)
	}
	if got := s.audited("stack.return.end", "%.0s%.0s%.0s%v %s"); len(got) != 1 || got[0] != "true app: 202020202020 to 101010101010" {
		s.t.Errorf("audit log: %q", got)
	}
}

func TestAReturnByHandThatWaitedIsMadeAfterARestart(t *testing.T) {
	t.Parallel()
	for name, unread := range map[string]bool{"its stack is read": false, "its stack cannot be read": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ")
			s.newer("app", staysUp)
			s.update("")
			other := s.registry.image("other:1")
			s.engine.has(other, imageNo(7), staysUp)
			s.engine.publishes(other, imageNo(8), staysUp)
			deployed(t, s.admin, "second", map[string]string{"app": "image: '" + other + "'"})
			begun, waits := make(chan struct{}), make(chan struct{})
			s.engine.onDownload = func() { close(begun); <-waits; s.cut() }
			mustAccepted(t, s.admin, "/api/stacks/second/update")
			<-begun
			mustAccepted(t, s.admin, "/api/stacks/blog/services/app/return")
			close(waits)
			s.srv.Wait()
			s.restart()
			if got := updateShown(s.admin); got != updates.StepWaiting {
				t.Fatalf("recorded at %s", got)
			}
			if !unread {
				if got := s.resume(); got != updates.Returned {
					t.Error(got)
				}
				s.wantReturnedByHand()
				return
			}
			if _, err := s.openDB().Exec("UPDATE stacks SET compose = '{' WHERE name = 'blog'"); err != nil {
				t.Fatal(err)
			}
			if err := s.srv.ResumeUpdates(t.Context()); err != nil {
				t.Fatal(err)
			}
			s.srv.Wait()
			u, err := s.store.GetUpdate(t.Context(), "blog")
			if err != nil || u.Outcome != updates.ReturnFailed || u.Failure != nil || u.ReturnFailure == nil {
				t.Errorf("recorded: %+v %v", u, err)
			}
			images, err := s.store.ServiceImages(t.Context(), "blog")
			if err != nil || images["app"].Previous == nil || images["app"].Left != nil || s.engine.running("blog", "app") != newerOf(0) {
				t.Errorf("remembered: %+v %v", images["app"], err)
			}
		})
	}
}
