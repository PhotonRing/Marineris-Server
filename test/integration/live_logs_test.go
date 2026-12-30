//go:build integration

package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"
	"time"
)

// logsAreLive reads logs through Caddy, Authelia and the socket proxy, as the page
// does: nothing on the way holds the lines back, and each turn goes on from the one
// before. Part of TestStack.
func logsAreLive(t *testing.T, a *api, secret string) {
	const host, writes, ended, silent = "home." + zone, "it-log-writes", "it-log-ended", "it-log-silent"
	remove := func() { docker(t, "rm", "-f", "-v", writes, ended, silent) }
	remove() // of a run that was killed
	t.Cleanup(remove)
	docker(t, "run", "-d", "--name", writes, "busybox:1.37.0", "sh", "-c", "i=0; while :; do i=$((i+1)); echo line $i; sleep 1; done")
	docker(t, "run", "-d", "--name", ended, "busybox:1.37.0", "sh", "-c", "echo out; sleep 1; echo problem >&2; exit 3")
	docker(t, "run", "-d", "--name", silent, "--log-driver", "none", "busybox:1.37.0", "sleep", "1000")

	freshStepUp(t, a, secret)
	changeSettings(t, a, map[string]any{"ui_host": host, "ui_protect_with_authelia": true})
	defer changeSettings(t, a, map[string]any{"ui_host": ""})
	c := edgeClient()
	c.Timeout = 2 * time.Minute // a turn lasts one
	c.Jar, _ = cookiejar.New(nil)
	ask := func(path, position string) (*http.Response, error) {
		req, err := http.NewRequest("GET", "https://"+host+path, nil)
		if err != nil {
			return nil, err
		}
		if position != "" {
			req.Header.Set("Last-Event-ID", position)
		}
		return c.Do(req)
	}
	signInAtPortal(t, c, secret, "https://"+host+"/containers", func() error {
		res, err := ask("/api/containers", "")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	})

	type line struct {
		At                    time.Time
		Service, Output, Text string
	}
	// turn gives the events of one turn to each, until it says that it has enough.
	turn := func(path, position string, each func(event, data string) (enough bool)) (last string) {
		t.Helper()
		res, err := ask(path, position)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if kind := res.Header.Get("Content-Type"); res.StatusCode != http.StatusOK || kind != "text/event-stream" {
			t.Fatalf("%s: HTTP %d, %s", path, res.StatusCode, kind)
		}
		in := bufio.NewScanner(res.Body)
		in.Buffer(nil, 32<<20)
		event := ""
		for in.Scan() {
			name, value, _ := strings.Cut(in.Text(), ": ")
			switch name {
			case "id":
				last = value
			case "event":
				event = value
			case "data":
				if each(event, value) {
					return last
				}
			}
		}
		t.Fatalf("%s: the answer stopped before its end: %v", path, in.Err())
		return ""
	}

	container := func(name string) string { return "/api/containers/" + name + "/logs/live" }

	next, slowest := 1, time.Duration(0)
	follow := func(until func(event string) bool) func(event, data string) bool {
		first := next == 1
		return func(event, data string) bool {
			if event == "lines" {
				var lines []line
				if err := json.Unmarshal([]byte(data), &lines); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				for _, one := range lines {
					if one.Text != fmt.Sprint("line ", next) {
						t.Fatalf("%q in place of line %d", one.Text, next)
					}
					next++
					if !first {
						slowest = max(slowest, time.Since(one.At))
					}
				}
				first = false // the first ones were written before
			}
			return until(event)
		}
	}
	position := ""
	for range 2 {
		began := time.Now()
		position = turn(container(writes), position, follow(func(event string) bool { return event == "end" }))
		if took := time.Since(began); took < 55*time.Second || took > 70*time.Second {
			t.Errorf("a turn of %v", took)
		}
	}
	so := next
	turn(container(writes), position, follow(func(string) bool { return next > so+5 }))
	if slowest > 2*time.Second {
		t.Errorf("a line came %v after it was written", slowest)
	}
	t.Logf("%d lines, the slowest after %v", next-1, slowest)

	var got []string
	turn(container(ended), "", func(event, data string) bool { got = append(got, event+" "+data); return event == "marker" })
	all := strings.Join(got, "\n")
	for _, want := range []string{`"output":"stdout","text":"out"`, `"output":"stderr","text":"problem"`, `"what":"stopped"`, `"exit_code":3`} {
		if !strings.Contains(all, want) {
			t.Errorf("a container that stopped: no %s in %s", want, all)
		}
	}
	turn(container(silent), "", func(event, data string) bool {
		if event != "marker" || !strings.Contains(data, `"what":"unreadable"`) {
			t.Errorf("without a log: %s %s", event, data)
		}
		return true
	})

	// A stack of two services that write in turn.
	const stack = "it-logs"
	writer := func(name string) string {
		return "  " + name + ":\n    image: busybox:1.37.0\n    command: [\"sh\", \"-c\", \"i=0; while [ $$i -lt 1500 ]; do i=$$((i+1)); echo " + name +
			" $$i; done; while :; do i=$$((i+1)); echo " + name + " $$i; sleep 1; done\"]\n"
	}
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n" + writer("app") + writer("db")})
	defer a.must("DELETE", "/api/stacks/"+stack, nil)
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	waitFor(t, "both services to have written their first lines", time.Minute, func() error {
		for _, name := range []string{"app", "db"} {
			n, out := 0, docker(t, "logs", "--tail", "1", stack+"-"+name+"-1")
			if _, err := fmt.Sscanf(out, name+" %d", &n); err != nil || n < 1500 {
				return fmt.Errorf("%s: %q", name, out)
			}
		}
		return nil
	})
	last := map[string]int{} // by service: the number of its last line
	var first []line
	// reads checks that the numbers of each service follow one another.
	reads := func(until func(event string) bool) func(event, data string) bool {
		return func(event, data string) bool {
			if event == "skipped" {
				t.Fatalf("lines are missing: %s", data)
			}
			if event == "lines" {
				var lines []line
				if err := json.Unmarshal([]byte(data), &lines); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				for i, one := range lines {
					var n int
					if _, err := fmt.Sscanf(one.Text, one.Service+" %d", &n); err != nil {
						t.Fatalf("%s wrote %q", one.Service, one.Text)
					}
					if was, seen := last[one.Service]; seen && n != was+1 {
						t.Fatalf("%s: line %d after line %d", one.Service, n, was)
					}
					last[one.Service] = n
					if i > 0 && one.At.Before(lines[i-1].At) {
						t.Fatalf("a group is not sorted: %v after %v", one.At, lines[i-1].At)
					}
				}
				first = append(first, lines...)
			}
			return until(event)
		}
	}
	whole := "/api/stacks/" + stack + "/logs/live"
	position = turn(whole, "", reads(func(string) bool { return len(first) >= 500 && len(last) == 2 }))
	was := maps.Clone(last)
	turn(whole, position, reads(func(string) bool { return last["app"] > was["app"]+3 && last["db"] > was["db"]+3 }))

	// "Load earlier lines": the same lines, and those before.
	top := first[0].At
	clear(last)
	first = nil
	turn(whole+"?lines=2000", "", reads(func(string) bool { return len(first) >= 2000 }))
	if !first[0].At.Before(top) || !slices.IsSortedFunc(first[:2000], func(a, b line) int { return a.At.Compare(b.At) }) {
		t.Errorf("2,000 lines from %v, 500 from %v", first[0].At, top)
	}

	clear(last)
	first = nil
	turn("/api/stacks/"+stack+"/services/db/logs/live", "", reads(func(string) bool { return len(first) >= 500 }))
	if last["db"] == 0 || len(last) != 1 {
		t.Errorf("one service: %v", last)
	}

	// The same view goes on when the service is redeployed, then restarted: the new
	// container counts from 1, and a restarted one goes on in its log.
	var seen []string
	numbers := 0 // of the lines since the last marker
	happens := func(event, data string) {
		switch event {
		case "marker":
			var m struct {
				What, Container string
				At              time.Time
				ExitCode        *int `json:"exit_code"`
			}
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			if m.Container != stack+"-db-1" || time.Since(m.At) > time.Minute {
				t.Errorf("a marker: %s", data)
			}
			if m.What == "stopped" && (m.ExitCode == nil || *m.ExitCode != 137) { // the shell ignores SIGTERM
				t.Errorf("the exit code: %s", data)
			}
			seen, numbers = append(seen, m.What), 0
		case "lines":
			var lines []line
			if err := json.Unmarshal([]byte(data), &lines); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			for _, one := range lines {
				if numbers++; len(seen) > 0 && one.Text != fmt.Sprint("db ", numbers) {
					t.Fatalf("after %q, line %d is %q", seen, numbers, one.Text)
				}
			}
		case "skipped":
			t.Fatalf("lines are missing after %q: %s", seen, data)
		}
	}
	service := "/api/stacks/" + stack + "/services/db"
	asked := ""
	do := func(action string) {
		if asked != action {
			asked = action
			a.must("POST", service+"/"+action, nil)
		}
	}
	position = ""
	for turns := 0; !slices.Equal(seen, []string{"stopped", "replaced", "stopped", "started"}) || numbers < 1500; turns++ {
		if turns == 3 {
			t.Fatalf("after three turns: %q, then %d lines", seen, numbers)
		}
		position = turn(service+"/logs/live", position, func(event, data string) bool {
			happens(event, data)
			switch {
			case len(seen) == 0 && numbers >= 500:
				do("recreate")
			case len(seen) == 2 && numbers >= 1500:
				do("restart")
			}
			return event == "end" || len(seen) >= 4 && numbers >= 1500
		})
	}
}
