package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

const (
	jobLoops     = `critical The container "job" restarts in a loop. It last ended with exit code `
	jobUnhealthy = `warning The container "job" runs, but its health check fails.`
	jobLost      = `critical The container "job" no longer runs. It ended with exit code `
	nobodySaw    = ` while Marineris was not watching: nobody saw why.`
)

// sick is the job while its health check fails.
func sick() docker.Container {
	c := job("running")
	c.Health = "unhealthy"
	return c
}

// away stops Marineris, and starts it again once the job has ended with this code.
func (m *measured) away(code int) {
	m.t.Helper()
	m.runs(job("exited"))
	m.docker.counters.exited("job-id", code)
	m.restartMarineris()
}

func TestAThirdEndWithinTenMinutesIsALoop(t *testing.T) {
	t.Parallel()
	for how, code := range map[string]string{"crash": "3.", "oom": "137, out of memory."} {
		m := newMeasuredJob(t)
		for range 2 {
			m.ends(how)
			m.round(10 * time.Second)
			m.starts()
			m.during(4 * time.Minute)
		}
		m.wantAlerts("two ends")
		m.ends(how)
		m.round(10 * time.Second)
		m.wantAlerts("the third", jobLoops+code)
		m.starts()
		m.during(5 * time.Minute)
		m.wantAlerts("it runs", jobLoops+code)
		m.during(10 * time.Second)
		m.wantAlerts("it ran for five minutes")
		if got := m.changes(); got != "opened closed" {
			t.Errorf("%s: told %q", how, got)
		}
	}
}

// Docker starts it again each time, whatever the code: as recorded.
func TestWhatDockerRestartsAgainAndAgainIsALoop(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.happens("job-id", "loop0")
	m.runs(job("restarting"))
	m.round(10 * time.Second)
	m.wantAlerts("asked to stop") // its last recorded event is a "docker stop"

	m = newMeasuredJob(t)
	for range 3 {
		m.docker.events.adds(
			docker.Event{ID: "job-id", Action: docker.EventDie, At: m.at.Add(4 * time.Second), Restarting: true},
			docker.Event{ID: "job-id", Action: docker.EventStart, At: m.at.Add(5 * time.Second)})
		m.round(10 * time.Second)
	}
	m.wantAlerts("code 0", jobLoops+"0.")

	// Its restart policy gives up: it is a service that stopped.
	m = newMeasuredJob(t)
	m.ends("oomloop")
	m.round(10 * time.Second)
	m.wantAlerts("three ends", jobLoops+"137, out of memory.")
	id := m.openAlerts()[0]["id"]
	m.during(2 * time.Minute)
	m.wantAlerts("it stays down", webStopped+"137, out of memory.")
	if a := m.openAlerts()[0]; a["id"] != id || m.changes() != "opened" {
		t.Error("it is another Alert")
	}
}

func TestEndsThatAreNoLoop(t *testing.T) {
	t.Parallel()
	for what, do := range map[string]func(*measured){
		"a task done several times": func(m *measured) { m.ends("task") },
		"restarts asked for":        func(m *measured) { m.happens("job-id", "restart") },
		"stops asked for":           func(m *measured) { m.ends("stop-refuses") },
	} {
		m := newMeasuredJob(t)
		for range 5 {
			do(m)
			m.round(10 * time.Second)
			m.starts()
			m.during(time.Minute)
			m.wantAlerts(what)
		}
	}
	m := newMeasuredJob(t)
	for range 5 {
		m.ends("crash")
		m.round(10 * time.Second)
		m.starts()
		m.during(5 * time.Minute)
		m.wantAlerts("too far apart")
	}
}

func TestALoopDuringAChangeDoesNotCount(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	app := m.engine.containerOf("blog", "app")
	crash := func() {
		m.docker.events.adds(
			docker.Event{ID: app, Action: docker.EventDie, At: m.at.Add(4 * time.Second), ExitCode: 1, Restarting: true},
			docker.Event{ID: app, Action: docker.EventStart, At: m.at.Add(5 * time.Second)})
		m.round(10 * time.Second)
	}
	done := m.srv.services.Changing("blog")
	for range 5 {
		crash()
	}
	done()
	m.round(10 * time.Second)
	crash()
	crash()
	m.wantAlerts("two ends after the change")
	crash()
	m.wantAlerts("three", `critical The service "app" of "blog" restarts in a loop. It last ended with exit code 1.`)
}

