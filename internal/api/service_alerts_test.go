package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	appStopped = `critical The service "app" of "blog" stopped by itself, with exit code `
	webStopped = `critical The container "job" stopped by itself, with exit code `
)

// job is a container outside the Stacks, and in is its state.
func job(in string) docker.Container {
	return docker.Container{ID: "job-id", Name: "job", State: in}
}

// happens tells the server what a real Docker said when a container ended this way
// (recordedEvents), five seconds after the last round.
func (m *measured) happens(id, how string) {
	m.t.Helper()
	m.docker.counters.exited(id, m.docker.events.happens(m.t, id, how, m.at.Add(5*time.Second)))
}

// ends has the job end this way.
func (m *measured) ends(how string) {
	m.t.Helper()
	m.happens("job-id", how)
	m.runs(job("exited"))
}

// starts has the job start again.
func (m *measured) starts() {
	m.docker.events.adds(docker.Event{ID: "job-id", Action: docker.EventStart, At: m.at.Add(6 * time.Second)})
	m.runs(job("running"))
}

// during makes rounds every ten seconds for this long.
func (m *measured) during(d time.Duration) {
	m.t.Helper()
	for range d / (10 * time.Second) {
		m.round(10 * time.Second)
	}
}

// newMeasuredJob is a server where the job runs.
func newMeasuredJob(t *testing.T) *measured {
	t.Helper()
	m := newMeasured(t)
	m.runs(job("running"))
	m.round(0)
	return m
}

// crashApp has the app of the blog end by itself.
func (m *measured) crashApp() {
	m.t.Helper()
	m.happens(m.engine.containerOf("blog", "app"), "crash")
	m.engine.halt("blog", "exited", "app")
}

func TestAServiceThatStopsByItselfIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(2 * time.Minute) // five seconds short
	m.wantAlerts("before two minutes")
	m.round(10 * time.Second)
	m.wantAlerts("after two minutes", webStopped+"3.")
	if a := m.openAlerts()[0]; a["link"] != "/containers" || a["stack"] != nil {
		t.Errorf("leads to %v %v", a["link"], a["stack"])
	}
	m.during(time.Hour)
	if got := m.changes(); got != "opened" {
		t.Errorf("told %q", got)
	}

	m.starts()
	m.during(5 * time.Minute)
	m.wantAlerts("not five minutes yet", webStopped+"3.")
	m.round(10 * time.Second)
	m.wantAlerts("after five minutes")
	if got := m.changes(); got != "closed" {
		t.Errorf("told %q", got)
	}
}

func TestAServiceBackInTimeIsNoAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	for range 5 {
		m.ends("crash")
		m.during(110 * time.Second)
		m.starts()
		m.during(4 * time.Minute) // two ends within ten minutes, never three
	}
	m.wantAlerts("a short restart each time")
}

// Every line of the table of the spec, and what else was recorded.
func TestOnlyAnEndNobodyAskedForIsAnAlert(t *testing.T) {
	t.Parallel()
	for how, want := range map[string]string{
		"stop-obeys":   "",
		"stop-refuses": "",
		"kill":         "",
		"kill-term":    "",
		"task":         "",
		"loop":         "", // docker stop, while Docker waited to start it again
		"crash":        "3.",
		"kills-itself": "137.",
		"oom":          "137, out of memory.",
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredJob(t)
			m.ends(how)
			m.during(10 * time.Minute)
			if want == "" {
				m.wantAlerts(how)
			} else {
				m.wantAlerts(how, webStopped+want)
			}
		})
	}
	t.Run("restart", func(t *testing.T) {
		t.Parallel()
		m := newMeasuredJob(t)
		m.happens("job-id", "restart") // and it runs
		m.during(10 * time.Minute)
		m.wantAlerts("docker restart")
	})
}

func TestTheOrderOfStopAndDieDoesNotMatter(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	at := m.at.Add(5 * time.Second)
	m.docker.events.adds(
		docker.Event{ID: "job-id", Action: docker.EventDie, At: at, ExitCode: 137},
		docker.Event{ID: "job-id", Action: docker.EventStop, At: at.Add(500 * time.Millisecond)})
	m.runs(job("exited"))
	m.during(10 * time.Minute)
	m.wantAlerts("stop after die")
}

