//go:build integration

package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"
)

// logsAreLive reads logs through Caddy, Authelia and the socket proxy, as the page
// does: nothing on the way holds the lines back, and a second turn goes on from the
// first. Part of TestStack.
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
		At           time.Time
		Output, Text string
	}
	// turn gives the events of one turn to each, until it says that it has enough.
	turn := func(container, position string, each func(event, data string) (enough bool)) (last string) {
		t.Helper()
		res, err := ask("/api/containers/"+container+"/logs/live", position)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if kind := res.Header.Get("Content-Type"); res.StatusCode != http.StatusOK || kind != "text/event-stream" {
			t.Fatalf("%s: HTTP %d, %s", container, res.StatusCode, kind)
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
		t.Fatalf("%s: the answer stopped before its end: %v", container, in.Err())
		return ""
	}

	next, slowest := 1, time.Duration(0)
	began := time.Now()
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
	position := turn(writes, "", follow(func(event string) bool { return event == "end" }))
	if took := time.Since(began); took < 55*time.Second || took > 70*time.Second {
		t.Errorf("a turn of %v", took)
	}
	so := next
	turn(writes, position, follow(func(string) bool { return next > so+5 }))
	if slowest > 2*time.Second {
		t.Errorf("a line came %v after it was written", slowest)
	}
	t.Logf("%d lines, the slowest after %v", next-1, slowest)

	var got []string
	turn(ended, "", func(event, data string) bool { got = append(got, event+" "+data); return event == "marker" })
	all := strings.Join(got, "\n")
	for _, want := range []string{`"output":"stdout","text":"out"`, `"output":"stderr","text":"problem"`, `"what":"stopped"`, `"exit_code":3`} {
		if !strings.Contains(all, want) {
			t.Errorf("a container that stopped: no %s in %s", want, all)
		}
	}
	turn(silent, "", func(event, data string) bool {
		if event != "marker" || !strings.Contains(data, `"what":"unreadable"`) {
			t.Errorf("without a log: %s %s", event, data)
		}
		return true
	})
}