func TestAnUnhealthyServiceIsAWarning(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.runs(sick())
	m.during(2 * time.Minute)
	m.wantAlerts("not two minutes yet")
	m.round(10 * time.Second)
	m.wantAlerts("two minutes", jobUnhealthy)

	// It wavers.
	m.runs(job("running"))
	m.during(4 * time.Minute)
	m.runs(sick())
	m.during(time.Minute)
	m.runs(job("running"))
	m.during(290 * time.Second)
	m.wantAlerts("not five minutes yet", jobUnhealthy)
	m.round(10 * time.Second)
	m.wantAlerts("healthy")
	if got := m.changes(); got != "opened closed" {
		t.Errorf("told %q", got)
	}

	for range 5 {
		m.runs(sick())
		m.during(110 * time.Second)
		m.runs(job("running"))
		m.during(time.Minute)
	}
	m.wantAlerts("never for two minutes")
}

func TestTheAlertOfAServiceChangesType(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.runs(sick())
	m.during(3 * time.Minute)
	m.wantAlerts("unhealthy", jobUnhealthy)
	id := m.openAlerts()[0]["id"]
	m.ends("crash")
	m.during(3 * time.Minute)
	m.wantAlerts("it stopped", webStopped+"3.")

	// Back, and unhealthy: still critical until it has run for five minutes.
	m.docker.events.adds(docker.Event{ID: "job-id", Action: docker.EventStart, At: m.at.Add(6 * time.Second)})
	m.runs(sick())
	m.during(4 * time.Minute)
	m.wantAlerts("it runs again", webStopped+"3.")
	m.during(2 * time.Minute)
	m.wantAlerts("for five minutes", jobUnhealthy)
	if a := m.openAlerts()[0]; a["id"] != id {
		t.Error("it is another Alert")
	}
	if got := m.changes(); got != "opened rose" {
		t.Errorf("told %q", got)
	}
}

func TestAFlappingServiceKeepsOneAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	for range 10 {
		m.ends("crash")
		m.during(3 * time.Minute)
		m.starts()
		m.during(4 * time.Minute)
	}
	if got := m.changes(); got != "opened" {
		t.Errorf("told %q", got)
	}
}

// Another container of the service does not lower its Alert.
func TestAWarningDoesNotHideWhatIsNotSteadyYet(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	worker := func(n, state, health string) docker.Container {
		return docker.Container{ID: "w" + n, Name: "queue-worker-" + n, Stack: "queue", Service: "worker", State: state, Health: health}
	}
	m.runs(worker("1", "running", ""))
	m.runs(worker("2", "running", "unhealthy"))
	m.during(3 * time.Minute)
	m.wantAlerts("one is unhealthy", `warning The service "worker" of "queue" runs, but its health check fails.`)
	stopped := `critical The service "worker" of "queue" stopped by itself, with exit code 3.`
	for range 2 {
		m.happens("w1", "crash")
		m.runs(worker("1", "exited", ""))
		m.during(3 * time.Minute)
		m.wantAlerts("the other stopped", stopped)
		m.docker.events.adds(docker.Event{ID: "w1", Action: docker.EventStart, At: m.at.Add(6 * time.Second)})
		m.runs(worker("1", "running", ""))
		m.during(3 * time.Minute)
		m.wantAlerts("and runs again", stopped)
	}
	if got := m.changes(); got != "opened rose" {
		t.Errorf("told %q", got)
	}
}

func TestOutOfMemoryIsTold(t *testing.T) {
	t.Parallel()
	for how, want := range map[string]string{
		"oom":          "137, out of memory.",
		"oomchild":     "7, out of memory.", // one of its processes was ended first
		"kills-itself": "137.",
	} {
		m := newMeasuredJob(t)
		m.ends(how)
		m.during(3 * time.Minute)
		m.wantAlerts(how, webStopped+want)
		m.restartMarineris()
		m.round(10 * time.Second)
		m.wantAlerts(how+", after a restart", webStopped+want)
	}
}

func TestWhatEndedWhileMarinerisWasAway(t *testing.T) {
	t.Parallel()
	for code, want := range map[int]string{1: "1", 137: "137", 0: "", 130: "", 143: ""} {
		m := newMeasuredJob(t)
		m.away(code)
		m.during(2 * time.Minute)
		m.wantAlerts("not two minutes yet")
		m.round(10 * time.Second)
		if want == "" {
			m.during(10 * time.Minute)
			m.wantAlerts("maybe asked for")
			continue
		}
		m.wantAlerts("nobody saw", jobLost+want+nobodySaw)
		m.restartMarineris()
		m.during(3 * time.Minute)
		m.wantAlerts("after another restart", jobLost+want+nobodySaw)
		if got := m.changes(); got != "opened" {
			t.Errorf("told %q", got)
		}
		m.starts()
		m.during(6 * time.Minute)
		m.wantAlerts("it runs")
	}
}

