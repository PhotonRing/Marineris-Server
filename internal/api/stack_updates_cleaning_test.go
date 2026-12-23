package api

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// newest is what the registry gives after newerOf.
func newest(n int) string { return imageNo(0x30 + n) }

// updatedOnce is a server whose services were all updated: each runs newerOf and
// has ran as its Previous image. The registry then has newest, which lives as
// given.
func updatedOnce(t *testing.T, life []moment, services ...string) *serviceEnv {
	t.Helper()
	s := newServiceEnv(t, services...)
	for _, name := range s.services {
		s.newer(name, staysUp)
	}
	if got := s.update(""); got != updates.Updated {
		t.Fatal(got)
	}
	for n, name := range s.services {
		s.engine.publishes(s.image(name), newest(n), life)
	}
	s.wantDeleted("after the first update")
	return s
}

// wantDeleted checks all that Marineris asked to delete since the start: Docker
// refusing it is no excuse.
func (s *serviceEnv) wantDeleted(when string, want ...string) {
	s.t.Helper()
	s.srv.Wait()
	got := slices.Sorted(slices.Values(s.engine.deletions))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		s.t.Errorf("%s, deleted: %.20q, want %.20q", when, got, want)
	}
}

// begins records an operation of a stack that is not over.
func (s *serviceEnv) begins(stack, ran, tagged string) *store.Update {
	s.t.Helper()
	u := &store.Update{Stack: stack, Step: updates.StepReturning, Services: []store.UpdateService{{Name: "app", Image: "x", Ran: ran, Tagged: tagged}}}
	if err := s.store.BeginUpdate(s.t.Context(), u); err != nil {
		s.t.Fatal(err)
	}
	return u
}

// remembers gives a service a Previous image.
func (s *serviceEnv) remembers(stack, service, id string) {
	s.t.Helper()
	u := s.begins(stack, id, id)
	u.Step, u.Outcome = "", updates.Updated
	if err := s.store.EndUpdate(s.t.Context(), u, map[string]store.ServiceImages{service: {Previous: &store.PreviousImage{Name: "x", ID: id}}}); err != nil {
		s.t.Fatal(err)
	}
}

func TestAnUpdateDeletesTheFormerPreviousImage(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, staysUp, "app , depends_on: [db]", "db ")
	s.engine.has("unrelated:1", imageNo(0x50), staysUp)
	s.engine.has("unrelated:1", imageNo(0x51), staysUp) // the first one lost its name
	if got := s.update("app"); got != updates.Updated {
		t.Fatal(got)
	}
	s.wantDeleted("after a second update of the app", ran(0))
	if got := s.goBack("app"); got != updates.Returned {
		t.Fatal(got)
	}
	s.wantDeleted("after a return by hand", ran(0), newest(0))
	if got := s.update("app"); got != updates.Updated {
		t.Fatal(got)
	}
	s.wantDeleted("after going forward again", ran(0), newest(0))
	if got := previousShown(t, s.admin, "blog", "app"); got != "there" {
		t.Errorf("the Previous image: %s", got)
	}
}

func TestAFailedUpdateLeavesThePreviousImageThere(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, unhealthy, "app ")
	if got := s.update(""); got != "returned (app: its healthcheck fails)" {
		t.Fatal(got)
	}
	s.wantDeleted("after an update that failed", newest(0))
	if got := previousShown(t, s.admin, "blog", "app"); got != "there" {
		t.Errorf("the Previous image: %s", got)
	}
}

// When the image returned to does not start, nothing works: all of them stay.
func TestAReturnThatFailsDeletesNothing(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, unhealthy, "app ")
	s.engine.onReplace = func() {
		if updateShown(s.admin) == updates.StepReturning {
			s.engine.mu.Lock()
			defer s.engine.mu.Unlock()
			s.engine.lives[newerOf(0)] = ends(time.Second, 4)
		}
	}
	if got := s.update(""); got != "return_failed (app: its healthcheck fails) (app: it stopped with exit code 4)" {
		t.Fatal(got)
	}
	s.wantDeleted("after a return that failed")
	if previous, err := s.store.PreviousImages(t.Context(), "blog"); err != nil || previous["app"].ID != ran(0) {
		t.Errorf("Previous images: %+v %v", previous, err)
	}
}

