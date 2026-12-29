package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/measurements"
)

const jellyfin = "media-jellyfin-1" // always there (fakeDocker.List)

// newMeasuredStacks is a server with the stacks "media" and "tools" and 8 GiB of
// memory.
func newMeasuredStacks(t *testing.T) *measured {
	t.Helper()
	m := newMeasured(t)
	for name, service := range map[string]string{"media": "jellyfin", "tools": "app"} {
		mustDo(t, m.admin, "POST", "/api/stacks", map[string]any{"name": name, "compose": "services:\n  " + service + ":\n    image: nginx\n"})
	}
	m.server(1000, 1000, 4*gib, 8*gib)
	return m
}

func (m *measured) serviceOver(stack, service, period string) measurements.Service {
	m.t.Helper()
	var out measurements.Service
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/stacks/"+stack+"/services/"+service+"/measurements?period="+period, nil).Raw, &out); err != nil {
		m.t.Fatal(err)
	}
	return out
}

func (m *measured) service(stack, service string) measurements.Service {
	m.t.Helper()
	return m.serviceOver(stack, service, "1h")
}

// next is a round, ten seconds after the one before, once a container has these
// counters: its processor time out of the server's, and its memory.
func (m *measured) next(name string, cpu, system, memory uint64) {
	m.t.Helper()
	m.uses(name, docker.Usage{CPU: cpu, SystemCPU: system, Memory: memory, MemoryLimit: 8 * gib})
	m.round(10 * time.Second)
}

func wantLimit(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	switch {
	case got == nil && want != 0:
		t.Errorf("%s: no limit, want %.0f", what, want)
	case got != nil && *got != want:
		t.Errorf("%s: a limit of %.0f, want %.0f", what, *got, want)
	}
}

func TestAServiceIsMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.next(jellyfin, 5000, 100_000, 300)
	m.next(jellyfin, 5042, 101_000, 400) // one busy processor of 24
	m.next(jellyfin, 6042, 102_000, 500) // all of them
	got := m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "-", "-", "4.2", "100.0")
	wantPoints(t, "memory", got.Memory, "-", "300.0", "400.0", "500.0")
	if got.CPU.Current == nil || *got.CPU.Current != 100 {
		t.Errorf("current: %v", got.CPU.Current)
	}

	// Never measured.
	empty := m.service("tools", "app")
	wantPoints(t, "processor of a service without history", empty.CPU, "-", "-")
	if len(empty.CPU.Values) != 360 || len(empty.Memory.Values) != 360 || empty.MemoryLimit != nil {
		t.Errorf("a service without history: %+v", empty)
	}
}

func TestTheMemoryLimitOfAService(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	limited := func(limit uint64) {
		t.Helper()
		m.uses(jellyfin, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 100, MemoryLimit: limit})
		m.round(10 * time.Second)
	}
	for _, c := range []struct {
		what  string
		limit uint64
		want  float64
	}{
		{"half of the server", 4 * gib, 4 * gib},
		{"the server's memory", 8 * gib, 0},
		{"more than the server has", 9 * gib, 0},
		{"another one", gib, gib},
	} {
		limited(c.limit)
		wantLimit(t, c.what, m.service("media", "jellyfin").MemoryLimit, c.want)
	}
	// It stays while the container does not answer.
	m.silent(jellyfin)
	m.round(10 * time.Second)
	wantLimit(t, "without an answer", m.serviceOver("media", "jellyfin", "90d").MemoryLimit, gib)
}

