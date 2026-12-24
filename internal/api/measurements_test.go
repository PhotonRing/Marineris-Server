package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/measurements"
)

// measured is a server whose /proc and rounds of measurement the test gives.
type measured struct {
	*env
	admin *client
	// at is the time of the last round.
	at time.Time
}

func newMeasured(t *testing.T) *measured {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	return &measured{env: e, admin: admin, at: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
}

const gib = 1 << 30

// server writes what /proc says: the processor's time since the start, and the
// memory.
func (m *measured) server(busy, idle, memUsed, memTotal uint64) {
	m.t.Helper()
	m.proc("stat", fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\n", busy, idle))
	m.proc("meminfo", fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\n", memTotal/1024, (memTotal-memUsed)/1024))
}

// network writes the counters of the server's network, or those of Marineris's
// container ("net/dev").
func (m *measured) network(file string, in, out uint64) {
	m.t.Helper()
	m.proc(file, fmt.Sprintf("  eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0\n", in, out))
}

func (e *env) proc(name, content string) {
	e.t.Helper()
	path := filepath.Join(e.procDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// round measures once, this long after the round before.
func (m *measured) round(after time.Duration) {
	m.t.Helper()
	m.at = m.at.Add(after)
	m.srv.Measurements.Round(m.t.Context(), m.at)
}

func (m *measured) lastHour() measurements.Server {
	m.t.Helper()
	var out measurements.Server
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/measurements/server?period=1h", nil).Raw, &out); err != nil {
		m.t.Fatal(err)
	}
	all := []measurements.Series{out.CPU, out.Memory, out.Network.In, out.Network.Out}
	for _, d := range out.Disks {
		all = append(all, d.Used)
	}
	for _, s := range all {
		if end := s.Start.Add(359 * 10 * time.Second); s.Step != 10 || len(s.Values) != 360 || !end.Equal(m.at.Round(10*time.Second)) {
			m.t.Fatalf("%d points %d seconds apart, up to %s; the last round was at %s", len(s.Values), s.Step, end, m.at)
		}
	}
	return out
}

// lastPoints writes the n last points of a series, a gap as "-".
func lastPoints(s measurements.Series, n int) []string {
	out := []string{}
	for _, v := range s.Values[len(s.Values)-n:] {
		if v == nil {
			out = append(out, "-")
		} else {
			out = append(out, fmt.Sprintf("%.1f", *v))
		}
	}
	return out
}

func wantPoints(t *testing.T, what string, s measurements.Series, want ...string) {
	t.Helper()
	if got := lastPoints(s, len(want)); !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestTheServerIsMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.server(1000, 9000, 2*gib, 8*gib)
	m.round(0)
	m.server(1250, 9750, 3*gib, 8*gib) // 250 of 1000
	m.round(10 * time.Second)
	m.server(2250, 9750, 4*gib, 8*gib) // all of it
	m.round(10 * time.Second)

	got := m.lastHour()
	wantPoints(t, "processor", got.CPU, "-", "-", "25.0", "100.0")
	wantPoints(t, "memory", got.Memory, "-", "2147483648.0", "3221225472.0", "4294967296.0")
	if got.MemoryTotal == nil || *got.MemoryTotal != 8*gib {
		t.Errorf("total memory: %v", got.MemoryTotal)
	}
}

func TestWhatWasNotMeasuredIsAGap(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.server(1000, 9000, gib, 8*gib)
	m.round(0)
	m.server(1500, 9500, gib, 8*gib)
	m.round(10 * time.Second)
	// The processor's time starts again from a lower figure, all of it or a part.
	m.server(100, 900, gib, 8*gib)
	m.round(10 * time.Second)
	m.server(2000, 800, gib, 8*gib)
	m.round(10 * time.Second)
	m.server(2100, 1700, gib, 8*gib)
	m.round(10 * time.Second)
	wantPoints(t, "a counter that goes down", m.lastHour().CPU, "-", "50.0", "-", "-", "10.0")

	// Two rounds that did not take place.
	m.server(2200, 1800, gib, 8*gib)
	m.round(30 * time.Second)
	got := m.lastHour()
	wantPoints(t, "after missed rounds", got.CPU, "10.0", "-", "-", "50.0")
	wantPoints(t, "memory after missed rounds", got.Memory, "1073741824.0", "-", "-", "1073741824.0")

	// Nothing can be read, then all again.
	for _, name := range []string{"stat", "meminfo"} {
		if err := os.Remove(filepath.Join(m.procDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	m.round(10 * time.Second)
	m.server(3000, 3000, gib, 8*gib)
	m.round(10 * time.Second)
	m.server(3300, 3700, gib, 8*gib)
	m.round(10 * time.Second)
	got = m.lastHour()
	wantPoints(t, "around a failed reading", got.CPU, "50.0", "-", "-", "30.0")
	wantPoints(t, "memory around a failed reading", got.Memory, "1073741824.0", "-", "1073741824.0", "1073741824.0")
}

func TestTheNetworkIsMeasuredAsRates(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.network("net/dev", 5, 5) // the container's, which nobody reads
	m.network("host-net-dev", 1_000_000, 500_000)
	m.round(0)
	m.network("host-net-dev", 1_020_000, 500_000)
	m.round(10 * time.Second)
	m.network("host-net-dev", 1_050_000, 506_000) // a round was missed
	m.round(20 * time.Second)
	got := m.lastHour().Network
	wantPoints(t, "in", got.In, "-", "2000.0", "-", "1500.0")
	wantPoints(t, "out", got.Out, "-", "0.0", "-", "300.0")
	if got.ContainerOnly {
		t.Error("the server's figures are said to be the container's")
	}

	// The server restarted: its counters start again from zero.
	m.network("host-net-dev", 700, 900_000)
	m.round(10 * time.Second)
	m.network("host-net-dev", 1700, 901_000)
	m.round(10 * time.Second)
	got = m.lastHour().Network
	wantPoints(t, "in, after a restart", got.In, "1500.0", "-", "100.0")
	wantPoints(t, "out, after a restart", got.Out, "300.0", "-", "100.0")

	// Nothing can be read, then all again.
	for _, name := range []string{"host-net-dev", "net/dev"} {
		if err := os.Remove(filepath.Join(m.procDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	m.round(10 * time.Second)
	m.network("host-net-dev", 2700, 902_000)
	m.round(10 * time.Second)
	m.network("host-net-dev", 3700, 903_000)
	m.round(10 * time.Second)
	wantPoints(t, "in, around a failed reading", m.lastHour().Network.In, "100.0", "-", "-", "100.0")
}

func TestTheNetworkOfTheContainerAlone(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.network("net/dev", 1000, 1000)
	m.round(0)
	m.network("net/dev", 3000, 2000)
	m.round(10 * time.Second)
	got := m.lastHour().Network
	wantPoints(t, "in", got.In, "-", "200.0")
	wantPoints(t, "out", got.Out, "-", "100.0")
	if !got.ContainerOnly {
		t.Error("nothing says that these are the container's figures")
	}

	// The server's counters are others: no rate between the two.
	m.network("host-net-dev", 9_000_000, 9_000_000)
	m.round(10 * time.Second)
	m.network("host-net-dev", 9_005_000, 9_001_000)
	m.round(10 * time.Second)
	got = m.lastHour().Network
	wantPoints(t, "in, once the server's are there", got.In, "200.0", "-", "500.0")
	if got.ContainerOnly {
		t.Error("the server's figures are said to be the container's")
	}
}

func TestTheDiskOfTheDataIsMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.round(0)
	m.round(10 * time.Second)
	disks := m.lastHour().Disks
	if len(disks) != 1 || disks[0].Name != "Data" || disks[0].Total == nil {
		t.Fatalf("%+v", disks)
	}
	for _, used := range disks[0].Used.Values[358:] {
		if used == nil || *used <= 0 || *used > float64(*disks[0].Total) {
			t.Errorf("used: %v of %d", used, *disks[0].Total)
		}
	}
	if disks[0].Used.Values[357] != nil {
		t.Error("a point before the first round")
	}
}

// A round runs a little before or after its time: each has its own point all
// the same.
func TestARoundThatIsNotOnTimeHasItsPoint(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for i, late := range []time.Duration{0, 10*time.Second + 900*time.Millisecond, 9 * time.Second, 10*time.Second + 200*time.Millisecond} {
		m.server(uint64(1000+i*100), uint64(1000+i*100), gib, 8*gib)
		m.round(late)
	}
	wantPoints(t, "processor", m.lastHour().CPU, "-", "-", "50.0", "50.0", "50.0")
}

func TestTheMeasurementsAreInAFileOfTheirOwn(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.server(1000, 1000, gib, 8*gib)
	m.round(0)
	info, err := os.Stat(m.srv.Config.MeasurementsPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || filepath.Dir(m.srv.Config.MeasurementsPath()) != m.srv.Config.DataDir || m.srv.Config.MeasurementsPath() == m.srv.Config.DBPath() {
		t.Errorf("%s: %v", m.srv.Config.MeasurementsPath(), info.Mode())
	}
	// What SQLite puts next to it as well.
	files, err := fs.Glob(os.DirFS(m.srv.Config.DataDir), "measurements.db*")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if info, err := os.Stat(filepath.Join(m.srv.Config.DataDir, f)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, info, err)
		}
	}
}

func TestThePeriodOfTheMeasurements(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, period := range []string{"", "?period=", "?period=2h", "?period=60m"} {
		r := m.admin.do("GET", "/api/measurements/server"+period, nil)
		details, _ := r.Body["details"].(map[string]any)
		if r.Status != http.StatusBadRequest || details["field"] != "period" {
			t.Errorf("%q: %d %s", period, r.Status, r.Raw)
		}
	}
	// Before the first round, all of it is a gap.
	r := mustDo(t, m.admin, "GET", "/api/measurements/server?period=1h", nil)
	if values, _ := r.Body["cpu"].(map[string]any)["values"].([]any); len(values) != 360 || slices.ContainsFunc(values, func(v any) bool { return v != nil }) {
		t.Errorf("before the first round: %s", r.Raw)
	}
}

func TestTheMeasurementsAreForAdministrators(t *testing.T) {
	t.Parallel()
	e, owner := hubEnv(t)
	const path = "/api/measurements/server?period=1h"
	mustDo(t, owner, "GET", path, nil)
	if r := e.autheliaClient("carol").do("GET", path, nil); r.Status != http.StatusForbidden || r.code() != "not_allowed" {
		t.Errorf("carol: %d %s", r.Status, r.Raw)
	}
}