// A signal that has an app read its configuration again is no request to end.
func TestAnAppThatDiesOfAReloadIsAnAlert(t *testing.T) {
	t.Parallel()
	for code, want := range map[int][]string{1: {webStopped + "1."}, 129: nil} {
		m := newMeasuredJob(t)
		at := m.at.Add(5 * time.Second)
		m.docker.events.adds(
			docker.Event{ID: "job-id", Action: docker.EventKill, At: at, Signal: 1},
			docker.Event{ID: "job-id", Action: docker.EventDie, At: at.Add(time.Second), ExitCode: code})
		m.runs(job("exited"))
		m.during(10 * time.Minute)
		m.wantAlerts("SIGHUP", want...)
	}
}

func TestAnOldSignalIsNoRequestToEnd(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.docker.events.adds(docker.Event{ID: "job-id", Action: docker.EventKill, At: m.at.Add(time.Second), Signal: 15})
	m.during(2 * time.Minute) // it went on
	m.ends("crash")
	m.during(3 * time.Minute)
	m.wantAlerts("a crash later", webStopped+"3.")
}

func TestAServiceAlertCloses(t *testing.T) {
	t.Parallel()
	for what, repair := range map[string]func(*measured){
		"it ends with code 0":   func(m *measured) { m.starts(); m.round(10 * time.Second); m.ends("task") },
		"it is stopped":         func(m *measured) { m.starts(); m.round(10 * time.Second); m.ends("stop-refuses") },
		"it is gone":            func(m *measured) { m.docker.counters.gone("job") },
		"its start is not told": func(m *measured) { m.runs(job("running")); m.during(5 * time.Minute) },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredJob(t)
			m.ends("crash")
			m.during(3 * time.Minute)
			m.wantAlerts("down", webStopped+"3.")
			repair(m)
			m.round(10 * time.Second)
			m.wantAlerts(what)
		})
	}
}

func TestAServiceOfAStackLeadsToIt(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	m.crashApp()
	m.during(3 * time.Minute)
	m.wantAlerts("a crash", appStopped+"3.")
	if a := m.openAlerts()[0]; a["link"] != "/stacks/blog" || a["stack"] != "blog" {
		t.Errorf("leads to %v, stack %v", a["link"], a["stack"])
	}
	if raw := string(mustDo(t, m.admin, "GET", "/api/stacks", nil).Raw); !strings.Contains(raw, `{"level":"critical","count":1}`) {
		t.Errorf("no mark in the list: %s", raw)
	}
}

// wantLogs compares where the open Alerts lead to read a log, "" for nowhere.
func (m *measured) wantLogs(what string, want ...string) {
	m.t.Helper()
	got := []string{}
	for _, a := range m.openAlerts() {
		address, _ := a["logs"].(string)
		got = append(got, address)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		m.t.Errorf("%s: the logs are at %q, want %q", what, got, want)
	}
}

func TestAnAlertAboutAServiceOfAStackLeadsToItsLogs(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	m.crashApp()
	m.during(3 * time.Minute)
	m.wantAlerts("a crash", appStopped+"3.")
	m.wantLogs("a crash", "/stacks/blog/services/app/logs")

	before := m.stacks.onCall
	m.stacks.onCall = func(call string) {
		before(call)
		m.round(10 * time.Second) // the stack has no container
		m.wantLogs("while it is renamed", "")
	}
	m.rename("blog", "journal")
	m.stacks.onCall = before
	m.wantLogs("renamed", "/stacks/journal/services/app/logs")

	m.engine.removes("journal")
	m.wantLogs("its container is gone", "")
}

func TestAnAlertAboutAContainerOutsideTheStacksLeadsToItsLogs(t *testing.T) {
	t.Parallel()
	for what, goesWrong := range map[string]func(*measured){
		webStopped + "3.":                func(m *measured) { m.ends("crash") },
		jobLoops + "137, out of memory.": func(m *measured) { m.choose(only("service_stopped", false)); m.ends("oomloop") },
		jobUnhealthy:                     func(m *measured) { m.runs(sick()) },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredJob(t)
			goesWrong(m)
			m.during(3 * time.Minute)
			m.wantAlerts("it goes wrong", what)
			m.wantLogs(what, "/containers/job/logs")

			m.docker.listErr = http.ErrServerClosed
			m.wantLogs("Docker does not answer", "")
			m.docker.listErr = nil
			m.docker.counters.gone("job")
			m.wantLogs("it is gone", "")
		})
	}
}

