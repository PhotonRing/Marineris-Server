package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/measurements"
)

func (m *measured) allServices(period string) map[string]measurements.ServiceUse {
	m.t.Helper()
	var list struct {
		Services []measurements.ServiceUse `json:"services"`
	}
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/measurements/services?period="+period, nil).Raw, &list); err != nil {
		m.t.Fatal(err)
	}
	out := map[string]measurements.ServiceUse{}
	for _, s := range list.Services {
		key := s.Name
		if s.Stack != "" {
			key = s.Stack + "/" + s.Name
		}
		if _, twice := out[key]; twice {
			m.t.Errorf("%s is listed twice", key)
		}
		out[key] = s
	}
	return out
}

func written(f measurements.Figures) string {
	one := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprintf("%.1f", *v)
	}
	return one(f.Current) + " " + one(f.Average) + " " + one(f.Highest)
}

func wantUse(t *testing.T, what string, got measurements.ServiceUse, cpu, memory string) {
	t.Helper()
	if written(got.CPU) != cpu || written(got.Memory) != memory {
		t.Errorf("%s: processor %s, memory %s; want %s and %s", what, written(got.CPU), written(got.Memory), cpu, memory)
	}
}

func TestWhatEachServiceUsedOverAPeriod(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.docker.system = []docker.Container{{ID: "f00d", Name: "marineris-caddy", Stack: "marineris", Service: "caddy", State: "running", System: true}}
	m.runs(docker.Container{Name: "alone"})
	m.runs(docker.Container{Name: "shop-worker-2", Stack: "shop", Service: "worker"})
	m.runs(docker.Container{Name: "shop-worker-1", Stack: "shop", Service: "worker"})
	m.runs(docker.Container{Name: "tools-old-1", Stack: "tools", Service: "old"}) // no longer in the file
	all := []string{jellyfin, "tools-app-1", "alone", "shop-worker-1", "shop-worker-2", "tools-old-1", "marineris-caddy"}
	for _, u := range []docker.Usage{
		{CPU: 100, SystemCPU: 1000, Memory: 300},
		{CPU: 200, SystemCPU: 2000, Memory: 500},
		{CPU: 500, SystemCPU: 3000, Memory: 400},
	} {
		for i, name := range all {
			scaled := u
			scaled.CPU /= uint64(i + 1) //nolint:gosec // a small index
			m.uses(name, scaled)
		}
		m.round(10 * time.Second)
	}

	got := m.allServices("1h")
	wantUse(t, "of a stack", got["media/jellyfin"], "30.0 20.0 30.0", "400.0 400.0 500.0")
	wantUse(t, "of another stack", got["tools/app"], "15.0 10.0 15.0", "400.0 400.0 500.0")
	wantUse(t, "both containers of an outside project", got["shop/worker"], "13.5 9.0 13.5", "800.0 800.0 1000.0")
	for name, want := range map[string]struct {
		container string
		page      bool
	}{
		"media/jellyfin":  {jellyfin, true},
		"tools/app":       {"tools-app-1", true},
		"tools/old":       {"tools-old-1", false},
		"alone":           {"alone", false},
		"shop/worker":     {"shop-worker-1", false},
		"marineris/caddy": {"marineris-caddy", false},
	} {
		if s, ok := got[name]; !ok || s.Container != want.container || s.ServicePage != want.page || !s.Running {
			t.Errorf("%s: %+v, want %+v", name, s, want)
		}
	}

	// The figures are those of the graphs, whatever the period, also once the
	// samples have become averages.
	m.round(20 * time.Minute)
	m.round(26 * time.Hour)
	m.next(jellyfin, 900, 9000, 700)
	for period := range spans {
		graph := m.serviceOver("media", "jellyfin", period)
		of := func(s measurements.Series) string {
			return written(measurements.Figures{Current: s.Current, Average: s.Average, Highest: s.Highest})
		}
		wantUse(t, "over "+period, m.allServices(period)["media/jellyfin"], of(graph.CPU), of(graph.Memory))
	}
}

func TestAServiceThatIsGoneIsListedWhileItHasFigures(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.runs(docker.Container{Name: "shop-worker-1", Stack: "shop", Service: "worker"})
	m.runs(docker.Container{Name: "alone"})
	for _, name := range []string{"shop-worker-1", "alone"} {
		m.uses(name, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 100})
	}
	m.round(10 * time.Second)
	m.runs(docker.Container{Name: "alone", State: "exited"})
	m.docker.counters.gone("shop-worker-1")
	m.round(10 * time.Second)

	got := m.allServices("1h")
	wantUse(t, "gone", got["shop/worker"], "- - -", "- 100.0 100.0")
	if s := got["shop/worker"]; s.Container != "" || s.ServicePage || s.Running {
		t.Errorf("gone: %+v", s)
	}
	if s := got["alone"]; s.Container != "alone" || s.Running {
		t.Errorf("stopped: %+v", s)
	}
	m.round(2 * time.Hour)
	if s, ok := m.allServices("1h")["shop/worker"]; ok {
		t.Errorf("without figures in the period: %+v", s)
	}
	if _, ok := m.allServices("24h")["shop/worker"]; !ok {
		t.Error("it has figures over 24 hours")
	}
}

// What a total needs to know of each service: whether it runs, and whether it has
// a traffic of its own.
func TestWhatEachServiceUsesNow(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.runs(docker.Container{Name: "sidecar", Stack: "media", Service: "sidecar", NetworkMode: "container:" + jellyfin})
	m.runs(docker.Container{Name: "silent", Stack: "media", Service: "silent"})
	for _, in := range []uint64{1000, 3000} {
		m.carried("sidecar", in, in)
		m.carries(jellyfin, in, in/2)
	}
	got := m.allServices("1h")
	network := got["media/jellyfin"].Network
	if network.In == nil || *network.In != 200 || network.Out == nil || *network.Out != 100 || network.Elsewhere != nil {
		t.Errorf("a network of its own: %+v", network)
	}
	network = got["media/sidecar"].Network
	if network.In != nil || network.Out != nil {
		t.Errorf("the network of another: %+v", network)
	}
	wantElsewhere(t, "the network of another", network.Elsewhere, measurements.Elsewhere{Uses: "container", Container: jellyfin, Stack: "media", Service: "jellyfin"})
	// It runs, and nothing is known of it: a total cannot leave it out.
	if s, ok := got["media/silent"]; !ok || !s.Running || s.Memory.Current != nil {
		t.Errorf("one that never answered: %+v", s)
	}

	m.docker.listErr = errors.New("connection refused")
	m.round(10 * time.Second)
	if s := m.allServices("1h")["media/jellyfin"]; !s.Running || s.Memory.Current != nil {
		t.Errorf("while Docker does not answer: %+v", s)
	}
}

func TestTheServicesNeedAPeriod(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, period := range []string{"", "2h"} {
		if r := m.admin.do("GET", "/api/measurements/services?period="+period, nil); r.Status != http.StatusBadRequest {
			t.Errorf("%q: %d %s", period, r.Status, r.Raw)
		}
	}
	if r := mustDo(t, m.admin, "GET", "/api/measurements/services?period=1h", nil); string(r.Raw) != `{"services":[]}`+"\n" {
		t.Errorf("before anything is measured: %s", r.Raw)
	}
}
