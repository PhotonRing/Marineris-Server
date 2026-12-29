package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	// told is how many changes of the Alerts were read (changes).
	told int
	// hurried: the rounds do not wait for the messages on their way.
	hurried bool
	// unfollow ends the server's stream of Docker's events.
	unfollow func()
}

func newMeasured(t *testing.T) *measured {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	return measuredFrom(e, admin)
}

func measuredFrom(e *env, admin *client) *measured {
	m := &measured{env: e, admin: admin, at: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	m.followDocker()
	return m
}

func (m *measured) followDocker() {
	m.unfollow = m.docker.events.follow(m.srv)
	m.t.Cleanup(m.unfollow)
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
	m.docker.counters.mu.Lock()
	m.docker.counters.now = m.at
	m.docker.counters.mu.Unlock()
	m.docker.events.settle()
	m.srv.Measurements.Round(m.t.Context(), m.at)
	m.srv.components.running.Wait()
	if !m.hurried {
		m.srv.sending.Wait()
	}
}

// spans is what each period is drawn from: the seconds between two points, and
// how many there are.
var spans = map[string][2]int64{"1h": {10, 360}, "24h": {300, 288}, "7d": {1800, 336}, "90d": {21600, 360}}

func (m *measured) over(period string) measurements.Server {
	m.t.Helper()
	var out measurements.Server
	if err := json.Unmarshal(mustDo(m.t, m.admin, "GET", "/api/measurements/server?period="+period, nil).Raw, &out); err != nil {
		m.t.Fatal(err)
	}
	step, points := spans[period][0], spans[period][1]
	all := []measurements.Series{out.CPU, out.Memory, out.Network.In, out.Network.Out}
	for _, d := range out.Disks {
		all = append(all, d.Used)
	}
	for _, s := range all {
		// The last point is the one the last round falls in.
		last := s.Start.Unix() + (points-1)*step
		if at := m.at.Round(10 * time.Second).Unix(); int64(s.Step) != step || int64(len(s.Values)) != points || last%step != 0 || at < last || at >= last+step {
			m.t.Fatalf("%s: %d points %d seconds apart, from %s; the last round was at %s", period, len(s.Values), s.Step, s.Start, m.at)
		}
	}
	return out
}

func (m *measured) lastHour() measurements.Server {
	m.t.Helper()
	return m.over("1h")
}

// memory makes a round where this much is used, in GiB.
func (m *measured) memory(after time.Duration, used float64) {
	m.t.Helper()
	m.server(1000, 1000, uint64(used*gib), 8*gib)
	m.round(after)
}

// nothing makes a round where nothing can be read.
func (m *measured) nothing(after time.Duration) {
	m.t.Helper()
	for _, name := range []string{"stat", "meminfo"} {
		if err := os.Remove(filepath.Join(m.procDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.t.Fatal(err)
		}
	}
	m.round(after)
}

// restart stops the measurements, lets the test touch their file, and starts
// them again.
func (m *measured) restart(meanwhile func(path string)) {
	m.t.Helper()
	if err := m.srv.Measurements.Close(); err != nil {
		m.t.Fatal(err)
	}
	path := m.srv.Config.MeasurementsPath()
	if meanwhile != nil {
		meanwhile(path)
	}
	m.srv.Measurements = measurements.New(m.t.Context(), path, testMeter(m.procDir, m.srv.Config.DataDir, m.spaces), m.docker, slog.New(slog.NewTextHandler(m.log, nil)))
	m.t.Cleanup(func() { m.srv.Measurements.Close() })
}

// inGiB writes the points of a series that are not gaps, by their time, then
// its current, average and highest values.
func inGiB(s measurements.Series) string {
	var out []string
	for i, v := range s.Values {
		if v != nil {
			out = append(out, fmt.Sprintf("%s %.3f", s.Start.Add(time.Duration(i*s.Step)*time.Second).Format("02T15:04:05"), *v/gib))
		}
	}
	for _, v := range []*float64{s.Current, s.Average, s.Highest} {
		if v == nil {
			out = append(out, "-")
		} else {
			out = append(out, fmt.Sprintf("%.3f", *v/gib))
		}
	}
	return strings.Join(out, ", ")
}

func (m *measured) wantMemory(period, want string) {
	m.t.Helper()
	if got := inGiB(m.over(period).Memory); got != want {
		m.t.Errorf("memory over %s, %s:\n got %s\nwant %s", period, m.at.Format("02T15:04:05"), got, want)
	}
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
	if got.MemoryTotal == nil || *got.MemoryTotal != float64(8*gib) {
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
			t.Errorf("used: %v of %.0f", used, *disks[0].Total)
		}
	}
	if disks[0].Used.Values[357] != nil {
		t.Error("a point before the first round")
	}
}

// disks replaces the other disks, given with the device each is on; the data's
// is 0:1. They are found by the first round after a restart.
func (m *measured) disks(on map[string]string) {
	m.t.Helper()
	dir := filepath.Join(m.procDir, "host-disks")
	if err := os.RemoveAll(dir); err != nil {
		m.t.Fatal(err)
	}
	mounts := fmt.Sprintf("1 0 0:1 / %s rw - btrfs /dev/sda rw\n", m.srv.Config.DataDir)
	for name, device := range on {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			m.t.Fatal(err)
		}
		mounts += fmt.Sprintf("2 1 %s / %s ro - ext4 /dev/sdb rw\n", device, filepath.Join(dir, name))
	}
	m.proc("self/mountinfo", mounts)
}