// A Compose project made outside Marineris has no page, nor has a task of a stack.
func TestAnAlertWithoutAPageLeadsToTheContainerInTrouble(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	worker := func(n, state string) docker.Container {
		return docker.Container{ID: "w" + n, Name: "queue-worker-" + n, Stack: "queue", Service: "worker", State: state}
	}
	task := docker.Container{ID: "run", Name: "blog-app-run-1", Stack: "blog", Service: "app", OneOff: true}
	m.runs(worker("1", "running"))
	m.runs(worker("2", "running"))
	m.runs(task)
	m.round(0)
	m.happens("w1", "stop-refuses") // asked for
	m.happens("w2", "crash")
	m.happens("run", "crash")
	task.State = "exited"
	m.runs(task)
	m.runs(worker("1", "exited"))
	m.runs(worker("2", "exited"))
	m.during(3 * time.Minute)
	m.wantLogs("the one that crashed", "/containers/blog-app-run-1/logs", "/containers/queue-worker-2/logs")

	m.docker.counters.gone("queue-worker-2")
	m.wantLogs("another is left", "/containers/blog-app-run-1/logs", "/containers/queue-worker-1/logs")
}

// The page of a stack stored under the name of Marineris's own project shows no log.
func TestAnAlertUnderAReservedNameLeadsToTheContainer(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"marineris", "homelab"} {
		m := newMeasured(t)
		namedStack(t, m.env, name)
		m.docker.system = []docker.Container{{ID: "caddy", Name: "marineris-caddy", Stack: "homelab", Service: "caddy", State: "running", System: true}}
		app := docker.Container{ID: "app", Name: "added-app-1", Stack: name, Service: "app"}
		m.runs(app)
		m.round(0)
		m.happens("app", "crash")
		app.State = "exited"
		m.runs(app)
		m.during(3 * time.Minute)
		m.wantLogs(name, "/containers/added-app-1/logs")
	}
}

func TestOnlyTheAlertsOfServicesLeadToLogs(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.disk("", 99)
	m.wantLogs("a disk and a service", "", "/containers/job/logs")
	m.docker.counters.gone("job")
	m.disk("", 10)
	if raw := string(mustDo(t, m.admin, "GET", "/api/alerts/history", nil).Raw); strings.Contains(raw, "/logs") {
		t.Errorf("the history leads to logs: %s", raw)
	}
}

// The page of Alerts must tell of a Docker that hangs.
func TestTheAlertsDoNotWaitForDocker(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.docker.listHangs.Store(true)
	defer m.docker.listHangs.Store(false)
	began := time.Now()
	if raw := string(mustDo(t, m.admin, "GET", "/api/alerts", nil).Raw); !strings.Contains(raw, "stopped by itself") || strings.Contains(raw, `"logs"`) {
		t.Errorf("answers %s", raw)
	}
	if took := time.Since(began); took > 2*dockerWait {
		t.Errorf("waited for %s", took)
	}
}

func TestAStopFromMarinerisIsNoAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	mustDo(t, m.admin, "POST", "/api/stacks/blog/services/app/stop", nil)
	m.happens(m.engine.containerOf("blog", "app"), "stop-refuses")
	if got := m.engine.stateOf("blog", "app"); got != "exited" {
		t.Fatalf("the app is %s", got)
	}
	m.during(10 * time.Minute)
	m.wantAlerts("stopped from Marineris")
}

