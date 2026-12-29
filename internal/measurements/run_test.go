package measurements

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/sysinfo"
)

// slowHost takes a time to read, and counts its readings.
type slowHost struct {
	takes    func(reading int64) time.Duration
	readings atomic.Int64
	at       []time.Time
}

func (h *slowHost) Read(time.Time) sysinfo.Reading {
	n := h.readings.Add(1)
	h.at = append(h.at, time.Now())
	time.Sleep(h.takes(n))
	return sysinfo.Reading{}
}

func TestARoundEveryTenSecondsUntilItIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The third round takes 25 seconds.
		host := &slowHost{takes: func(reading int64) time.Duration {
			if reading == 3 {
				return 25 * time.Second
			}
			return 50 * time.Millisecond
		}}
		h := New(t.Context(), filepath.Join(t.TempDir(), "m.db"), host, noContainers{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		time.Sleep(3 * time.Second) // Marineris starts between two rounds
		from := time.Now().Add(-3 * time.Second)
		h.Start()
		time.Sleep(65 * time.Second)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		// Those of 30 and 40 seconds are skipped.
		want := []time.Duration{3, 10, 20, 50, 60}
		if len(host.at) != len(want) {
			t.Fatalf("rounds at %v", host.at)
		}
		for i, at := range host.at {
			if at.Sub(from) != want[i]*time.Second {
				t.Errorf("round %d after %s, want %ds", i, at.Sub(from), want[i])
			}
		}
		time.Sleep(time.Minute)
		if n := host.readings.Load(); n != int64(len(want)) {
			t.Errorf("%d rounds once closed, %d before", n, len(want))
		}
	})
}

func TestTheNextRound(t *testing.T) {
	at := func(seconds float64) time.Time {
		return time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC).Add(time.Duration(seconds * float64(time.Second)))
	}
	for _, c := range []struct {
		what            string
		slot, now, want float64
	}{
		{"on time", 10, 10.1, 20},
		{"woken a little early", 10, 9.99, 20},
		{"a long round, still in time", 10, 19, 20},
		{"a round that overran", 10, 21, 30},
		{"the clock went forward", 10, 3605, 3610},
		{"the clock went back", 3600, 12, 20},
	} {
		if got := nextRound(at(c.slot), at(c.now)); !got.Equal(at(c.want)) {
			t.Errorf("%s: %s, want %s", c.what, got, at(c.want))
		}
	}
}

type noContainers struct{}

func (noContainers) List(context.Context) ([]docker.Container, error) { return nil, nil }
func (noContainers) Usage(context.Context, string) (docker.Usage, error) {
	return docker.Usage{}, docker.ErrNotRunning
}

// slowDocker has containers that never answer.
type slowDocker struct {
	listHangs bool
	hang      int
	asked     atomic.Int64
	atOnce    atomic.Int64
	most      atomic.Int64
}

func (d *slowDocker) List(ctx context.Context) ([]docker.Container, error) {
	if d.listHangs {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var out []docker.Container
	for n := range d.hang + 1 {
		out = append(out, docker.Container{ID: strconv.Itoa(n), Name: "c" + strconv.Itoa(n), Stack: "media", Service: "s" + strconv.Itoa(n), State: "running"})
	}
	return out, nil
}

func (d *slowDocker) Usage(ctx context.Context, id string) (docker.Usage, error) {
	d.asked.Add(1)
	d.most.Store(max(d.most.Load(), d.atOnce.Add(1)))
	defer d.atOnce.Add(-1)
	if id == "0" {
		return docker.Usage{CPU: 1, SystemCPU: 1, Memory: 1000}, nil
	}
	<-ctx.Done()
	return docker.Usage{}, ctx.Err()
}

type fixedHost struct{}

func (fixedHost) Read(time.Time) sysinfo.Reading {
	cpu := 50.0
	return sysinfo.Reading{CPUPercent: &cpu}
}

// Whatever Docker does, the server is measured, and in time for the next round.
func TestContainersThatDoNotAnswerDoNotHoldTheRest(t *testing.T) {
	for what, c := range map[string]struct {
		docker *slowDocker
		takes  time.Duration
		memory bool // of the container that answers
	}{
		"no list":                     {&slowDocker{listHangs: true}, 3 * time.Second, false},
		"one container":               {&slowDocker{hang: 1}, 2 * time.Second, true},
		"more than there is time for": {&slowDocker{hang: 60}, 7 * time.Second, true},
	} {
		t.Run(what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := New(t.Context(), filepath.Join(t.TempDir(), "m.db"), fixedHost{}, c.docker, slog.New(slog.NewTextHandler(io.Discard, nil)))
				defer h.Close()
				start := time.Now()
				h.Round(t.Context(), start)
				if took := time.Since(start); took != c.takes {
					t.Errorf("the round took %s, want %s", took, c.takes)
				}
				server, err := h.Server(t.Context(), "1h")
				if err != nil || server.CPU.Current == nil {
					t.Errorf("the server is not measured: %v", err)
				}
				service, err := h.Service(t.Context(), "media", "s0", "1h")
				if err != nil || (service.Memory.Current != nil) != c.memory {
					t.Errorf("the container that answers: %v %v", service.Memory.Current, err)
				}
				if most := c.docker.most.Load(); most > 4 {
					t.Errorf("%d containers asked at the same time", most)
				}
			})
		})
	}
}

// lateDocker answers with the list of before a change made meanwhile.
type lateDocker struct {
	noContainers
	list      []docker.Container
	meanwhile func()
}

func (d *lateDocker) List(context.Context) ([]docker.Container, error) {
	if d.meanwhile != nil {
		d.meanwhile()
	}
	return d.list, nil
}

func TestAListOfBeforeARenameBringsNoNetworkBack(t *testing.T) {
	d := &lateDocker{list: []docker.Container{{ID: "1", Name: "blog-app-1", Stack: "blog", Service: "app", State: "running", NetworkMode: "host"}}}
	h := New(t.Context(), filepath.Join(t.TempDir(), "m.db"), fixedHost{}, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer h.Close()
	at := time.Now()
	h.Round(t.Context(), at)
	want := func(what, project string, known bool) {
		t.Helper()
		got, err := h.Service(t.Context(), project, "app", "1h")
		if err != nil || (got.Network.Elsewhere != nil) != known {
			t.Errorf("%s: %s uses the network of %+v, %v", what, project, got.Network.Elsewhere, err)
		}
	}
	want("before", "blog", true)
	d.meanwhile = func() {
		if err := h.RenameProject(t.Context(), "blog", "journal"); err != nil {
			t.Error(err)
		}
	}
	h.Round(t.Context(), at.Add(step))
	want("renamed", "blog", false)
	want("renamed", "journal", true)
	d.meanwhile = func() {
		if err := h.DeleteProject(t.Context(), "journal"); err != nil {
			t.Error(err)
		}
	}
	d.list[0].Stack = "journal"
	h.Round(t.Context(), at.Add(2*step))
	want("deleted", "journal", false)
}