func TestTheContainersOfAServiceAreAddedUp(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	const second = "media-jellyfin-2"
	of := func(cpu, memory uint64, limit uint64) docker.Usage {
		return docker.Usage{CPU: cpu, SystemCPU: uint64(m.at.Unix()), Memory: memory, MemoryLimit: limit}
	}
	m.runs(docker.Container{Name: second, Stack: "media", Service: "jellyfin"})
	m.uses(jellyfin, of(0, 100, gib))
	m.uses(second, of(0, 10, 2*gib))
	m.round(10 * time.Second)
	m.uses(jellyfin, of(2, 200, gib))
	m.uses(second, of(1, 20, 2*gib))
	m.round(10 * time.Second)
	got := m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "-", "30.0")
	wantPoints(t, "memory", got.Memory, "110.0", "220.0")
	wantLimit(t, "both limited", got.MemoryLimit, 3*gib)

	// Without one of them, the sum is not known; without its limit, there is none.
	m.silent(second)
	m.uses(jellyfin, of(4, 300, gib))
	m.round(10 * time.Second)
	m.uses(jellyfin, of(6, 400, gib))
	m.uses(second, of(2, 40, 8*gib))
	m.round(10 * time.Second)
	got = m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "30.0", "-", "25.0") // 2 of 10, and 1 of 20
	wantPoints(t, "memory", got.Memory, "220.0", "-", "440.0")
	wantLimit(t, "one limited", got.MemoryLimit, 0)

	// One is stopped: the other goes on alone.
	m.runs(docker.Container{Name: second, Stack: "media", Service: "jellyfin", State: "exited"})
	m.uses(jellyfin, of(7, 500, gib))
	m.round(10 * time.Second)
	got = m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "25.0", "10.0")
	wantPoints(t, "memory", got.Memory, "440.0", "500.0")
}

// Another project, a container without one, a helper and the server's own names
// do not mix with the services of a stack.
func TestTheHistoryOfAServiceIsItsOwn(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	for _, c := range []docker.Container{
		{Name: "other", Stack: "elsewhere", Service: "jellyfin"},
		{Name: "jellyfin"},
		{Name: "no-service", Stack: "media"},
		{Name: "helper", Stack: "media", Service: "jellyfin", Helper: true},
	} {
		m.runs(c)
		m.uses(c.Name, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 5000})
	}
	m.next(jellyfin, 1, 1, 300)
	wantPoints(t, "memory", m.service("media", "jellyfin").Memory, "-", "300.0")
}

func TestACounterThatStartsAgainGivesNoPoint(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.next(jellyfin, 5000, 10_000, 300)
	m.next(jellyfin, 5100, 11_000, 300)
	m.next(jellyfin, 50, 12_000, 300) // restarted
	m.next(jellyfin, 250, 13_000, 300)
	m.next(jellyfin, 300, 500, 300) // the server restarted
	m.next(jellyfin, 300, 1500, 300)
	got := m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "-", "-", "10.0", "-", "20.0", "-", "0.0")
	wantPoints(t, "memory", got.Memory, "-", "300.0", "300.0", "300.0", "300.0", "300.0", "300.0")
}

// Between a stop and the next start, the service keeps its history, and the
// counters of before are forgotten.
func TestAStoppedServiceKeepsItsHistory(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	mustDo(t, m.admin, "POST", "/api/stacks", map[string]any{"name": "shows", "compose": "services:\n  sonarr:\n    image: nginx\n"})
	sonarr := docker.Container{Name: "sonarr", Stack: "shows", Service: "sonarr"}
	m.runs(sonarr)
	m.next("sonarr", 100, 1000, 300)
	m.next("sonarr", 200, 2000, 400)
	stopped := sonarr
	stopped.State = "exited"
	m.runs(stopped)
	m.round(10 * time.Second)
	m.round(10 * time.Second)
	got := m.service("shows", "sonarr")
	wantPoints(t, "processor once stopped", got.CPU, "-", "10.0", "-", "-")
	wantPoints(t, "memory once stopped", got.Memory, "300.0", "400.0", "-", "-")
	m.runs(sonarr)
	m.next("sonarr", 500, 5000, 500)
	m.next("sonarr", 700, 6000, 500)
	got = m.service("shows", "sonarr")
	wantPoints(t, "processor once started", got.CPU, "10.0", "-", "-", "-", "20.0")
	wantPoints(t, "memory once started", got.Memory, "400.0", "-", "-", "500.0", "500.0")
}

func TestAContainerThatDoesNotAnswerHasAGap(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.next(jellyfin, 100, 1000, 300)
	m.next(jellyfin, 200, 2000, 300)
	m.silent(jellyfin)
	m.round(10 * time.Second)
	m.next(jellyfin, 800, 4000, 300) // 600 of 2000, since its last answer
	got := m.service("media", "jellyfin")
	wantPoints(t, "processor", got.CPU, "-", "10.0", "-", "30.0")
	wantPoints(t, "memory", got.Memory, "300.0", "300.0", "-", "300.0")
}

