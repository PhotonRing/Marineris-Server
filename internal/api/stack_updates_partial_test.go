package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/updates"
)

const imageGone = "the previous image is no longer on the server"

// failsAfterAWhile is the life of a container that is watched for a moment.
var failsAfterAWhile = []moment{{state: "running", health: "starting"}, {after: 20 * time.Second, state: "running", health: "unhealthy"}}

// losesDuringTheWatch deletes images of the server as soon as an Update watches.
func (s *serviceEnv) losesDuringTheWatch(ids ...string) {
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 1, func() {
		for _, id := range ids {
			s.engine.loses(id)
		}
	})
}

// wantRuns checks what each service runs, and where the name of its image leads.
func (s *serviceEnv) wantRuns(want ...string) {
	s.t.Helper()
	for n, name := range s.services {
		if runs, tag := s.engine.running("blog", name), s.engine.tagged(s.image(name)); runs != want[n] || tag != want[n] {
			s.t.Errorf("%s runs %.20s, and its name leads to %.20s, want %.20s", name, runs, tag, want[n])
		}
	}
}

// remembered is what is known of the images of a service: "previous ID, left".
func (s *serviceEnv) remembered(service string) string {
	s.t.Helper()
	images, err := s.store.ServiceImages(s.t.Context(), "blog")
	if err != nil {
		s.t.Fatal(err)
	}
	previous, left := "none", "nothing"
	if p := images[service].Previous; p != nil {
		previous = p.ID
	}
	if l := images[service].Left; l != nil {
		left = l.Why
	}
	return previous + ", " + left
}

func (s *serviceEnv) wantRemembered(service, want string) {
	s.t.Helper()
	if got := s.remembered(service); got != want {
		s.t.Errorf("remembered of %s: %s, want %s", service, got, want)
	}
}

func TestAPreviousImageThatIsGoneDoesNotKeepTheOthersFromReturning(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ", "db ")
	s.newer("app", staysUp)
	s.newer("db", failsAfterAWhile)
	s.losesDuringTheWatch(ran(0))
	want := "return_failed (db: its healthcheck fails) (app: " + imageGone + "; still on the newer image: app; on the previous one: db)"
	if got := s.update(""); got != want {
		t.Errorf("shown: %s", got)
	}
	s.wantRuns(newerOf(0), ran(1))
	s.wantRemembered("app", "none, update_failed")
	s.wantRemembered("db", "none, update_failed")
	s.wantDeleted("after a return that failed")
	if got := s.audited("stack.update.return", "%.0s%.0s%.0s%v %s"); len(got) != 1 ||
		got[0] != "false app: stays on 202020202020, db: 212121212121 to 111111111111; app: "+imageGone+"; still on the newer image: app; on the previous one: db" {
		t.Errorf("audit log: %q", got)
	}
}

// The older Previous image is all there is to return to when the last one is gone.
func TestTheOlderPreviousImageStaysWhenTheLastOneIsGone(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, failsAfterAWhile, "app ")
	s.losesDuringTheWatch(newerOf(0))
	if got := s.update(""); !strings.HasPrefix(got, updates.ReturnFailed) {
		t.Fatal(got)
	}
	s.wantRemembered("app", ran(0)+", update_failed")
	s.engine.clock.onSleep = nil
	if got := s.goBack("app"); got != updates.Returned {
		t.Error(got)
	}
	s.wantRuns(ran(0))
}

// A service cut off from the one it shares a namespace with is recreated, though
// it can only keep its newer image.
func TestAFollowerWhoseImageIsGoneIsNotCutOffByAReturn(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "browser , network_mode: 'service:vpn'", "vpn ")
	s.newer("vpn", staysUp)
	s.newer("browser", failsAfterAWhile)
	s.engine.clock.onSleep = func() {
		if s.engine.running("blog", "browser") == newerOf(0) {
			s.engine.loses(ran(0))
		}
	}
	if got := s.update(""); !strings.HasPrefix(got, "return_failed (browser: its healthcheck fails) (browser: "+imageGone) {
		t.Errorf("shown: %s", got)
	}
	s.wantRuns(newerOf(0), ran(1))
	wantList(t, "cut off", s.engine.cutOff("blog"))
}