func TestAnImageThatIsStillNeededIsNotDeleted(t *testing.T) {
	t.Parallel()
	for name, need := range map[string]func(s *serviceEnv){
		"it has a name": func(s *serviceEnv) { s.engine.has("mine:1", ran(0), staysUp) },
		"a stopped container of another stack": func(s *serviceEnv) {
			s.engine.containers = append(s.engine.containers, &engineContainer{id: "engine-x", stack: "elsewhere", service: "x", number: 1, image: "x", imageID: ran(0), state: "exited"})
		},
		"Previous image of another service":                func(s *serviceEnv) { s.remembers("blog", "other", ran(0)) },
		"Previous image of another stack":                  func(s *serviceEnv) { s.remembers("second", "app", ran(0)) },
		"an operation that is not over would return to it": func(s *serviceEnv) { s.begins("second", ran(0), imageNo(0x60)) },
		"an operation that is not over would name it":      func(s *serviceEnv) { s.begins("second", imageNo(0x60), ran(0)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := updatedOnce(t, staysUp, "app ")
			mustDo(t, s.admin, "POST", "/api/stacks", map[string]any{"name": "second", "compose": appCompose})
			need(s)
			if got := s.update(""); got != updates.Updated {
				t.Fatal(got)
			}
			s.wantDeleted("after the update")
			if !s.engine.onServer(ran(0)) {
				t.Error("the image is gone")
			}
		})
	}
}

// Two services of one image: it goes with the last that may return to it.
func TestAnImageSharedByServicesGoesWithTheLast(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	deployed(t, s.admin, "second", map[string]string{"app": "image: '" + s.image("app") + "'"})
	updateBoth := func(id string) {
		t.Helper()
		s.engine.publishes(s.image("app"), id, staysUp)
		s.update("")
		if id == newest(0) {
			s.wantDeleted("while the other stack may return to it")
		}
		mustAccepted(t, s.admin, "/api/stacks/second/update")
		s.srv.Wait()
	}
	updateBoth(newerOf(0))
	s.wantDeleted("after one update of each")
	updateBoth(newest(0))
	s.wantDeleted("after both", ran(0))
}

func TestARefusalToDeleteAnImageIsNoFailure(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, staysUp, "app ")
	s.engine.deleteErr = errors.New("conflict: unable to delete")
	if got := s.update(""); got != updates.Updated {
		t.Errorf("shown: %s", got)
	}
	s.wantDeleted("refused", ran(0))
	if !s.engine.onServer(ran(0)) {
		t.Error("the image is gone")
	}
	if got := s.audited("stack.update.end", "%.0s%.0s%.0s%v %s"); got[0] != "true app: 202020202020 to 303030303030" {
		t.Errorf("audit log: %q", got)
	}
}

// Once forgotten, a Previous image would stay for good.
func TestAForgottenPreviousImageIsDeleted(t *testing.T) {
	t.Parallel()
	next := func(s *serviceEnv, services ...string) {
		s.engine.publishes(s.registry.image("next:1"), imageNo(0x40), staysUp)
		file := map[string]string{}
		for _, name := range services {
			file[name] = "image: '" + s.registry.image("next:1") + "'"
		}
		if !slices.Contains(services, "db") {
			file["db"] = "image: '" + s.image("db") + "'"
		}
		mustDo(s.t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": composeOf(file)})
		s.wantDeleted("saved, not applied")
	}
	for name, tc := range map[string]struct {
		do   func(s *serviceEnv)
		want []string
	}{
		"another name is applied": {func(s *serviceEnv) {
			next(s, "app")
			mustDo(s.t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
		}, []string{ran(0)}},
		"to one service": {func(s *serviceEnv) {
			next(s, "app", "db")
			mustDo(s.t, s.admin, "POST", "/api/stacks/blog/services/db/recreate", nil)
		}, []string{ran(1)}},
		"the service goes": {func(s *serviceEnv) {
			next(s)
			mustDo(s.t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
		}, []string{ran(0)}},
		"the stack goes": {func(s *serviceEnv) {
			mustDo(s.t, s.admin, "DELETE", "/api/stacks/blog", nil)
		}, []string{ran(0), ran(1)}},
		"the stack is renamed": {func(s *serviceEnv) {
			mustDo(s.t, s.admin, "POST", "/api/stacks/blog/rename", map[string]string{"name": "journal"})
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := updatedOnce(t, staysUp, "app ", "db ")
			tc.do(s)
			s.wantDeleted(name, tc.want...)
		})
	}
}

func TestAnUpdateFinishedAfterARestartCleansToo(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, staysUp, "app ")
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 5, s.cut)
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	s.srv.Wait()
	s.restart()
	s.wantDeleted("cut short")
	if got := s.resume(); got != updates.Updated {
		t.Fatal(got)
	}
	s.wantDeleted("once finished", ran(0))
}