// wantDisks compares the disks over the last hour, each with the number of its
// points; one without a total is "without a size".
func (m *measured) wantDisks(want string) {
	m.t.Helper()
	var got []string
	for _, d := range m.lastHour().Disks {
		points := 0
		for _, v := range d.Used.Values {
			if v != nil {
				points++
			}
		}
		one := fmt.Sprintf("%s: %d", d.Name, points)
		if d.Total == nil {
			one += " without a size"
		}
		if d.WithData {
			one += " with the data"
		}
		got = append(got, one)
	}
	if s := strings.Join(got, ", "); s != want {
		m.t.Errorf("%s, want %s", s, want)
	}
}

func TestTheOtherDisksAreMeasured(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.disks(map[string]string{"films": "8:17", "backup": "8:33", "old": "0:1"})
	m.round(0)
	m.round(10 * time.Second)
	m.wantDisks("Data: 2, backup: 2, films: 2, old: 0 without a size with the data")

	// Others at the next start: each keeps its own history, under its name.
	m.disks(map[string]string{"films": "0:1", "archive": "8:49", "backup": "8:33", "Data": "8:65"})
	m.restart(nil)
	m.round(10 * time.Second)
	m.wantDisks("Data: 3, Data: 1, archive: 1, backup: 3, films: 2 with the data")
	m.disks(map[string]string{"films": "8:17"})
	m.restart(nil)
	m.round(10 * time.Second)
	m.wantDisks("Data: 4, films: 3")

	// They become averages as the others do.
	m.nothing(48 * time.Hour)
	if got := m.over("7d").Disks[1]; got.Name != "films" || got.Total == nil || got.Used.Average == nil {
		t.Errorf("over 7 days: %+v", got)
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
	for _, period := range []string{"", "?period=", "?period=2h", "?period=60m", "?period=7D", "?period=90d%20"} {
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

func TestThePointsOfEachPeriod(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.memory(0, 1) // the 24th at 10:00
	m.memory(10*time.Second, 3)
	m.memory(6*time.Minute, 5)
	m.memory(10*time.Second, 7)
	m.memory(50*time.Minute, 2)
	m.wantMemory("1h", "24T10:00:00 1.000, 24T10:00:10 3.000, 24T10:06:10 5.000, 24T10:06:20 7.000, 24T10:56:20 2.000, 2.000, 3.600, 7.000")
	m.wantMemory("24h", "24T10:00:00 2.000, 24T10:05:00 6.000, 24T10:55:00 2.000, 2.000, 3.600, 7.000")
	// The highest is an average of 1 minute, then of 15.
	m.wantMemory("7d", "24T10:00:00 4.000, 24T10:30:00 2.000, 2.000, 3.600, 6.000")
	m.wantMemory("90d", "24T06:00:00 3.600, 2.000, 3.600, 4.000")

	// The last round found nothing.
	m.nothing(10 * time.Second)
	m.wantMemory("7d", "24T10:00:00 4.000, 24T10:30:00 2.000, -, 3.600, 6.000")
	if got := m.over("90d"); got.MemoryTotal == nil || *got.MemoryTotal != 8*gib {
		t.Errorf("total memory: %v", got.MemoryTotal)
	}
}

// A value is the same while it comes from the samples and once these are gone.
func TestValuesAgreeOnceTheSamplesAreAverages(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.memory(0, 1)
	// A minute with one sample does not weigh as much as one with three.
	m.memory(time.Minute, 3)
	m.memory(10*time.Second, 5)
	m.memory(10*time.Second, 7)
	const week = "24T10:00:00 4.000, "
	const quarter = "24T06:00:00 4.000, "
	m.wantMemory("7d", week+"7.000, 4.000, 5.000")
	m.wantMemory("90d", quarter+"7.000, 4.000, 4.000")
	m.nothing(20 * time.Second)
	m.wantMemory("7d", week+"-, 4.000, 5.000")
	m.nothing(20 * time.Minute)
	m.wantMemory("7d", week+"-, 4.000, 5.000")
	m.wantMemory("90d", quarter+"-, 4.000, 4.000")
	m.nothing(25 * time.Hour)
	m.wantMemory("24h", "-, -, -")
	m.wantMemory("7d", week+"-, 4.000, 5.000")
	m.wantMemory("90d", quarter+"-, 4.000, 4.000")
	m.nothing(7 * 24 * time.Hour)
	m.wantMemory("7d", "-, -, -")
	m.wantMemory("90d", quarter+"-, 4.000, 4.000")
	m.nothing(90 * 24 * time.Hour)
	m.wantMemory("90d", "-, -, -")
}

func TestAveragesMissedWhileStopped(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.memory(0, 2)
	m.memory(10*time.Second, 4)
	m.restart(nil)
	// The samples are too old by now: their averages are not.
	m.memory(48*time.Hour, 1)
	m.wantMemory("24h", "26T10:00:00 1.000, 1.000, 1.000, 1.000")
	m.wantMemory("7d", "24T10:00:00 3.000, 26T10:00:00 1.000, 1.000, 2.333, 3.000")
	m.wantMemory("90d", "24T06:00:00 3.000, 26T06:00:00 1.000, 1.000, 2.333, 3.000")
}

// What is too old is deleted, and does not come back when the clock is set back.
func TestWhatIsTooOldIsDeleted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		period string
		kept   time.Duration
	}{{"1h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}, {"90d", 90 * 24 * time.Hour}} {
		t.Run(c.period, func(t *testing.T) {
			t.Parallel()
			m := newMeasured(t)
			m.memory(0, 2)
			m.nothing(c.kept - time.Hour)
			m.nothing(30*time.Minute - m.at.Sub(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)))
			if got := m.over(c.period).Memory.Average; got == nil {
				t.Errorf("deleted before its time")
			}
			m.nothing(c.kept + time.Hour)
			m.nothing(-c.kept - time.Hour)
			if got := m.over(c.period).Memory.Average; got != nil {
				t.Errorf("still there: %v", *got/gib)
			}
		})
	}
}

// After the clock was set back, the averages follow it.
func TestAveragesAfterTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.memory(0, 2)
	m.memory(2*time.Hour, 4)
	m.nothing(20 * time.Minute)
	m.memory(-80*time.Minute, 6) // 11:00
	m.wantMemory("7d", "24T10:00:00 2.000, 24T11:00:00 6.000, 6.000, 4.000, 6.000")
	m.nothing(20 * time.Minute)
	m.wantMemory("7d", "24T10:00:00 2.000, 24T11:00:00 6.000, -, 4.000, 6.000")
}