// Each action crashes the app on its way, and leaves it down.
func TestWhatEndsDuringAChangeDoesNotCount(t *testing.T) {
	t.Parallel()
	for what, do := range map[string]func(*measured){
		"a deployment": func(m *measured) { mustDo(m.t, m.admin, "POST", "/api/stacks/blog/deploy", nil) },
		"Recreate":     func(m *measured) { mustDo(m.t, m.admin, "POST", "/api/stacks/blog/services/app/recreate", nil) },
		"a rename":     func(m *measured) { m.rename("blog", "journal") },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredBlog(t)
			m.round(0)
			before := m.stacks.onCall
			m.stacks.onCall = func(call string) {
				before(call)
				if strings.HasPrefix(call, "deploy") || strings.HasPrefix(call, "recreate") {
					m.crashApp()
					m.during(10 * time.Minute)
					m.wantAlerts("meanwhile")
				}
			}
			do(m)
			m.stacks.onCall = before
			stack := "blog"
			if what == "a rename" {
				stack = "journal"
			}
			m.round(10 * time.Second)
			// What the change made ends as well.
			m.happens(m.engine.containerOf(stack, "app"), "crash")
			m.engine.halt(stack, "exited", "app")
			m.during(110 * time.Second)
			m.wantAlerts("after the change")
			m.during(30 * time.Second)
			m.wantAlerts("two minutes later", strings.Replace(appStopped, "blog", stack, 1)+"3.")
		})
	}
}

func TestTheTwoMinutesStartAgainAfterAChange(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	m.crashApp()
	m.during(time.Minute)
	done := m.srv.services.Changing("blog")
	m.during(10 * time.Minute)
	m.wantAlerts("a change that lasts")
	done()
	m.during(2 * time.Minute)
	m.wantAlerts("just after")
	m.during(10 * time.Second)
	m.wantAlerts("two minutes after", appStopped+"3.")
}

func TestWhatEndsDuringAnUpdateDoesNotCount(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	once := false
	m.engine.clock.mu.Lock()
	m.engine.clock.onSleep = func() {
		if !once {
			once = true
			m.crashApp()
			m.during(10 * time.Minute)
			m.engine.halt("blog", "", "app") // it runs again
		}
	}
	m.engine.clock.mu.Unlock()
	startUpdate(t, m.admin)
	m.srv.Wait()
	if !once {
		t.Fatal("the Update did not wait")
	}
	m.during(10 * time.Minute)
	if got := m.changes(); got != "" {
		t.Errorf("told %q", got)
	}
}

func TestAChangeKeepsTheAlertItRepairs(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.round(0)
	m.crashApp()
	m.during(3 * time.Minute)
	id := m.openAlerts()[0]["id"]
	before := m.stacks.onCall
	m.stacks.onCall = func(call string) {
		before(call)
		m.round(10 * time.Second) // the stack has no container
	}
	m.rename("blog", "journal")
	m.stacks.onCall = before
	m.round(10 * time.Second)
	m.wantAlerts("renamed", `critical The service "app" of "journal" stopped by itself, with exit code 3.`)
	if a := m.openAlerts()[0]; a["id"] != id || a["stack"] != "journal" {
		t.Errorf("another Alert: %v, was %v", a, id)
	}
	m.restartMarineris()
	m.wantAlerts("after a restart", `critical The service "app" of "journal" stopped by itself, with exit code 3.`)
	m.during(6 * time.Minute)
	m.wantAlerts("it runs")
	if got := m.changes(); got != "opened closed" {
		t.Errorf("told %q", got)
	}
}

// pastServices are the closed Alerts, each as "title: subject link".
func (m *measured) pastServices() []string {
	m.t.Helper()
	var page struct{ Alerts []pastAlert }
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/alerts/history", nil).Raw, &page); err != nil {
		m.t.Fatal(err)
	}
	out := []string{}
	for _, a := range page.Alerts {
		out = append(out, a.Title+": "+a.Subject+" "+a.Link)
	}
	slices.Sort(out)
	return out
}

