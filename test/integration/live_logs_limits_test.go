//go:build integration

package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
)

// aHundredContainersAreFollowed opens as many live logs as there can be, of
// containers that write a lot, and looks at the memory it takes. Part of TestStack.
func aHundredContainersAreFollowed(t *testing.T, a *api) {
	const stack = "it-many-logs"
	// How many lines each container writes ten times a second, and how long they are:
	// change both to measure something else.
	const lines, length = 50, 200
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
	// takes is what a container takes: memory in MiB, percents of a processor, and
	// threads.
	takes := func(name string) (mib, processor, threads float64) {
		out := docker(t, "stats", "--no-stream", "--format", "{{.MemUsage}} / {{.CPUPerc}} / {{.PIDs}}", name)
		parts := strings.Split(strings.TrimSpace(out), " / ")
		used, inMiB := strings.CutSuffix(parts[0], "MiB")
		if !inMiB || len(parts) != 4 {
			t.Fatalf("%s has just started again, or takes far too much: %s", name, out)
		}
		mib, err1 := strconv.ParseFloat(used, 64)
		processor, err2 := strconv.ParseFloat(strings.TrimSuffix(parts[2], "%"), 64)
		threads, err3 := strconv.ParseFloat(parts[3], 64)
		if err := errors.Join(err1, err2, err3); err != nil {
			t.Fatal(err)
		}
		return mib, processor, threads
	}
	// The socket proxy may have 64 threads (pids_limit), and stops when it needs more.
	const threads = 64
	limits := map[string]float64{"marineris": 512, "marineris-socket-proxy": 64}
	for name := range limits {
		mib, _, _ := takes(name)
		t.Logf("before: %s takes %.0f MiB", name, mib)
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
		began, highest, busiest, most := time.Now(), map[string]float64{}, map[string]float64{}, map[string]float64{}
		for time.Since(began) < 75*time.Second { // more than a turn
			for name := range limits {
				mib, processor, threads := takes(name)
				highest[name], busiest[name], most[name] = max(highest[name], mib), max(busiest[name], processor), max(most[name], threads)
			}
		}
		during()
		stop()
		all.Wait()
		close(failed)
		for err := range failed {
			t.Error(err)
		}
		t.Logf("%s: %d lines sent, %d skipped, %d holes of an unknown size, the newest %v after it was written at worst", what, got.sent, got.skipped, got.unknown, got.slowest)
		if got.sent == 0 || got.skipped == 0 || got.slowest > 3*time.Second {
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
