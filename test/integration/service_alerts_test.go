//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// alertsAbout are the open Alerts that name a stack, each as "level message".
func alertsAbout(t *testing.T, a *api, stack string) []string {
	t.Helper()
	_, _, raw := a.do("GET", "/api/alerts", nil)
	var page struct {
		Alerts []struct{ Level, Message string }
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	var out []string
	for _, one := range page.Alerts {
		if strings.Contains(one.Message, stack) {
			out = append(out, one.Level+" "+one.Message)
		}
	}
	slices.Sort(out)
	return out
}

// servicesThatStopAreAlerts ends services in several ways: only the one that
// crashes is an Alert, also when the socket proxy has cut the stream of Docker's
// events meanwhile, and until it runs again. What ends while Marineris is stopped is
// one too, unless Marineris saw it stopped on request before.
func servicesThatStopAreAlerts(t *testing.T, a *api) {
	const stack = "it-alerts"
	t.Cleanup(func() { _, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	service := func(name, command string) string {
		return fmt.Sprintf("  %s:\n    image: busybox:1.37.0\n    command: [sh, -c, %q]\n    stop_grace_period: 1s\n", name, command)
	}
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n" +
		service("crashes", "rm -f /tmp/crash; until [ -e /tmp/crash ]; do sleep 1; done; exit 3") +
		service("stopped", "sleep 1000") +
		service("killed", "sleep 1000") +
		service("ui", "sleep 1000") +
		service("task", "sleep 5")})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	want := func(what, alert string) {
		t.Helper()
		waitFor(t, what, time.Minute, func() error {
			if got := strings.Join(alertsAbout(t, a, stack), "\n"); got != alert {
				return fmt.Errorf("the Alerts are %q", got)
			}
			return nil
		})
	}

	docker(t, "restart", "marineris-socket-proxy")
	docker(t, "stop", stack+"-stopped-1")
	docker(t, "kill", stack+"-killed-1")
	waitFor(t, "a stop from Marineris", time.Minute, func() error {
		if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/services/ui/stop", nil); code != 200 {
			return fmt.Errorf("HTTP %d: %s", code, raw)
		}
		return nil
	})
	docker(t, "exec", stack+"-crashes-1", "touch", "/tmp/crash")
	want("the Alert of the crash alone", `critical The service "crashes" of "`+stack+`" stopped by itself, with exit code 3.`)
	time.Sleep(15 * time.Second) // the others ended before it
	want("no other Alert", `critical The service "crashes" of "`+stack+`" stopped by itself, with exit code 3.`)

	docker(t, "start", stack+"-crashes-1")
	want("the end of the Alert", "")

	// Marineris starts again: what ended meanwhile was seen running before.
	docker(t, "exec", stack+"-crashes-1", "rm", "-f", "/tmp/crash")
	docker(t, "start", stack+"-stopped-1", stack+"-killed-1")
	time.Sleep(15 * time.Second) // a round sees them
	docker(t, "stop", stack+"-stopped-1")
	docker(t, "stop", "marineris")
	docker(t, "exec", stack+"-crashes-1", "touch", "/tmp/crash")
	time.Sleep(3 * time.Second)
	docker(t, "start", "marineris")
	waitFor(t, "Marineris to answer again", time.Minute, func() error {
		// Not a.do, which ends the test while the port is closed.
		res, err := (&http.Client{Timeout: 5 * time.Second}).Get(localURL + "/api/health")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	})
	lost := `critical The service "crashes" of "` + stack + `" no longer runs. It ended with exit code 3 while Marineris was not watching: nobody saw why.`
	want("the Alert of the crash that nobody saw", lost)
	time.Sleep(15 * time.Second) // the other ended before it
	want("still that one alone", lost)
	docker(t, "start", stack+"-crashes-1")
	want("the end of that Alert", "")
}

// servicesInTroubleAreAlerts runs services that restart in a loop, are unhealthy or
// exhaust their memory, as Docker does it.
//
// "loops" runs for 10 seconds: Docker then starts it again at once each time. For
// one that ends sooner it waits twice as long at each restart, and three ends soon
// no longer fit in the time these tests give a loop (25 seconds, for 10 minutes).
func servicesInTroubleAreAlerts(t *testing.T, a *api) {
	const stack = "it-troubles"
	t.Cleanup(func() { _, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  loops:
    image: busybox:1.37.0
    command: [sleep, "10"]
    restart: always
  sick:
    image: busybox:1.37.0
    command: [sleep, "1000"]
    stop_grace_period: 1s
    healthcheck: {test: [CMD, "false"], interval: 1s, retries: 1}
  hungry:
    image: busybox:1.37.0
    command: [sh, -c, "sleep 15; tail /dev/zero"]
    mem_limit: 12m
    memswap_limit: 12m
`})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	want := []string{
		"", // hungry
		`critical The service "loops" of "` + stack + `" restarts in a loop. It last ended with exit code 0.`,
		`warning The service "sick" of "` + stack + `" runs, but its health check fails.`,
	}
	waitFor(t, "the three Alerts", 90*time.Second, func() error {
		// About once in 40 times, Docker itself misses that the memory was exhausted.
		memory := ""
		if strings.TrimSpace(docker(t, "inspect", "--format", "{{.State.OOMKilled}}", stack+"-hungry-1")) == "true" {
			memory = ", out of memory"
		}
		want[0] = `critical The service "hungry" of "` + stack + `" stopped by itself, with exit code 137` + memory + "."
		if got := alertsAbout(t, a, stack); !slices.Equal(got, want) {
			return fmt.Errorf("the Alerts are %q", got)
		}
		return nil
	})
}