func TestAnUnusableFileIsSetAside(t *testing.T) {
	t.Parallel()
	write := func(content string) func(string) {
		return func(path string) {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Error(err)
			}
		}
	}
	for what, spoil := range map[string]func(path string){
		"not a database": write(strings.Repeat("not a database ", 1000)),
		"cut": func(path string) {
			if err := os.Truncate(path, 5000); err != nil {
				t.Error(err)
			}
		},
		"damaged after its first page": func(path string) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Error(err)
			}
			copy(b[4096:], strings.Repeat("\xff", len(b)-4096))
			write(string(b))(path)
		},
		"another format": func(path string) {
			os.Remove(path)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`CREATE TABLE samples (subject INTEGER, time INTEGER, cpu REAL)`); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasured(t)
			m.memory(0, 2)
			var spoilt []byte
			m.restart(func(path string) {
				write("the one set aside before")(path + ".old")
				spoil(path)
				spoilt, _ = os.ReadFile(path)
			})
			m.memory(10*time.Second, 3)
			m.memory(10*time.Second, 4)
			m.wantMemory("1h", "24T10:00:10 3.000, 24T10:00:20 4.000, 4.000, 3.500, 4.000")
			m.wantMemory("90d", "24T06:00:00 3.500, 4.000, 3.500, 3.500")
			path := m.srv.Config.MeasurementsPath()
			aside, err := os.ReadFile(path + ".old")
			// Opening it may have changed its header.
			if err != nil || len(aside) != len(spoilt) || !slices.Equal(aside[100:], spoilt[100:]) {
				t.Errorf("what is set aside is not the file: %d bytes, %v", len(aside), err)
			}
			if got := strings.Count(m.log.String(), "set_aside="+path+".old"); got != 1 {
				t.Errorf("said %d times:\n%s", got, m.log.String())
			}
			// The empty one is kept from then on.
			m.restart(nil)
			m.memory(10*time.Second, 5)
			m.wantMemory("90d", "24T06:00:00 4.000, 5.000, 4.000, 4.000")
		})
	}
}

