package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// cut stops Marineris right now, from a hook of the Update: what it asked Docker
// for is still done, and nothing more is recorded.
func (s *serviceEnv) cut() {
	srv := s.srv
	go srv.Stop()
	for {
		if _, err := srv.updates.Start(context.Background(), updates.Request{Stack: "nothing"}); errors.Is(err, context.Canceled) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// restart starts Marineris again on the same data and the same Docker, without
// the hooks of the test.
func (s *serviceEnv) restart() {
	s.t.Helper()
	s.srv.Stop()
	s.engine.onDownload, s.engine.onReplace, s.engine.clock.onSleep = nil, nil, nil
	s.srv = New(s.srv.Deps)
	local := httptest.NewServer(s.srv.Handler(Local))
	s.t.Cleanup(local.Close)
	s.t.Cleanup(s.srv.Stop)
	s.admin.base, s.admin.origin = local.URL, local.URL
}

func (s *serviceEnv) resume() string {
	s.t.Helper()
	if err := s.srv.ResumeUpdates(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
	s.srv.Wait()
	return updateShown(s.admin)
}

// atStep calls do once, the nth time a hook runs during a step.
func (s *serviceEnv) atStep(step string, nth int, do func()) func() {
	return func() {
		if u, err := s.store.GetUpdate(context.Background(), "blog"); err != nil || u.Step != step {
			return
		}
		if nth--; nth == 0 {
			do()
		}
	}
}

const wasCut = " (<nil>: Marineris was restarted before the update was over)"

func TestAnUpdateCutShortIsFinishedOrReturned(t *testing.T) {
	t.Parallel()
	// "db" is replaced and watched first, then "app".
	for name, tc := range map[string]struct {
		life []moment // of the newer app
		cut  func(s *serviceEnv)
		step string // recorded when it was cut
		want string
		runs func(int) string
		did  []string // once resumed
	}{
		"before the download": {staysUp, func(s *serviceEnv) { s.engine.onDownload = s.atStep(updates.StepDownloading, 1, s.cut) },
			updates.StepDownloading, "download_failed" + wasCut, ran, nil},
		"during the download": {staysUp, func(s *serviceEnv) { s.engine.onDownload = s.atStep(updates.StepDownloading, 2, s.cut) },
			updates.StepDownloading, "download_failed" + wasCut, ran, nil},
		"during a replacement": {staysUp, func(s *serviceEnv) { s.engine.onReplace = s.atStep(updates.StepStarting, 1, s.cut) },
			updates.StepStarting, "returned" + wasCut, ran, []string{"replace [db]"}},
		"between two replacements": {staysUp, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepWatching, 1, s.cut) },
			updates.StepWatching, "returned" + wasCut, ran, []string{"replace [db]"}},
		"watching the last": {staysUp, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepWatching, 35, s.cut) },
			updates.StepWatching, "updated", newerOf, nil},
		"watching what fails later": {ends(20*time.Second, 5), func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepWatching, 35, s.cut) },
			updates.StepWatching, "returned (app: it stopped with exit code 5)", ran, []string{"replace [db]", "replace [app]"}},
		"during a return": {unhealthy, func(s *serviceEnv) { s.engine.onReplace = s.atStep(updates.StepReturning, 1, s.cut) },
			updates.StepReturning, "returned (app: its healthcheck fails)", ran, []string{"replace [db]", "replace [app]"}},
		"between two of a return": {unhealthy, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepReturning, 1, s.cut) },
			updates.StepReturning, "returned (app: its healthcheck fails)", ran, []string{"replace [app]"}},
		"watching a return": {unhealthy, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepReturning, 35, s.cut) },
			updates.StepReturning, "returned (app: its healthcheck fails)", ran, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app , depends_on: [db]", "db ")
			s.newer("app", tc.life)
			s.newer("db", staysUp)
			tc.cut(s)
			mustAccepted(t, s.admin, "/api/stacks/blog/update")
			s.srv.Wait()
			s.restart()
			s.did()
			if got := updateShown(s.admin); got != tc.step {
				t.Fatalf("recorded at %s, want %s", got, tc.step)
			}
			if got := s.resume(); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
			wantList(t, "calls", s.did(), tc.did...)
			for n, name := range s.services {
				if runs, tag := s.engine.running("blog", name), s.engine.tagged(s.image(name)); runs != tc.runs(n) || tag != tc.runs(n) {
					t.Errorf("%s runs %s, and its name leads to %s", name, runs, tag)
				}
			}
			p, err := s.store.PreviousImages(t.Context(), "blog")
			if want := map[bool]int{true: 2}[tc.want == updates.Updated]; err != nil || len(p) != want {
				t.Errorf("Previous images: %+v %v", p, err)
			}
			// An image is refused once it was judged, not for a restart.
			images, err := s.store.ServiceImages(t.Context(), "blog")
			if want := strings.HasPrefix(tc.want, "returned (app"); err != nil || (images["app"].Left != nil) != want || (images["db"].Left != nil) != want {
				t.Errorf("remembered: %+v %v", images, err)
			}
			// It is over: the stack may change again, and the next start does nothing.
			mustDo(t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
			s.did()
			s.restart()
			if got := s.resume(); got != tc.want {
				t.Errorf("after another restart: %s", got)
			}
			wantList(t, "calls after another restart", s.did())
		})
	}
}

