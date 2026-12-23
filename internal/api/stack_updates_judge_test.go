package api

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/updates"
)

// taskCompose is a stack whose database waits for the end of the app: the app
// is a one-shot task.
const taskCompose = "services:\n  app:\n    image: " + appImage + "\n  db:\n    image: " + dbImage +
	"\n    depends_on:\n      app: {condition: service_completed_successfully}\n"

var (
	unhealthy = []moment{{state: "running", health: "unhealthy"}}
	starting  = []moment{{state: "running", health: "starting"}}
	restarts  = []moment{{state: "restarting", restarts: 4}}
)

// ends is the life of a container that ends.
func ends(after time.Duration, code int) []moment {
	return []moment{{state: "running"}, {after: after, state: "exited", exitCode: code}}
}

// healthyAfter is the life of a container whose healthcheck passes late.
func healthyAfter(d time.Duration) []moment {
	return []moment{{state: "running", health: "starting"}, {after: d, state: "running", health: "healthy"}}
}

func TestAHealthcheckHasTheTimeItNeeds(t *testing.T) {
	t.Parallel()
	const s = time.Second
	for name, tc := range map[string]struct {
		check docker.Healthcheck
		limit time.Duration
		said  string
	}{
		"its own":            {docker.Healthcheck{StartPeriod: 10 * s, Interval: 5 * s, Timeout: 4 * s, Retries: 2}, 28 * s, "28 seconds"},
		"Docker's defaults":  {docker.Healthcheck{}, 180 * s, "3 minutes"},
		"some of them":       {docker.Healthcheck{Interval: 10 * s}, 120 * s, "2 minutes"},
		"no more than 5 min": {docker.Healthcheck{StartPeriod: time.Hour}, 300 * s, "5 minutes"},
		"absurd values":      {docker.Healthcheck{Interval: 1 << 62, Timeout: 1 << 62, Retries: 1 << 40}, 300 * s, "5 minutes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for life, want := range map[time.Duration]string{
				tc.limit - s: updates.Updated,
				tc.limit + s: "returned (app: it was not healthy after " + tc.said + ")",
			} {
				e, admin := updateEnv(t, staysUp, healthyAfter(life))
				e.engine.healthchecks[newer] = tc.check
				if got := updateApp(t, e, admin); got != want {
					t.Errorf("healthy after %s: %s, want %s", life, got, want)
				}
			}
		})
	}
}

func TestAOneShotTaskIsJudgedOnItsEnd(t *testing.T) {
	t.Parallel()
	const m = time.Minute
	for name, tc := range map[string]struct {
		older, newer []moment
		want         string
	}{
		"code 0":                       {ends(0, 0), ends(m, 0), "updated"},
		"code 0 after 29 minutes":      {ends(0, 0), ends(29*m, 0), "updated"},
		"another code":                 {ends(0, 0), ends(m, 3), "returned (app: it ended with exit code 3)"},
		"never ends":                   {ends(0, 0), staysUp, "returned (app: it had not ended after 30 minutes)"},
		"its healthcheck is not asked": {ends(0, 0), []moment{{state: "running", health: "unhealthy"}, {after: m, state: "exited", health: "unhealthy"}}, "updated"},
		"tried again by its policy":    {ends(0, 0), []moment{{state: "running"}, {after: m, state: "restarting", exitCode: 1}, {after: 2 * m, state: "exited", restarts: 1}}, "updated"},
		"the return fails too":         {ends(m, 4), ends(m, 3), "return_failed (app: it ended with exit code 3) (app: it ended with exit code 4)"},
		"it had failed before":         {ends(0, 1), ends(m, 3), "updated [app: it ended with exit code 3]"},
		"it had failed, and ends well": {ends(0, 1), ends(m, 0), "updated"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, taskCompose, 1, tc.older, tc.newer)
			if got := updateApp(t, e, admin); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

func TestAServiceFailingBeforeCausesNoReturn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		older, newer []moment
		want         string
	}{
		"unhealthy, still is":            {unhealthy, unhealthy, "updated [app: its healthcheck fails]"},
		"unhealthy, repaired":            {unhealthy, becomesHealthy, "updated"},
		"unhealthy, never healthy again": {unhealthy, starting, "updated [app: it was not healthy after 3 minutes]"},
		"restarting, still is":           {restarts, restarts, "updated [app: it restarted]"},
		"restarting, repaired":           {restarts, staysUp, "updated"},
		"restarting, seen in between":    {[]moment{{state: "running", restarts: 4}}, restarts, "updated [app: it restarted]"},
		"restarting, now stops":          {restarts, ends(time.Second, 2), "updated [app: it stopped with exit code 2]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnv(t, tc.older, tc.newer)
			if got := updateApp(t, e, admin); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
			if got := e.engine.running("blog", "app"); got != newer {
				t.Errorf("it runs %s", got)
			}
		})
	}
	t.Run("its container cannot be made", func(t *testing.T) {
		t.Parallel()
		e, admin := updateEnv(t, unhealthy, staysUp)
		e.engine.replaceErr[newer] = errors.New("exec: no such file")
		if got := updateApp(t, e, admin); got != "updated [app: exec: no such file]" {
			t.Error(got)
		}
	})
}

