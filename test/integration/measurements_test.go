//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type measuredSeries struct {
	Start   time.Time  `json:"start"`
	Step    int        `json:"step"`
	Values  []*float64 `json:"values"`
	Current *float64   `json:"current"`
}

// known is how many points there are before a time.
func (s measuredSeries) known(before time.Time) int {
	n := 0
	for i, v := range s.Values {
		if v != nil && s.Start.Add(time.Duration(i*s.Step)*time.Second).Before(before) {
			n++
		}
	}
	return n
}

type measuredService struct {
	CPU         measuredSeries `json:"cpu"`
	Memory      measuredSeries `json:"memory"`
	MemoryLimit *float64       `json:"memory_limit"`
	Network     struct {
		In        measuredSeries `json:"in"`
		Out       measuredSeries `json:"out"`
		Elsewhere *struct {
			Uses, Container, Stack, Service string
		} `json:"elsewhere"`
	} `json:"network"`
}

func lastHourOf(t *testing.T, a *api, stack, service string) measuredService {
	t.Helper()
	return measuredAt(t, a, "/api/stacks/"+stack+"/services/"+service)
}

func measuredAt(t *testing.T, a *api, path string) measuredService {
	t.Helper()
	path += "/measurements?period=1h"
	code, _, raw := a.do("GET", path, nil)
	var out measuredService
	if err := json.Unmarshal(raw, &out); err != nil || code != 200 {
		t.Fatalf("%s: HTTP %d %v: %s", path, code, err, raw)
	}
	return out
}