func TestDockerNotAnsweringLeavesTheServerMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.next(jellyfin, 100, 1000, 300)
	const lost, back = "Docker does not answer", "Docker answers"
	for n := 1; n <= 2; n++ {
		m.docker.listErr = errors.New("connection refused")
		m.round(10 * time.Second)
		m.round(10 * time.Second)
		if log := m.log.String(); strings.Count(log, lost) != n || strings.Count(log, back) != n-1 {
			t.Errorf("failure %d:\n%s", n, log)
		}
		m.docker.listErr = nil
		m.next(jellyfin, 100, 1000*uint64(n+1), 300)
	}
	wantPoints(t, "memory of the service", m.service("media", "jellyfin").Memory, "300.0", "-", "-", "300.0", "-", "-", "300.0")
	wantPoints(t, "memory of the server", m.lastHour().Memory, "4294967296.0", "4294967296.0", "4294967296.0", "4294967296.0")
	if n := strings.Count(m.log.String(), back); n != 2 {
		t.Errorf("said to be back %d times", n)
	}
}

// Samples, then averages, then nothing.
func TestTheHistoryOfAServiceIsKeptAsLong(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.next(jellyfin, 100, 1000, gib)
	m.next(jellyfin, 300, 2000, 3*gib)
	m.silent(jellyfin)
	m.restart(nil)
	m.round(48 * time.Hour)
	for period, want := range map[string]string{
		"24h": "-, -, -",
		"7d":  "24T10:00:00 2.000, -, 2.000, 2.000",
		"90d": "24T06:00:00 2.000, -, 2.000, 2.000",
	} {
		if got := inGiB(m.serviceOver("media", "jellyfin", period).Memory); got != want {
			t.Errorf("memory over %s: %s, want %s", period, got, want)
		}
	}
	if got := m.serviceOver("media", "jellyfin", "90d").CPU.Average; got == nil || *got != 20 {
		t.Errorf("processor over 90 days: %v", got)
	}
	m.round(91 * 24 * time.Hour)
	m.round(-90 * 24 * time.Hour)
	if got := m.serviceOver("media", "jellyfin", "90d"); got.Memory.Average != nil {
		t.Errorf("still there: %v", *got.Memory.Average)
	}
	// It starts again.
	m.next(jellyfin, 100, 1000, gib)
	wantPoints(t, "memory", m.service("media", "jellyfin").Memory, "-", "1073741824.0")
}

// The containers of an engine's stack have a new ID each time they are made.
func TestTheHistoryGoesOnInANewContainer(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(*measured){
		"Recreate": func(m *measured) { mustDo(m.t, m.admin, "POST", "/api/stacks/blog/services/app/recreate", nil) },
		"Update":   func(m *measured) { updateApp(m.t, m.env, m.admin) },
		"Apply changes": func(m *measured) {
			m.engine.has("app:2", newer, staysUp)
			mustDo(m.t, m.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": strings.Replace(appCompose, appImage, "app:2", 1)})
			mustDo(m.t, m.admin, "POST", "/api/stacks/blog/deploy", nil)
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredBlog(t)
			m.next(blogApp, 100, 1000, 300)
			m.next(blogApp, 200, 2000, 300)
			former := m.engine.containerOf("blog", "app")
			change(m)
			if m.engine.containerOf("blog", "app") == former {
				t.Fatal("the container was not replaced")
			}
			// Its counter is already above that of the container before.
			m.next(blogApp, 900, 3000, 500)
			m.next(blogApp, 1300, 4000, 500)
			got := m.service("blog", "app")
			wantPoints(t, "processor", got.CPU, "-", "10.0", "-", "40.0")
			wantPoints(t, "memory", got.Memory, "300.0", "300.0", "500.0", "500.0")
			m.silent(blogApp)
			m.round(48 * time.Hour)
			if got := m.serviceOver("blog", "app", "90d").Memory.Average; got == nil || *got != 400 {
				t.Errorf("average over 90 days: %v", got)
			}
		})
	}
}

func TestTheMeasurementsOfAnUnknownService(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	for path, want := range map[string]int{
		"/api/stacks/nothing/services/jellyfin/measurements?period=1h": http.StatusNotFound,
		"/api/stacks/media/services/app/measurements?period=1h":        http.StatusNotFound,
		"/api/stacks/media/services/jellyfin/measurements?period=2h":   http.StatusBadRequest,
		"/api/stacks/media/services/jellyfin/measurements":             http.StatusBadRequest,
	} {
		if r := m.admin.do("GET", path, nil); r.Status != want {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
}
