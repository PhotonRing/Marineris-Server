package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/measurements"
)

func (m *measured) container(name string) measurements.Service {
	m.t.Helper()
	var out measurements.Service
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/containers/"+name+"/measurements?period=1h", nil).Raw, &out); err != nil {
		m.t.Fatal(err)
	}
	return out
}

func TestAContainerOutsideTheStacksIsMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.runs(docker.Container{Name: "alone"})
	m.docker.system = []docker.Container{{ID: "f00d", Name: "marineris-caddy", Stack: "marineris", Service: "caddy", State: "running", System: true}}
	for _, name := range []string{"alone", "marineris-caddy"} {
		m.next(name, 100, 1000, 300)
		m.next(name, 200, 2000, 400)
		got := m.container(name)
		wantPoints(t, name+": processor", got.CPU, "-", "10.0")
		wantPoints(t, name+": memory", got.Memory, "300.0", "400.0")
	}

	// Its history is that of its name.
	m.runs(docker.Container{Name: "alone", ID: "another"})
	m.next("alone", 1, 3000, 500)
	wantPoints(t, "replaced", m.container("alone").Memory, "300.0", "400.0", "400.0", "400.0", "500.0")
	m.runs(docker.Container{Name: "alone", ID: "another", State: "exited"})
	m.round(10 * time.Second)
	wantPoints(t, "stopped", m.container("alone").Memory, "500.0", "-")

	// Never measured.
	m.runs(docker.Container{Name: "new", State: "created"})
	if got := m.container("new"); got.CPU.Average != nil || len(got.CPU.Values) != 360 {
		t.Errorf("a container without history: %+v", got.CPU)
	}
}

// Any container of a service gives the history of the whole service.
func TestTheContainersOfAnOutsideProjectShareTheHistoryOfTheirService(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	for _, name := range []string{"shop-worker-1", "shop-worker-2"} {
		m.runs(docker.Container{Name: name, Stack: "shop", Service: "worker"})
	}
	m.uses("shop-worker-1", docker.Usage{CPU: 1, SystemCPU: 1, Memory: 100})
	m.uses("shop-worker-2", docker.Usage{CPU: 1, SystemCPU: 1, Memory: 20})
	m.round(10 * time.Second)
	for _, name := range []string{"shop-worker-1", "shop-worker-2"} {
		wantPoints(t, name, m.container(name).Memory, "120.0")
	}
}

func TestWhichContainersHaveMeasurements(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.runs(docker.Container{Name: "alone", ID: "0123456789ab"})
	for _, c := range []struct {
		path   string
		status int
	}{
		{"alone/measurements?period=1h", http.StatusOK},
		{"nothing/measurements?period=1h", http.StatusNotFound},
		{"0123456789ab/measurements?period=1h", http.StatusNotFound}, // by its name only
		{"alone/measurements", http.StatusBadRequest},
		{"alone/measurements?period=2h", http.StatusBadRequest},
		{"%24x/measurements?period=1h", http.StatusBadRequest},
	} {
		if r := m.admin.do("GET", "/api/containers/"+c.path, nil); r.Status != c.status {
			t.Errorf("%s: %d %s, want %d", c.path, r.Status, r.Raw, c.status)
		}
	}
	m.docker.listErr = errors.New("connection refused")
	if r := m.admin.do("GET", "/api/containers/alone/measurements?period=1h", nil); r.Status < http.StatusInternalServerError {
		t.Errorf("while Docker does not answer: %d %s", r.Status, r.Raw)
	}
}

func TestTheNetworkOfAContainerSaysWhereToLook(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.docker.system = []docker.Container{{ID: "f00d", Name: "marineris-caddy", Stack: "marineris", Service: "caddy", State: "running", System: true}}
	// A stack stored under the name of Marineris's own project has no page for it.
	if _, err := m.openDB().Exec(`UPDATE stacks SET name = 'marineris', compose = replace(compose, 'app:', 'caddy:') WHERE name = 'tools'`); err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]measurements.Elsewhere{
		"host":                       {Uses: "server"},
		"none":                       {Uses: "none"},
		"container:" + jellyfin:      {Uses: "container", Container: jellyfin, Stack: "media", Service: "jellyfin"},
		"container:marineris-caddy":  {Uses: "container", Container: "marineris-caddy"},
		"container:media-helper-1":   {Uses: "container", Container: "media-helper-1"}, // not in the file
		"container:0123456789abcdef": {Uses: "container"},
	} {
		m.runs(docker.Container{Name: "alone", NetworkMode: mode})
		m.round(10 * time.Second)
		wantElsewhere(t, mode, m.container("alone").Network.Elsewhere, want)
	}
}

// The list says which containers have their graphs on the page of a stack.
func TestTheListTellsTheContainersOfAStack(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.docker.system = []docker.Container{{ID: "f00d", Name: "marineris-caddy", Stack: "marineris", Service: "caddy", State: "running", System: true}}
	if _, err := m.openDB().Exec(`UPDATE stacks SET name = 'marineris', compose = replace(compose, 'app:', 'caddy:') WHERE name = 'tools'`); err != nil {
		t.Fatal(err)
	}
	m.runs(docker.Container{Name: "shop-worker-1", Stack: "shop", Service: "worker"})
	want := map[string]bool{
		jellyfin:          true,
		"media-helper-1":  false, // not in the file
		"web":             false,
		"shop-worker-1":   false,
		"marineris-caddy": false,
	}
	var list []struct {
		Name        string `json:"name"`
		ServicePage bool   `json:"service_page"`
	}
	if err := json.Unmarshal(mustDo(t, m.admin, "GET", "/api/containers", nil).Raw, &list); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, c := range list {
		if page, ok := want[c.Name]; ok {
			seen++
			if page != c.ServicePage {
				t.Errorf("%s: a page is %v, want %v", c.Name, c.ServicePage, page)
			}
		}
	}
	if seen != len(want) {
		t.Errorf("%d of %d containers listed", seen, len(want))
	}
}