// The result could not be recorded: it is found again.
func TestAnUpdateOverButNotRecordedIsConcluded(t *testing.T) {
	t.Parallel()
	for want, life := range map[string][]moment{"updated": staysUp, "returned (app: its healthcheck fails)": unhealthy} {
		s := newServiceEnv(t, "app , depends_on: [db]", "db ")
		s.newer("app", life)
		s.newer("db", staysUp)
		var last *store.Update
		s.engine.clock.onSleep = func() { last, _ = s.store.GetUpdate(context.Background(), "blog") }
		if got := s.update(""); got != want {
			t.Fatal(got)
		}
		before := s.containers()
		s.restart()
		if err := s.store.BeginUpdate(t.Context(), last); err != nil {
			t.Fatal(err)
		}
		if got := s.resume(); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		wantList(t, "replaced again", s.replaced(before))
	}
}

func TestATaskThatEndedWellIsNotRunAgain(t *testing.T) {
	t.Parallel()
	const app = "app , depends_on: {task: {condition: service_completed_successfully}}"
	for name, tc := range map[string]struct {
		life []moment // of the newer app
		cut  func(s *serviceEnv)
		want string
		did  []string
	}{
		"its Update": {staysUp, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepWatching, 5, s.cut) }, "updated", nil},
		"its return": {unhealthy, func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepReturning, 5, s.cut) }, "returned (app: its healthcheck fails)", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, app, "task ")
			s.engine.lives[ran(1)] = ends(0, 0)
			s.newer("app", tc.life)
			s.newer("task", ends(0, 0))
			tc.cut(s)
			mustAccepted(t, s.admin, "/api/stacks/blog/update")
			s.srv.Wait()
			s.restart()
			s.did()
			task := s.engine.containerOf("blog", "task")
			if got := s.resume(); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
			wantList(t, "calls", s.did(), tc.did...)
			if s.engine.containerOf("blog", "task") != task {
				t.Error("the task was run again")
			}
		})
	}
}

// Killed once the replacement of a task was recorded, and before it began.
func TestATaskNotReplacedYetIsLeftAlone(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: {task: {condition: service_completed_successfully}}", "task ")
	s.engine.lives[ran(1)] = ends(0, 0)
	s.newer("app", staysUp)
	s.newer("task", ends(0, 0))
	s.engine.onReplace = s.atStep(updates.StepStarting, 1, func() {
		s.engine.mu.Lock()
		s.engine.replaceErr[newerOf(1)] = context.Canceled
		s.engine.mu.Unlock()
		s.cut()
	})
	before := s.containers()
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	s.srv.Wait()
	s.restart()
	if got := s.resume(); got != "returned"+wasCut {
		t.Error(got)
	}
	wantList(t, "replaced", s.replaced(before))
	if got := s.engine.tagged(s.image("task")); got != ran(1) {
		t.Errorf("the name of the task leads to %s", got)
	}
}

// What is recorded as made may be gone by the time Marineris is back.
func TestContainersGoneMeanwhileAreReturned(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 1, s.cut)
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	s.srv.Wait()
	s.restart()
	s.engine.removes("blog")
	if got := s.resume(); got != "returned"+wasCut || s.engine.running("blog", "app") != ran(0) {
		t.Errorf("%s, the app runs %s", got, s.engine.running("blog", "app"))
	}
}