// A container that restarted once, long ago, works.
func TestAnOldRestartIsNoFailure(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, []moment{{state: "running", restarts: 1}}, restarts)
	_ = e.engine.clock.Sleep(t.Context(), time.Hour)
	e.engine.has(appImage, older, staysUp) // the return is not what is tested
	if got := updateApp(t, e, admin); got != "returned (app: it restarted)" {
		t.Error(got)
	}
}

func TestAStoppedServiceStaysStopped(t *testing.T) {
	t.Parallel()
	for state, life := range map[string][]moment{"exited": ends(0, 1), "created": staysUp} {
		e, admin := updateEnv(t, staysUp, life) // as given, it would fail
		e.engine.halt("blog", state, "app")
		if got := updateApp(t, e, admin); got != updates.Updated {
			t.Errorf("%s: %s", state, got)
		}
		if image, now := e.engine.running("blog", "app"), e.engine.stateOf("blog", "app"); image != newer || now != "created" {
			t.Errorf("%s: its container has %s and is %s", state, image, now)
		}
		// It runs the newer image at its next start: the older one can come back.
		if p, err := e.store.PreviousImages(t.Context(), "blog"); err != nil || p["app"].ID != older {
			t.Errorf("%s: Previous images %+v %v", state, p, err)
		}
	}
}