func TestAWriteThatFailsIsLoggedOnce(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.memory(0, 1)
	other, err := sql.Open("sqlite", m.srv.Config.MeasurementsPath())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := other.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	const failed, works = "the measurements cannot be written", "the measurements are written again"
	for n := 1; n <= 2; n++ {
		exec(`CREATE TRIGGER full BEFORE INSERT ON samples BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
		for range 3 {
			m.memory(10*time.Second, 2)
			mustDo(t, m.admin, "GET", "/api/overview", nil)
			m.over("1h")
		}
		if log := m.log.String(); strings.Count(log, failed) != n || strings.Count(log, works) != n-1 {
			t.Errorf("failure %d:\n%s", n, log)
		}
		exec(`DROP TRIGGER full`)
		m.memory(10*time.Second, 3)
		m.memory(10*time.Second, 3)
		wantPoints(t, "after the failure", m.lastHour().Memory, "-", "-", "-", "3221225472.0", "3221225472.0")
		if log := m.log.String(); strings.Count(log, failed) != n || strings.Count(log, works) != n {
			t.Errorf("after failure %d:\n%s", n, log)
		}
	}
}

func TestAFileThatCannotBeOpenedIsTriedAgain(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	m.restart(func(path string) {
		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
	})
	m.memory(0, 1)
	m.memory(10*time.Second, 1)
	if r := m.admin.do("GET", "/api/measurements/server?period=1h", nil); r.Status != http.StatusServiceUnavailable {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if n := strings.Count(m.log.String(), "the measurements cannot be written"); n != 1 {
		t.Errorf("logged %d times", n)
	}
	if err := os.Remove(m.srv.Config.MeasurementsPath()); err != nil {
		t.Fatal(err)
	}
	m.memory(10*time.Second, 2)
	m.wantMemory("1h", "24T10:00:20 2.000, 2.000, 2.000, 2.000")
}

// The network and the disk go through the same averages as the rest.
func TestTheNetworkAndTheDiskAreKeptAsLong(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	for _, carried := range []uint64{0, 1000, 4000} {
		m.network("host-net-dev", carried, 2*carried)
		m.memory(10*time.Second, 1)
	}
	disk := m.lastHour().Disks[0]
	if disk.Used.Current == nil || disk.Total == nil {
		t.Fatalf("the disk of the data: %+v", disk)
	}
	m.restart(nil)
	m.nothing(48 * time.Hour)
	if got := m.over("24h"); got.Network.In.Average != nil {
		t.Errorf("samples kept: %v", *got.Network.In.Average)
	}
	for _, period := range []string{"7d", "90d"} {
		got := m.over(period)
		for what, c := range map[string]struct {
			got  *float64
			want float64
		}{
			"in":  {got.Network.In.Average, 200}, // 100, then 300 bytes per second
			"out": {got.Network.Out.Average, 400},
		} {
			if c.got == nil || math.Abs(*c.got-c.want) > 0.001 {
				t.Errorf("%s over %s: %v, want %v", what, period, c.got, c.want)
			}
		}
		if d := got.Disks[0]; d.Used.Average == nil || d.Used.Highest == nil || d.Total == nil || *d.Total != *disk.Total {
			t.Errorf("the disk over %s: %+v", period, d)
		}
	}
}