// servicesAreMeasured reads the measurements of a service that keeps half a
// processor busy, holds 20 MiB and has a memory limit, then recreates it and renames
// its stack. Another one uses its network.
func servicesAreMeasured(t *testing.T, a *api) {
	const mib = 1 << 20
	const stack = "it-metrics"
	const renamed = stack + "-renamed"
	t.Cleanup(func() {
		for _, name := range []string{stack, renamed} {
			_, _, _ = a.do("DELETE", "/api/stacks/"+name+"?volumes=true", nil)
		}
	})
	// The file it writes stays in the kernel's cache, which is not its memory.
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  busy:
    image: busybox:1.37.0
    command: ["sh", "-c", "dd if=/dev/zero of=/dev/shm/held bs=1M count=20; dd if=/dev/zero of=/tmp/cached bs=1M count=20; while :; do :; done"]
    cpus: 0.5
    mem_limit: 64m
    stop_grace_period: 1s
  idle:
    image: busybox:1.37.0
    command: [sleep, infinity]
    stop_grace_period: 1s
  follower:
    image: busybox:1.37.0
    command: [sleep, infinity]
    network_mode: service:busy
    stop_grace_period: 1s
`})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	processors, err := strconv.ParseFloat(strings.TrimSpace(docker(t, "info", "--format", "{{.NCPU}}")), 64)
	if err != nil {
		t.Fatal(err)
	}
	measured := func(what string) measuredService {
		t.Helper()
		var got measuredService
		// Two rounds, ten seconds apart, and the first share may hold its start.
		waitFor(t, what, time.Minute, func() error {
			got = lastHourOf(t, a, stack, "busy")
			if got.CPU.Current == nil || got.Memory.Current == nil {
				return fmt.Errorf("processor %v, memory %v", got.CPU.Current, got.Memory.Current)
			}
			if cores := *got.CPU.Current / 100 * processors; cores < 0.3 || cores > 0.6 {
				return fmt.Errorf("%.2f processors busy, want 0.5", cores)
			}
			return nil
		})
		return got
	}
	got := measured("the measurements of the busy service")
	if got.MemoryLimit == nil || *got.MemoryLimit != 64*mib {
		t.Errorf("memory limit: %v", got.MemoryLimit)
	}
	id := strings.TrimSpace(docker(t, "ps", "-q", "--filter", "label=com.docker.compose.project="+stack, "--filter", "label=com.docker.compose.service=busy"))
	used, _, _ := strings.Cut(docker(t, "stats", "--no-stream", "--format", "{{.MemUsage}}", id), "MiB")
	theirs, err := strconv.ParseFloat(used, 64)
	if err != nil {
		t.Fatal(err)
	}
	if ours := *got.Memory.Current / mib; ours < 20 || ours > 30 || math.Abs(ours-theirs) > 2 {
		t.Errorf("memory: %.1f MiB, docker stats says %.1f", ours, theirs)
	}
	if idle := lastHourOf(t, a, stack, "idle"); idle.Memory.Current == nil || idle.MemoryLimit != nil {
		t.Errorf("a service without a limit: memory %v, limit %v", idle.Memory.Current, idle.MemoryLimit)
	}

	if got.Network.In.Current == nil || got.Network.Out.Current == nil || got.Network.Elsewhere != nil {
		t.Errorf("the network of a service that has its own: %+v", got.Network)
	}
	follower := lastHourOf(t, a, stack, "follower")
	if e := follower.Network.Elsewhere; e == nil || e.Uses != "container" || e.Container != stack+"-busy-1" || e.Stack != stack || e.Service != "busy" {
		t.Errorf("the network of a service that uses another's: %+v", e)
	}
	if follower.Memory.Current == nil || follower.Network.In.known(time.Now()) != 0 || follower.Network.Out.known(time.Now()) != 0 {
		t.Errorf("the figures of a service that uses another's network: memory %v, network %+v", follower.Memory.Current, follower.Network)
	}

	recreated := time.Now()
	before := lastHourOf(t, a, stack, "busy").CPU.known(recreated)
	a.must("POST", "/api/stacks/"+stack+"/services/busy/recreate", nil)
	if now := strings.TrimSpace(docker(t, "ps", "-q", "--filter", "label=com.docker.compose.project="+stack, "--filter", "label=com.docker.compose.service=busy")); now == id || now == "" {
		t.Fatalf("the container was not replaced: %q", now)
	}
	waitFor(t, "a measurement of the new container", time.Minute, func() error {
		after := lastHourOf(t, a, stack, "busy").CPU
		if n := after.known(time.Now()); n < before+2 {
			return fmt.Errorf("%d points, %d before", n, before)
		}
		return nil
	})
	after := measured(`the measurements after "Recreate"`)
	if n := after.CPU.known(recreated); n < before {
		t.Errorf("%d points from before, there were %d", n, before)
	}
	if after.MemoryLimit == nil || *after.MemoryLimit != 64*mib {
		t.Errorf("memory limit after: %v", after.MemoryLimit)
	}

	// Rounds go on every ten seconds, also while the stack is taken down.
	before = lastHourOf(t, a, stack, "busy").CPU.known(time.Now())
	a.must("POST", "/api/stacks/"+stack+"/rename", map[string]any{"name": renamed})
	followed := lastHourOf(t, a, renamed, "busy")
	if n := followed.CPU.known(time.Now()); n < before || followed.MemoryLimit == nil {
		t.Errorf("%d points after the rename, there were %d; memory limit %v", n, before, followed.MemoryLimit)
	}
	waitFor(t, "a measurement under the new name", time.Minute, func() error {
		if n := lastHourOf(t, a, renamed, "busy").CPU.known(time.Now()); n < before+2 {
			return fmt.Errorf("%d points, %d before", n, before)
		}
		return nil
	})
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n  busy:\n    image: busybox:1.37.0\n"})
	if left := lastHourOf(t, a, stack, "busy"); left.Memory.known(time.Now()) != 0 || left.MemoryLimit != nil {
		t.Errorf("a new stack of the former name has %d points and the limit %v", left.Memory.known(time.Now()), left.MemoryLimit)
	}
}

// containersOutsideTheStacksAreMeasured reads the measurements of every container
// of Marineris, of one made by hand on the server's network, and of a Compose
// project made outside Marineris, with two containers for its service.
func containersOutsideTheStacksAreMeasured(t *testing.T, a *api) {
	const alone, project = "it-alone", "it-outside"
	workers := []string{project + "-worker-1", project + "-worker-2"}
	remove := func() {
		_ = exec.Command("docker", append([]string{"rm", "-f", alone}, workers...)...).Run()
	}
	remove()
	t.Cleanup(remove)
	docker(t, "run", "-d", "--name", alone, "--network", "host", "busybox:1.37.0", "sleep", "infinity")
	for _, name := range workers {
		docker(t, "run", "-d", "--name", name, "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.service=worker",
			"busybox:1.37.0", "sh", "-c", "dd if=/dev/zero of=/dev/shm/held bs=1M count=20; sleep infinity")
	}

	_, _, raw := a.do("GET", "/api/containers", nil)
	var list []struct {
		Name, State string
		System      bool
		ServicePage bool `json:"service_page"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	names := append([]string{alone}, workers...)
	for _, c := range list {
		if (c.System || slices.Contains(names, c.Name)) && c.ServicePage {
			t.Errorf("%s has the page of a stack", c.Name)
		}
		if c.System && c.State == "running" {
			names = append(names, c.Name)
		}
	}
	for _, own := range []string{"marineris", "marineris-caddy", "marineris-authelia", "marineris-socket-proxy"} {
		if !slices.Contains(names, own) {
			t.Errorf("%s is not among Marineris's containers: %v", own, names)
		}
	}
	for _, name := range names {
		waitFor(t, "the measurements of "+name, time.Minute, func() error {
			got := measuredAt(t, a, "/api/containers/"+name)
			if got.CPU.Current == nil || got.Memory.Current == nil || *got.Memory.Current <= 0 {
				return fmt.Errorf("processor %v, memory %v", got.CPU.Current, got.Memory.Current)
			}
			if got.Network.Elsewhere == nil && got.Network.In.Current == nil {
				return fmt.Errorf("no network figure")
			}
			return nil
		})
	}
	if e := measuredAt(t, a, "/api/containers/"+alone).Network.Elsewhere; e == nil || e.Uses != "server" {
		t.Errorf("the network of a container on the server's: %+v", e)
	}
	const mib = 1 << 20
	for _, name := range workers {
		if held := *measuredAt(t, a, "/api/containers/"+name).Memory.Current / mib; held < 40 || held > 60 {
			t.Errorf("%s: %.1f MiB, want the 40 that both hold", name, held)
		}
	}
	if code, _, raw := a.do("GET", "/api/containers/it-nothing/measurements?period=1h", nil); code != 404 {
		t.Errorf("an unknown container: HTTP %d: %s", code, raw)
	}
}