func TestEveryContainerOfAServiceHasToStart(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		others map[string][]moment // from the second container on, by image
		want   string
	}{
		"all do":              {nil, "updated"},
		"one does not":        {map[string][]moment{newer: ends(20*time.Second, 1)}, "returned (app: it stopped with exit code 1)"},
		"one takes longer":    {map[string][]moment{newer: healthyAfter(2 * time.Minute)}, "updated"},
		"one failed before":   {map[string][]moment{older: unhealthy, newer: unhealthy}, "updated [app: its healthcheck fails]"},
		"nor after a return":  {map[string][]moment{older: ends(time.Second, 5), newer: unhealthy}, "return_failed (app: its healthcheck fails) (app: it stopped with exit code 5)"},
		"one ended long ago":  {map[string][]moment{older: ends(0, 0), newer: staysUp}, "updated"},
		"one does not at all": {map[string][]moment{newer: {{state: "created"}}}, "returned (app: it had not started after 5 minutes)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, appCompose, 3, staysUp, staysUp)
			for image, life := range tc.others {
				e.engine.others[image] = life
			}
			if got := updateApp(t, e, admin); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

func TestThePreviousImageIsJudgedByTheSameRules(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, starting, unhealthy)
	e.engine.healthchecks[older] = docker.Healthcheck{Interval: 10 * time.Second, Timeout: 5 * time.Second, Retries: 1}
	if got := updateApp(t, e, admin); got != "return_failed (app: its healthcheck fails) (app: it was not healthy after 15 seconds)" {
		t.Error(got)
	}
}

// Docker silent for a while is not a service that fails, even past the time its
// healthcheck needs.
func TestDockerMayBeSilentForAWhile(t *testing.T) {
	t.Parallel()
	for silence, want := range map[time.Duration]string{
		time.Minute: updates.Updated,
		time.Hour:   "returned (app: Docker does not answer: connection refused)",
	} {
		e, admin := updateEnv(t, staysUp, healthyAfter(3*time.Second))
		e.engine.healthchecks[newer] = docker.Healthcheck{Interval: time.Second, Timeout: time.Second, Retries: 3}
		began := e.engine.clock.Now()
		e.engine.clock.onSleep = func() {
			e.docker.inspectErr = nil
			if e.engine.running("blog", "app") == newer && e.engine.clock.Now().Sub(began) < silence {
				e.docker.inspectErr = errors.New("connection refused")
			}
		}
		if got := updateApp(t, e, admin); got != want {
			t.Errorf("silent for %s: %s, want %s", silence, got, want)
		}
	}
}

// apartCompose is a stack of two services that do not need each other.
const apartCompose = "services:\n  app:\n    image: " + appImage + "\n  db:\n    image: " + dbImage + "\n"

// Each service of an Update is judged on what it was.
func TestServicesOfOneUpdateAreJudgedEachOnItsOwn(t *testing.T) {
	t.Parallel()
	newerDB := imageNo(4)
	for name, tc := range map[string]struct {
		dbLife []moment
		want   string
	}{
		"the one that worked does":     {healthyAfter(time.Minute), "updated [app: its healthcheck fails]"},
		"the one that worked does not": {ends(20*time.Second, 1), "returned (db: it stopped with exit code 1) [app: its healthcheck fails]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, apartCompose, 1, unhealthy, unhealthy)
			e.engine.publishes(dbImage, newerDB, tc.dbLife)
			if _, err := e.srv.updates.Start(t.Context(), updates.Request{Stack: "blog", Services: []string{"app", "db"}, Actor: "admin"}); err != nil {
				t.Fatal(err)
			}
			e.srv.Wait()
			if got := updateShown(admin); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
	t.Run("a stopped one stays so after a return", func(t *testing.T) {
		t.Parallel()
		e, admin := updateEnvOf(t, apartCompose, 1, staysUp, staysUp)
		e.engine.halt("blog", "exited", "app")
		e.engine.publishes(dbImage, newerDB, unhealthy)
		if _, err := e.srv.updates.Start(t.Context(), updates.Request{Stack: "blog", Services: []string{"app", "db"}, Actor: "admin"}); err != nil {
			t.Fatal(err)
		}
		e.srv.Wait()
		if got := updateShown(admin); got != "returned (db: its healthcheck fails)" {
			t.Error(got)
		}
		if image, state := e.engine.running("blog", "app"), e.engine.stateOf("blog", "app"); image != older || state != "created" {
			t.Errorf("the app has %s and is %s", image, state)
		}
	})
}

// What an Update judges by is in its record, for one that is taken up again.
func TestTheRecordSaysWhatEachServiceWas(t *testing.T) {
	t.Parallel()
	for want, older := range map[string][]moment{
		updates.WasRunning: staysUp, updates.WasDone: ends(0, 0), updates.WasFailing: ends(0, 1), updates.WasStopped: {{state: "created"}},
	} {
		e, admin := updateEnvOf(t, taskCompose, 1, older, ends(0, 0))
		if r := admin.do("POST", "/api/stacks/blog/services/app/update", nil); r.Status != http.StatusAccepted {
			t.Fatalf("%s: %d %s", want, r.Status, r.Raw)
		}
		e.srv.Wait()
		u, err := e.store.GetUpdate(t.Context(), "blog")
		if err != nil || !u.Services[0].Task || u.Services[0].State != want {
			t.Errorf("want a task that was %s: %+v %v", want, u, err)
		}
		replaced := "replace:blog [app]"
		if want == updates.WasStopped {
			replaced = "replace stopped:blog [app]"
		}
		if !slices.Contains(e.stacks.calls, replaced) {
			t.Errorf("%s: calls %q", want, e.stacks.calls)
		}
	}
}