// flakyDocker does not answer some requests; the test decides which.
type flakyDocker struct {
	DockerAPI
	mu sync.Mutex
	// tag, when set, may fail a TagImage.
	tag func(id, name string) error
}

func (d *flakyDocker) TagImage(ctx context.Context, id, name string) error {
	d.mu.Lock()
	tag := d.tag
	d.mu.Unlock()
	if tag != nil {
		if err := tag(id, name); err != nil {
			return err
		}
	}
	return d.DockerAPI.TagImage(ctx, id, name)
}

// flaky starts Marineris again on a Docker that does not always answer.
func (s *serviceEnv) flaky() *flakyDocker {
	s.t.Helper()
	s.srv.Stop()
	d := &flakyDocker{DockerAPI: s.docker}
	deps := s.srv.Deps
	deps.Docker = d
	s.srv = New(deps)
	local := httptest.NewServer(s.srv.Handler(Local))
	s.t.Cleanup(local.Close)
	s.t.Cleanup(s.srv.Stop)
	s.admin.base, s.admin.origin = local.URL, local.URL
	return d
}

// silentFor makes Docker silent for some time from the start of a return.
func (s *serviceEnv) silentFor(d *flakyDocker, how time.Duration) {
	var until time.Time
	silent := errors.New("connection refused")
	d.tag = func(string, string) error {
		if until.IsZero() && updateShown(s.admin) == updates.StepReturning {
			until = s.engine.clock.Now().Add(how)
			s.docker.mu.Lock()
			s.docker.listErr = silent
			s.docker.mu.Unlock()
		}
		if s.engine.clock.Now().Before(until) {
			return silent
		}
		return nil
	}
	s.engine.clock.onSleep = func() {
		if !until.IsZero() && !s.engine.clock.Now().Before(until) {
			s.docker.mu.Lock()
			s.docker.listErr = nil
			s.docker.mu.Unlock()
		}
	}
}

func TestAReturnWaitsForDockerToAnswer(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ", "db ")
	d := s.flaky()
	s.newer("app", staysUp)
	s.newer("db", unhealthy)
	s.silentFor(d, time.Minute)
	if got := s.update(""); got != "returned (db: its healthcheck fails)" {
		t.Errorf("shown: %s", got)
	}
	s.wantRuns(ran(0), ran(1))
}

// Its image is still there: it is the one to return to later, by hand.
func TestAServiceThatCouldNotReturnKeepsItsImageToReturnTo(t *testing.T) {
	t.Parallel()
	s := updatedOnce(t, unhealthy, "app ")
	d := s.flaky()
	s.did()
	d.tag = func(id, _ string) error {
		if id == newerOf(0) && updateShown(s.admin) == updates.StepReturning {
			return errors.New("refused by the proxy")
		}
		return nil
	}
	if got := s.update(""); got != "return_failed (app: its healthcheck fails) (app: refused by the proxy; still on the newer image: app)" {
		t.Errorf("shown: %s", got)
	}
	s.wantRuns(newest(0))
	s.wantRemembered("app", newerOf(0)+", update_failed")
	// Nobody can return to the one before it any more.
	s.wantDeleted("after the return that failed", ran(0))
	if got := previousShown(t, s.admin, "blog", "app"); got != "there" {
		t.Errorf("Previous image: %s", got)
	}
	d.tag = nil
	if got := s.goBack("app"); got != updates.Returned {
		t.Error(got)
	}
	s.wantRuns(newerOf(0))
	s.wantRemembered("app", "none, update_failed")
	s.wantDeleted("after the return by hand", ran(0), newest(0))
}

// Docker silent for good does not hold the return for each service in turn.
func TestAReturnGivesUpOnADockerThatStaysSilent(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ", "db ", "cache ")
	d := s.flaky()
	for _, name := range s.services {
		s.newer(name, unhealthy)
	}
	s.silentFor(d, 7*time.Minute)
	began := s.engine.clock.Now()
	if got := s.update(""); !strings.HasPrefix(got, "return_failed (app: its healthcheck fails) (app: Docker does not answer: connection refused") {
		t.Errorf("shown: %s", got)
	}
	if took := s.engine.clock.Now().Sub(began); took > 8*time.Minute {
		t.Errorf("it took %s", took)
	}
	s.wantRemembered("app", ran(0)+", update_failed")
}