func TestThePastAlertsOfServices(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.runs(job("running"))
	m.round(0)
	want := func(what string, want ...string) {
		t.Helper()
		if got := m.pastServices(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	m.crashApp()
	m.ends("crash")
	m.during(3 * time.Minute)
	m.engine.halt("blog", "", "app")
	m.docker.counters.gone("job")
	m.during(6 * time.Minute)
	want("over", "Service stopped: app of blog /stacks/blog", "Service stopped: job /containers")

	// One is still open when the stack goes.
	m.crashApp()
	m.during(3 * time.Minute)
	mustDo(t, m.admin, "DELETE", "/api/stacks/blog", nil)
	m.during(20 * time.Second)
	m.wantAlerts("deleted")
	gone := []string{"Service stopped: app of blog ", "Service stopped: app of blog ", "Service stopped: job /containers"}
	want("deleted", gone...)
	m.create("blog", appCompose)
	want("another stack of that name", gone...)
}

func TestServicesAreNotJudgedWithoutDocker(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	other := docker.Container{ID: "other-id", Name: "other"}
	m.runs(other)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.wantAlerts("one is down", webStopped+"3.")

	m.docker.listErr = http.ErrServerClosed
	m.starts()
	m.happens("other-id", "crash")
	other.State = "exited"
	m.runs(other)
	m.during(10 * time.Minute)
	m.wantAlerts("Docker does not answer", "critical Docker is not reachable through the socket proxy.", webStopped+"3.")

	m.docker.listErr = nil
	m.round(10 * time.Second)
	m.wantAlerts("it answers", `critical The container "other" stopped by itself, with exit code 3.`)
}

func TestEventsAreTakenUpWhereTheyBroke(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.runs(docker.Container{ID: "other-id", Name: "other", State: "exited"})
	m.happens("other-id", "stop-refuses")
	m.round(10 * time.Second)

	m.docker.events.breaks()
	m.ends("crash")
	m.during(time.Minute)
	m.docker.events.mends()
	m.during(2 * time.Minute)
	m.wantAlerts("an end while the stream was cut", webStopped+"3.")
	if n := strings.Count(m.log.String(), "the events of Docker cannot be followed"); n != 1 {
		t.Errorf("the failure is logged %d times", n)
	}
}

func TestMarinerisOwnContainersHaveNoServiceAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.docker.system = []docker.Container{{ID: "caddy", Name: "marineris-caddy", Stack: "marineris", Service: "caddy", State: "exited", System: true}}
	m.runs(docker.Container{ID: "helper", Name: "eager_tesla", State: "exited", Helper: true})
	m.round(0)
	m.happens("caddy", "crash")
	m.happens("helper", "crash")
	m.during(10 * time.Minute)
	m.wantAlerts("Marineris's own")
}

func TestOldContainersOpenNothing(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.runs(job("exited"))
	m.runs(docker.Container{ID: "made", Name: "made", State: "created"})
	m.during(10 * time.Minute)
	m.wantAlerts("nobody saw them end")
}

func TestAServiceWithSeveralContainersHasOneAlert(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	worker := func(n, state string) docker.Container {
		return docker.Container{ID: "w" + n, Name: "queue-worker-" + n, Stack: "queue", Service: "worker", State: state}
	}
	for _, n := range []string{"1", "2", "3"} {
		m.runs(worker(n, "running"))
	}
	// It has the labels of the service, for a task of its own.
	task := docker.Container{ID: "run", Name: "queue-worker-run-1", Stack: "queue", Service: "worker", OneOff: true}
	m.runs(task)
	m.round(0)
	m.happens("w1", "stop-refuses")
	m.happens("w2", "crash")
	m.happens("run", "crash")
	task.State = "exited"
	m.runs(task)
	m.runs(worker("1", "exited"))
	m.runs(worker("2", "exited"))
	m.during(3 * time.Minute)
	got := []string{}
	for _, a := range m.openAlerts() {
		got = append(got, a["message"].(string)+" "+a["link"].(string))
	}
	slices.Sort(got)
	want := []string{
		`The container "queue-worker-run-1" stopped by itself, with exit code 3. /containers`,
		`The service "worker" of "queue" stopped by itself, with exit code 3. /containers`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAServiceAlertSurvivesARestart(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(3 * time.Minute)
	m.changes()
	m.restartMarineris()
	m.during(10 * time.Minute)
	m.wantAlerts("still down", webStopped+"3.")
	m.starts()
	m.during(6 * time.Minute)
	m.wantAlerts("it runs")
	if got := m.changes(); got != "closed" {
		t.Errorf("told %q", got)
	}
}

func TestAServiceAlertIsCritical(t *testing.T) {
	t.Parallel()
	m := newMeasuredJob(t)
	m.ends("crash")
	m.during(3 * time.Minute)
	open, err := m.store.OpenAlerts(t.Context())
	if err != nil || len(open) != 1 || open[0].Level != store.AlertCritical || open[0].Type != services.Stopped {
		t.Errorf("%+v %v", open, err)
	}
}
