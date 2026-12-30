//go:build integration

package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
)

// taken is what a container takes at a moment: memory in MiB, percents of a processor, and
// threads.
type taken struct{ mib, processor, threads float64 }

func takenBy(name string) (now taken, err error) {
	out, err := exec.Command("docker", "stats", "--no-stream", "--format", "{{.MemUsage}} / {{.CPUPerc}} / {{.PIDs}}", name).CombinedOutput()
	if err != nil {
		return now, fmt.Errorf("docker stats %s: %w\n%s", name, err, out)
	}
	parts := strings.Split(strings.TrimSpace(string(out)), " / ")
	used, inMiB := strings.CutSuffix(parts[0], "MiB")
	if !inMiB || len(parts) != 4 {
		return now, fmt.Errorf("%s has just started again, or takes far too much: %s", name, out)
	}
	var err1, err2, err3 error
	now.mib, err1 = strconv.ParseFloat(used, 64)
	now.processor, err2 = strconv.ParseFloat(strings.TrimSuffix(parts[2], "%"), 64)
	now.threads, err3 = strconv.ParseFloat(parts[3], 64)
	return now, errors.Join(err1, err2, err3)
}

// aHundredContainersAreFollowed opens as many live logs as there can be, of
// containers that write a lot, and looks at the memory it takes. Part of TestStack.
func aHundredContainersAreFollowed(t *testing.T, a *api) {
	const stack = "it-many-logs"
	// How many lines each container writes ten times a second, and how long they are:
	// change both to measure something else. They follow the size of the machine, or the
	// writers alone keep it busy and Docker takes seconds to answer anything. Ten
	// containers always write more than what a view shows (1,000 lines a second).
	const length = 200
	lines := min(max(12, 4*runtime.NumCPU()), 50)
	var compose strings.Builder
	compose.WriteString("services:\n")
	for i := range 10 {
		fmt.Fprintf(&compose, `  s%d:
    image: busybox:1.37.0
    init: true
    command: ["sh", "-c", "t=$$(head -c %d /dev/zero | tr '\\0' x); while :; do i=0; while [ $$i -lt %d ]; do i=$$((i+1)); echo $$t; done; usleep 100000; done"]
    logging: {driver: json-file, options: {max-size: 20m}}
    deploy: {replicas: 10}
`, i, length, lines)
	}
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": compose.String()})
	defer a.must("DELETE", "/api/stacks/"+stack, nil)
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	t.Logf("%d processors: each container writes %d lines a second", runtime.NumCPU(), 10*lines)
	waitFor(t, "a hundred containers", 5*time.Minute, func() error {
		if n := len(strings.Fields(docker(t, "ps", "-q", "--filter", "label=com.docker.compose.project="+stack))); n != 100 {
			return fmt.Errorf("%d run", n)
		}
		return nil
	})

	type seen struct {
		mu            sync.Mutex
		sent, skipped int
		unknown       int
		slowest       time.Duration
	}
	ask := func(ctx context.Context, path, position string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", localURL+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Cookie", auth.SessionCookie+"="+a.cookie)
		if position != "" {
			req.Header.Set("Last-Event-ID", position)
		}
		return http.DefaultClient.Do(req)
	}
	// watch reads a view, turn after turn, until ctx ends.
	watch := func(ctx context.Context, path string, got *seen) error {
		position := ""
		for ctx.Err() == nil {
			res, err := ask(ctx, path, position)
			if err != nil {
				if ctx.Err() != nil {
					err = nil // the view was left
				}
				return err
			}
			if res.StatusCode != http.StatusOK {
				res.Body.Close()
				return fmt.Errorf("%s from %q: HTTP %d", path, position, res.StatusCode)
			}
			in := bufio.NewScanner(res.Body)
			in.Buffer(nil, 32<<20)
			event, groups := "", 0
			for in.Scan() {
				name, value, _ := strings.Cut(in.Text(), ": ")
				switch {
				case name == "id":
					position = value
				case name == "event":
					event = value
				case name == "data" && event == "lines":
					var group []struct{ At time.Time }
					if err := json.Unmarshal([]byte(value), &group); err != nil {
						return err
					}
					got.mu.Lock()
					got.sent += len(group)
					if groups++; groups > 50 && len(group) > 0 { // the first ones were written before
						got.slowest = max(got.slowest, time.Since(group[len(group)-1].At))
					}
					got.mu.Unlock()
				case name == "data" && event == "skipped":
					var skipped struct{ Lines *int }
					if err := json.Unmarshal([]byte(value), &skipped); err != nil {
						return err
					}
					got.mu.Lock()
					if skipped.Lines == nil {
						got.unknown++
					} else {
						got.skipped += *skipped.Lines
					}
					got.mu.Unlock()
				}
			}
			res.Body.Close()
		}
		return nil
	}
	// The socket proxy may have 64 threads (pids_limit), and stops when it needs more.
	const threads = 64
	limits := map[string]float64{"marineris": 512, "marineris-socket-proxy": 64}
	for name := range limits {
		now, err := takenBy(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("before: %s takes %.0f MiB", name, now.mib)
	}

	refused := func(path, words string) {
		t.Helper()
		if status, _, raw := a.do("GET", path, nil); status != http.StatusTooManyRequests || !strings.Contains(string(raw), words) {
			t.Errorf("%s: HTTP %d %.200s, want 429 and %q", path, status, raw, words)
		}
	}
	// open keeps views open while during runs.
	open := func(what string, paths []string, during func()) {
		t.Helper()
		ctx, stop := context.WithCancel(context.Background())
		var got seen
		var all sync.WaitGroup
		failed := make(chan error, len(paths))
		for _, path := range paths {
			all.Go(func() {
				if err := watch(ctx, path, &got); err != nil {
					failed <- err
				}
			})
		}
		// The same log straight from Docker, at the same moment: a small machine that is
		// late to write what the containers say is not a view that falls behind.
		var ownDelay time.Duration
		own := exec.CommandContext(ctx, "docker", "logs", "--follow", "--timestamps", "--tail", "1", stack+"-s0-1")
		out, err := own.StdoutPipe()
		if err == nil {
			err = own.Start()
		}
		if err != nil {
			t.Fatal(err)
		}
		all.Go(func() {
			defer func() { _ = own.Wait() }() // stop kills it
			in := bufio.NewScanner(out)
			for in.Scan() {
				at, _, _ := strings.Cut(in.Text(), " ")
				if written, err := time.Parse(time.RFC3339Nano, at); err == nil {
					ownDelay = max(ownDelay, time.Since(written))
				}
			}
		})
		began, highest, busiest, most := time.Now(), map[string]float64{}, map[string]float64{}, map[string]float64{}
		for time.Since(began) < 75*time.Second { // more than a turn
			for name := range limits {
				now, err := takenBy(name)
				if err != nil {
					t.Fatal(err)
				}
				highest[name], busiest[name], most[name] = max(highest[name], now.mib), max(busiest[name], now.processor), max(most[name], now.threads)
			}
		}
		during()
		stop()
		all.Wait()
		close(failed)
		for err := range failed {
			t.Error(err)
		}
		t.Logf("%s: %d lines sent, %d skipped, %d holes of an unknown size, the newest %v after it was written at worst, and %v straight from Docker", what, got.sent, got.skipped, got.unknown, got.slowest, ownDelay)
		if got.sent == 0 || got.skipped == 0 || ownDelay == 0 || got.slowest > ownDelay+3*time.Second {
			t.Errorf("%s: nothing sent, nothing skipped or lines that come late", what)
		}
		for name, limit := range limits {
			t.Logf("%s: %s takes %.0f MiB of %.0f, %.0f %% of a processor and %.0f threads", what, name, highest[name], limit, busiest[name], most[name])
			if highest[name] > limit*3/4 {
				t.Errorf("%s: %s takes %.0f MiB", what, name, highest[name])
			}
			if name == "marineris-socket-proxy" && most[name] > threads*3/4 {
				t.Errorf("%s: %s has %.0f threads of %d", what, name, most[name], threads)
			}
		}
	}

	var services []string
	for i := range 10 {
		services = append(services, fmt.Sprintf("/api/stacks/%s/services/s%d/logs/live", stack, i))
	}
	whole := "/api/stacks/" + stack + "/logs/live"
	one := "/api/containers/marineris-valkey/logs/live"
	open("ten views of ten containers", services, func() { refused(one, "10 live logs") })
	open("one view of a hundred", []string{whole}, func() { refused(one, "100 containers") })

	for name := range limits {
		if out := docker(t, "inspect", "--format", "{{.State.OOMKilled}} {{.RestartCount}}", name); strings.TrimSpace(out) != "false 0" {
			t.Errorf("%s: killed or restarted: %s", name, out)
		}
	}
}