// Marineris stops right after: no round has seen it.
func TestWhatWasSeenJustBeforeARestartIsKept(t *testing.T) {
	t.Parallel()
	for how, want := range map[string][]string{"stop-refuses": nil, "kill": nil, "crash": {webStopped + "3."}} {
		m := newMeasuredJob(t)
		m.ends(how)
		m.docker.events.settle()
		m.restartMarineris()
		m.during(5 * time.Minute)
		m.wantAlerts(how, want...)
	}
}

func TestAContainerThatEndedAgainMeanwhile(t *testing.T) {
	t.Parallel()
	for code, want := range map[int][]string{0: nil, 143: nil, 9: {jobLost + "9" + nobodySaw}} {
		m := newMeasuredJob(t)
		m.ends("crash")
		m.during(3 * time.Minute)
		m.away(code)
		m.during(3 * time.Minute)
		m.wantAlerts("another end", want...)
	}
}

func TestAContainerNeverSeenRunningIsNoAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.runs(job("exited"))
	m.docker.counters.exited("job-id", 1)
	m.during(5 * time.Minute)
	m.restartMarineris()
	m.during(5 * time.Minute)
	m.wantAlerts("an old one")

	// One made anew under the same name is another.
	m = newMeasuredJob(t)
	m.runs(docker.Container{ID: "newer", Name: "job", State: "exited"})
	m.docker.counters.exited("newer", 1)
	m.restartMarineris()
	m.during(5 * time.Minute)
	m.wantAlerts("a new one")
}

// Docker itself started again, and its events of before are lost.
func TestAnEndThatDockerDoesNotTellIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.runs(job("exited"))
	m.docker.counters.exited("job-id", 255)
	m.docker.inspectErr = docker.ErrNotRunning
	m.during(5 * time.Minute)
	m.wantAlerts("Docker does not say how")
	m.docker.inspectErr = nil
	m.round(10 * time.Second)
	m.wantAlerts("it does", jobLost+"255"+nobodySaw)
}

func TestWhatWasSeenFollowsARenamedStack(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	m.rename("blog", "journal")
	m.round(10 * time.Second)
	m.engine.halt("journal", "exited", "app")
	m.docker.counters.exited(m.engine.containerOf("journal", "app"), 1)
	m.restartMarineris()
	m.during(3 * time.Minute)
	m.wantAlerts("a crash meanwhile", `critical The service "app" of "journal" no longer runs. It ended with exit code 1`+nobodySaw)

	mustDo(t, m.admin, "DELETE", "/api/stacks/journal", nil)
	m.during(20 * time.Second)
	m.wantAlerts("deleted")
	left, err := m.store.ContainerStates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id := range left {
		if strings.HasPrefix(id, "engine-") {
			t.Errorf("%s is still known", id)
		}
	}
}

func TestServicesAreWatchedWithoutTheDatabase(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	db := m.openDB()
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER full BEFORE INSERT ON container_states BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.wantAlerts("not written", webStopped+"3.")
	if n := strings.Count(m.log.String(), "what was last seen of the services cannot be written"); n != 1 {
		t.Errorf("the failure is logged %d times", n)
	}
	exec(`DROP TRIGGER full`)
	m.round(10 * time.Second)
	m.restartMarineris()
	m.during(time.Minute)
	m.wantAlerts("written since", webStopped+"3.")

	// What cannot be read closes nothing, and is read later.
	exec(`ALTER TABLE container_states RENAME TO away`)
	m.restartMarineris()
	m.during(time.Minute)
	m.wantAlerts("not read", webStopped+"3.")
	exec(`ALTER TABLE away RENAME TO container_states`)
	m.starts()
	m.during(6 * time.Minute)
	m.wantAlerts("it runs")
}

