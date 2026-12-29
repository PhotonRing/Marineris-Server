//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// servicesThatStopAreAlerts ends services in several ways: only the one that
// crashes is an Alert, also when the socket proxy has cut the stream of Docker's
// events meanwhile, and until it runs again.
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
	alerts := func() string {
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
		return strings.Join(out, "\n")
	}
	want := func(what, alert string) {
		t.Helper()
		waitFor(t, what, time.Minute, func() error {
			if got := alerts(); got != alert {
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
}