func TestAReturnCutShortSaysTheSameOnceResumed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cut        func(s *serviceEnv)
		why        string
		remembered string
	}{
		"during the return": {func(s *serviceEnv) {
			s.engine.onReplace = s.atStep(updates.StepReturning, 1, s.cut)
			s.losesDuringTheWatch(ran(0))
		}, " (db: its healthcheck fails)", "none, update_failed"},
		// Its image was never judged.
		"during the update": {func(s *serviceEnv) {
			s.engine.onReplace = s.atStep(updates.StepStarting, 2, func() { s.engine.loses(ran(0)); s.cut() })
		}, wasCut, "none, nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ", "db ")
			s.newer("app", staysUp)
			s.newer("db", failsAfterAWhile)
			tc.cut(s)
			mustAccepted(t, s.admin, "/api/stacks/blog/update")
			s.srv.Wait()
			s.restart()
			want := "return_failed" + tc.why + " (app: " + imageGone + "; still on the newer image: app; on the previous one: db)"
			if got := s.resume(); got != want {
				t.Errorf("shown: %s\nwant %s", got, want)
			}
			s.wantRuns(newerOf(0), ran(1))
			s.wantRemembered("app", tc.remembered)
		})
	}
}

// Its file cannot be read any more: nothing returns, and what each service ran
// is still there to return to.
func TestAnUpdateThatCannotBeReturnedAfterARestartKeepsTheImages(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ", "late , depends_on: [app]")
	s.newer("app", staysUp)
	s.newer("late", staysUp)
	s.engine.clock.onSleep = s.atStep(updates.StepWatching, 5, s.cut)
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	s.srv.Wait()
	s.restart()
	if _, err := s.openDB().Exec("UPDATE stacks SET compose = '{' WHERE name = 'blog'"); err != nil {
		t.Fatal(err)
	}
	if err := s.srv.ResumeUpdates(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.srv.Wait()
	u, err := s.store.GetUpdate(t.Context(), "blog")
	if err != nil || u.Outcome != updates.ReturnFailed || !strings.HasSuffix(u.ReturnFailure.Reason, "; still on the newer image: app; on the previous one: late") {
		t.Errorf("recorded: %+v %v", u, err)
	}
	s.wantRemembered("app", ran(0)+", nothing")
	s.wantRemembered("late", "none, nothing")
}

func TestAReturnByHandThatChangesNothingCanBeAskedAgain(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	s.newer("app", staysUp)
	s.update("")
	s.engine.replaceErr[ran(0)] = errors.New("exec: no such file")
	if got := s.goBack("app"); got != "return_failed (app: exec: no such file; still on the newer image: app)" {
		t.Errorf("shown: %s", got)
	}
	s.wantRemembered("app", ran(0)+", returned")
	delete(s.engine.replaceErr, ran(0))
	if got := s.goBack("app"); got != updates.Returned {
		t.Error(got)
	}
	s.wantRuns(ran(0))
}

// A stopped service that cannot return is no failure, but it has its image to
// return to all the same.
func TestAStoppedServiceThatCouldNotReturnKeepsItsImageToReturnTo(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app , depends_on: [halted]", "halted ")
	s.newer("app", unhealthy)
	s.newer("halted", staysUp)
	s.engine.halt("blog", "exited", "halted")
	s.engine.replaceErr[ran(1)] = errors.New("exec: no such file")
	if got := s.update(""); got != "returned (app: its healthcheck fails) [halted: exec: no such file]" {
		t.Errorf("shown: %s", got)
	}
	if got := s.engine.running("blog", "halted"); got != newerOf(1) {
		t.Errorf("the stopped service has %s", got)
	}
	s.wantRemembered("halted", ran(1)+", update_failed")
	if got := s.audited("stack.update.return", "%.0s%.0s%.0s%v %s"); len(got) != 1 || got[0] != "true halted: stays on 212121212121, app: 202020202020 to 101010101010" {
		t.Errorf("audit log: %q", got)
	}
}

// --- What is refused --------------------------------------------------------

func TestAReturnByHandKeepsWhatWasRefusedBefore(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	n.newer("app", staysUp)
	if got := n.night(); got != updates.Updated {
		t.Fatal(got)
	}
	n.engine.publishes(n.image("app"), newest(0), unhealthy)
	if got := n.night(); got != "returned (app: its healthcheck fails)" {
		t.Fatal(got)
	}
	if got := n.goBack("app"); got != updates.Returned {
		t.Fatal(got)
	}
	n.did()
	for name, offered := range map[string]string{"the one that failed": newest(0), "the one returned from": newerOf(0)} {
		n.engine.publishes(n.image("app"), offered, unhealthy)
		n.night()
		wantList(t, "calls at night with "+name, n.did())
		if got := availableShown(t, n.admin, "blog", "app"); got != "update_available update_failed" {
			t.Errorf("the page says %s", got)
		}
	}
	n.wantRuns(ran(0))

	// One that succeeds clears them all.
	n.engine.publishes(n.image("app"), imageNo(0x40), staysUp)
	if got := n.night(); got != updates.Updated {
		t.Fatal(got)
	}
	n.wantRemembered("app", ran(0)+", nothing")
}

func TestEveryImageThatFailedStaysRefused(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	for _, id := range []string{newerOf(0), newest(0)} {
		n.engine.publishes(n.image("app"), id, unhealthy)
		if got := n.night(); got != "returned (app: its healthcheck fails)" {
			t.Fatal(got)
		}
	}
	n.did()
	n.newer("app", unhealthy)
	n.night()
	wantList(t, "calls once the first one is back", n.did())
	images, err := n.store.ServiceImages(t.Context(), "blog")
	if err != nil || fmt.Sprint(images["app"].Left.Digests) != fmt.Sprint([]string{newerOf(0), newest(0)}) {
		t.Errorf("remembered: %+v %v", images["app"].Left, err)
	}
}

// --- What a service was -------------------------------------------------------

func TestAPausedServiceIsStartedAgainAfterItsUpdate(t *testing.T) {
	t.Parallel()
	for want, life := range map[string][]moment{updates.Updated: staysUp, "returned (app: its healthcheck fails)": unhealthy} {
		s := newServiceEnv(t, "app ")
		s.newer("app", life)
		s.engine.halt("blog", "paused", "app")
		if got := s.update(""); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		if got := s.engine.stateOf("blog", "app"); got != "running" {
			t.Errorf("%s: it is %s", want, got)
		}
	}
}

// --- The policy ---------------------------------------------------------------

// A setting becomes unsafe while the Update runs, because the stack whose volume
// it is was locked meanwhile: the services return all the same.
func TestAReturnIsNotJudgedAgain(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		life []moment
		lock func(s *serviceEnv, lock func()) // when the volume becomes the Owner's
		want string
	}{
		// "db" is watched first, for 30 seconds.
		"while it is watched": {failsAfterAWhile, func(s *serviceEnv, lock func()) {
			s.engine.clock.onSleep = s.atStep(updates.StepWatching, 35, lock)
		}, "returned (app: its healthcheck fails)"},
		"before a replacement": {staysUp, func(s *serviceEnv, lock func()) {
			s.engine.clock.onSleep = s.atStep(updates.StepWatching, 5, lock)
		}, "returned (app: "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app , depends_on: [db]", "db ")
			mustDo(t, s.admin, "POST", "/api/stacks", stackBody(volumeCompose, usbEnv))
			mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": "services:\n  app: {image: '" + s.image("app") + "', volumes: ['v:/v'], depends_on: [db]}\n" +
				"  db: {image: '" + s.image("db") + "'}\nvolumes: {v: {external: true, name: home_data}}\n"})
			mustDo(t, s.admin, "POST", "/api/stacks/blog/deploy", nil)
			s.newer("app", tc.life)
			s.newer("db", staysUp)
			tc.lock(s, func() { mustAccept(t, s.admin, "home") })
			if got := s.update(""); !strings.HasPrefix(got, tc.want) || strings.Contains(got, updates.ReturnFailed) {
				t.Errorf("%s, want %s", got, tc.want)
			}
			s.wantRuns(ran(0), ran(1))
			// The next one is judged.
			if r := s.admin.do("POST", "/api/stacks/blog/update", nil); r.code() != "waits_for_owner" {
				t.Errorf("the next update: %d %s", r.Status, r.Raw)
			}
		})
	}
}