// Also when both problems are of the same container.
func TestATypeTurnedOffDoesNotHideAnother(t *testing.T) {
	t.Parallel()
	loopsSick := func(m *measured) { // it ends four times, then runs on, unhealthy
		m.runs(sick())
		for range 4 {
			m.docker.events.adds(
				docker.Event{ID: "job-id", Action: docker.EventDie, At: m.at.Add(4 * time.Second), ExitCode: 1, Restarting: true},
				docker.Event{ID: "job-id", Action: docker.EventStart, At: m.at.Add(5 * time.Second)})
			m.round(10 * time.Second)
		}
		m.during(3 * time.Minute)
	}
	m := newMeasuredJob(t)
	loopsSick(m)
	m.wantAlerts("all on", jobLoops+"1.")
	m.choose(only("service_looping", false))
	m.during(20 * time.Second)
	m.wantAlerts("turned off while it is open", jobUnhealthy)

	m = newMeasuredJob(t)
	m.choose(only("service_looping", false))
	loopsSick(m)
	m.wantAlerts("off from the start", jobUnhealthy)

	// A service that stays down after a loop.
	m = newMeasuredJob(t)
	m.choose(only("service_stopped", false))
	m.ends("oomloop")
	m.during(3 * time.Minute)
	m.wantAlerts("the loop", jobLoops+"137, out of memory.")
	m = newMeasuredJob(t)
	m.choose(only("service_looping", false))
	m.ends("oomloop")
	m.during(3 * time.Minute)
	m.wantAlerts("the stop", webStopped+"137, out of memory.")
}

func TestThePastAlertsOfServicesAreNamedByType(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.runs(sick())
	m.during(3 * time.Minute)
	m.runs(job("running"))
	m.during(6 * time.Minute)
	m.ends("oomloop")
	m.round(10 * time.Second)
	m.docker.counters.gone("job")
	m.round(10 * time.Second)
	want := []string{"Service restarting in a loop: job /containers", "Service unhealthy: job /containers"}
	if got := m.pastServices(); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// The clock is set back an hour, and the times that are later than now with it: a
// wait begins again, and what happened keeps its order.
func TestTheServicesAreWatchedAfterTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	setBack := func(m *measured) { m.round(-time.Hour) }
	for what, test := range map[string]func(*measured){
		"it stopped": func(m *measured) {
			m.ends("crash")
			m.round(10 * time.Second)
			setBack(m)
			m.during(2*time.Minute - 10*time.Second)
			m.wantAlerts("not two minutes yet")
			m.round(10 * time.Second)
			m.wantAlerts("two minutes later", webStopped+"3.")
		},
		"it runs again": func(m *measured) {
			m.ends("crash")
			m.during(3 * time.Minute)
			m.starts()
			m.round(10 * time.Second)
			setBack(m)
			m.wantAlerts("it only started", webStopped+"3.")
			m.during(5 * time.Minute)
			m.wantAlerts("five minutes later")
		},
		"it runs again, and its start is not told": func(m *measured) {
			m.ends("crash")
			m.during(3 * time.Minute)
			setBack(m)
			m.runs(job("running"))
			m.during(6 * time.Minute)
			m.wantAlerts("five minutes later")
		},
		"it is unhealthy, then healthy": func(m *measured) {
			m.runs(sick())
			m.round(10 * time.Second)
			setBack(m)
			m.during(2 * time.Minute)
			m.wantAlerts("two minutes later", jobUnhealthy)
			m.runs(job("running"))
			m.round(10 * time.Second)
			setBack(m)
			m.during(5*time.Minute + 10*time.Second)
			m.wantAlerts("five minutes without it")
		},
		"nobody saw it end": func(m *measured) {
			m.docker.events.breaks()
			m.docker.counters.exited("job-id", 1)
			m.runs(job("exited"))
			m.round(10 * time.Second)
			setBack(m)
			m.during(2*time.Minute + 10*time.Second)
			m.wantAlerts("two minutes later", jobLost+"1"+nobodySaw)
		},
		"somebody stopped it": func(m *measured) {
			m.ends("kill")
			m.round(10 * time.Second)
			setBack(m)
			m.during(10 * time.Minute)
			m.wantAlerts("asked for")
		},
		"a signal long before it stopped": func(m *measured) {
			m.docker.events.adds(docker.Event{ID: "job-id", Action: docker.EventKill, At: m.at.Add(time.Second), Signal: 15})
			m.during(5 * time.Minute) // it went on
			m.ends("crash")
			m.round(10 * time.Second)
			setBack(m)
			m.during(2 * time.Minute)
			m.wantAlerts("not asked for", webStopped+"3.")
		},
		"it had ended twice": func(m *measured) {
			for range 2 {
				m.ends("crash")
				m.round(10 * time.Second)
				m.starts()
				m.during(8 * time.Minute)
			}
			setBack(m)
			m.during(5 * time.Minute)
			m.ends("crash")
			m.round(10 * time.Second)
			m.wantAlerts("three ends, over more than ten minutes")
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			test(newMeasuredJob(t))
		})
	}
}