func TestAnUpdateCutShortKeepsWhatFollowsAndWhatWasStopped(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		hook func(s *serviceEnv)
		want string
		runs func(int) string
	}{
		"finished": {func(s *serviceEnv) { s.engine.clock.onSleep = s.atStep(updates.StepWatching, 35, s.cut) }, "updated", newerOf},
		// Killed while the follower is replaced.
		"returned": {func(s *serviceEnv) { s.engine.onReplace = s.atStep(updates.StepStarting, 2, s.cut) }, "returned" + wasCut, ran},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "vpn ", "halted , depends_on: [browser]")
			s.newer("vpn", staysUp)
			s.engine.has(s.image("browser"), imageNo(9), staysUp) // moved by another stack
			s.engine.halt("blog", "exited", "halted")
			tc.hook(s)
			mustAccepted(t, s.admin, "/api/stacks/blog/services/vpn/update")
			s.srv.Wait()
			s.restart()
			if name == "returned" { // a kill leaves the name there
				if err := s.engine.tag(ran(0), s.image("browser")); err != nil {
					t.Fatal(err)
				}
			}
			if got := s.resume(); got != tc.want {
				t.Fatal(got)
			}
			wantList(t, "cut off", s.engine.cutOff("blog"))
			if got := s.engine.running("blog", "vpn"); got != tc.runs(1) {
				t.Errorf("the vpn runs %s", got)
			}
			if got := s.engine.running("blog", "browser"); got != ran(0) {
				t.Errorf("the browser runs %s", got)
			}
			if got := s.engine.tagged(s.image("browser")); got != imageNo(9) {
				t.Errorf("the name another stack moved leads to %s", got)
			}
			if got := s.engine.stateOf("blog", "halted"); got != "exited" {
				t.Errorf("the stopped service is %s", got)
			}
		})
	}
}

// Neither a stopped service nor one that was failing makes the rest return.
func TestAStoppedServiceIsUpdatedOnceResumed(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [halted, broken]", "halted ", "broken ")
	s.engine.lives[ran(2)] = unhealthy
	for _, name := range s.services {
		s.newer(name, staysUp)
	}
	s.engine.replaceErr[newerOf(2)] = errors.New("exec: no such file")
	s.engine.halt("blog", "exited", "halted")
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 5, s.cut)
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	s.srv.Wait()
	s.restart()
	if got := s.resume(); got != "updated [broken: its healthcheck fails]" {
		t.Error(got)
	}
	if s.engine.running("blog", "halted") != newerOf(1) || s.engine.stateOf("blog", "halted") != "created" {
		t.Errorf("the stopped service runs %s and is %s", s.engine.running("blog", "halted"), s.engine.stateOf("blog", "halted"))
	}
}

// Everything is refused from the start, and Docker may take its time.
func TestResumingWaitsForDockerAndItsTurn(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	for _, name := range []string{"second", "third"} {
		mustDo(t, s.admin, "POST", "/api/stacks", map[string]any{"name": name, "compose": "services: {app: {image: '" + s.image("app") + "'}}\n"})
		mustDo(t, s.admin, "POST", "/api/stacks/"+name+"/deploy", nil)
	}
	begun, waits := make(chan struct{}), make(chan struct{})
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 1, func() { close(begun); <-waits; s.cut() })
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	<-begun
	mustAccepted(t, s.admin, "/api/stacks/second/update")
	close(waits)
	s.srv.Wait()
	s.restart()
	s.did()

	silent := &silentDocker{DockerAPI: s.docker, asked: make(chan struct{}), answers: make(chan struct{})}
	deps := s.srv.Deps
	deps.Docker = silent
	s.srv = New(deps)
	local := httptest.NewServer(s.srv.Handler(Local))
	t.Cleanup(local.Close)
	s.admin.base, s.admin.origin = local.URL, local.URL
	if err := s.srv.ResumeUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-silent.asked
	for _, name := range []string{"blog", "second"} {
		for _, path := range []string{"/deploy", "/down", "/update"} {
			if r := s.admin.do("POST", "/api/stacks/"+name+path, nil); r.code() != "update_running" {
				t.Errorf("%s%s before it is resumed: %d %s", name, path, r.Status, r.Raw)
			}
		}
	}
	wantList(t, "calls before Docker answers", s.did())
	close(silent.answers)
	mustAccepted(t, s.admin, "/api/stacks/third/update")
	s.srv.Wait()
	wantList(t, "calls", slices.DeleteFunc(s.did(), func(c string) bool { return strings.HasPrefix(c, "download") }), "replace:second [app]", "replace:third [app]")
	for _, name := range []string{"blog", "second", "third"} {
		if u, err := s.store.GetUpdate(t.Context(), name); err != nil || u.Outcome != updates.Updated || s.engine.running(name, "app") != newerOf(0) {
			t.Errorf("%s: %+v %v", name, u, err)
		}
	}
	if !strings.Contains(fmt.Sprint(s.log), "waits for Docker") {
		t.Error("the log does not say that it waits")
	}
}

// silentDocker does not answer List until answers is closed; asked is closed at
// the first try.
type silentDocker struct {
	DockerAPI
	asked, answers chan struct{}
}

func (d *silentDocker) List(ctx context.Context) ([]docker.Container, error) {
	select {
	case <-d.answers:
		return d.DockerAPI.List(ctx)
	default:
	}
	select {
	case <-d.asked:
	default:
		close(d.asked)
	}
	time.Sleep(time.Millisecond)
	return nil, errors.New("connection refused")
}
