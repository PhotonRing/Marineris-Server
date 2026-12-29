//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// alertsReachAPhone runs ntfy as a stack behind a Public route and sends it the
// critical Alerts. It then stops Authelia and crashes a service: ntfy is told of
// both, then that they are over. Meanwhile the Heartbeat is called every minute.
func alertsReachAPhone(t *testing.T, a *api, secret string) {
	const (
		stack = "it-ringing"
		host  = "ringing." + zone
	)
	freshStepUp(t, a, secret)
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  ntfy:
    image: binwiederhier/ntfy:v2.40.0
    container_name: ` + stack + `-ntfy
    command: [serve]
    networks: [default, apps]
  app:
    image: busybox:1.37.0
    command: [sh, -c, "rm -f /tmp/crash; until [ -e /tmp/crash ]; do sleep 1; done; exit 3"]
    stop_grace_period: 1s
networks:
  apps:
    external: true
    name: marineris-apps
`})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	route := a.must("POST", "/api/routes", map[string]any{"name": stack, "host": host, "kind": "container",
		"target": map[string]any{"container": stack + "-ntfy", "port": 80}, "auth": "none", "enabled": true})["id"]
	waitFor(t, "ntfy behind its route", 3*time.Minute, func() error {
		if iss, err := servedIssuer(host); err != nil {
			return err
		} else if !strings.Contains(strings.ToLower(iss), "pebble") {
			return fmt.Errorf("issuer %q", iss)
		}
		if status, out, _ := edgeGet(t, "https://"+host+"/", nil); status != 200 {
			return fmt.Errorf("%d %s", status, out)
		}
		return nil
	})
	trustPebble(t)
	phone := a.must("POST", "/api/webhooks", map[string]any{"name": "Phone", "format": "ntfy", "address": "https://" + host + "/alerts"})["id"]
	a.must("PUT", "/api/alerts/settings", map[string]any{"critical_to": []string{fmt.Sprintf("webhook:%v", phone)}})

	outside := newOutsideService(t)
	if saved := a.must("PUT", "/api/alerts/heartbeat", map[string]any{"address": outside.URL + "/beat", "local": true}); saved["call"].(map[string]any)["ok"] != true {
		t.Fatalf("the first call of the Heartbeat: %v", saved["call"])
	}

	// phoneShows waits until ntfy has a message that says each of these.
	type message struct {
		Title, Message string
		Priority       int
	}
	phoneShows := func(what string, priority int, says ...string) {
		t.Helper()
		waitFor(t, what+" on the phone", 3*time.Minute, func() error {
			status, raw, _ := edgeGet(t, "https://"+host+"/alerts/json?poll=1", nil)
			if status != 200 {
				return fmt.Errorf("ntfy: %d %s", status, raw)
			}
			missing := slices.Clone(says)
			for dec := json.NewDecoder(strings.NewReader(raw)); dec.More(); {
				var m message
				if err := dec.Decode(&m); err != nil {
					return fmt.Errorf("%w: %s", err, raw)
				}
				if m.Priority == priority || m.Priority == 0 && priority == 3 { // 3 is left out
					missing = slices.DeleteFunc(missing, func(s string) bool { return strings.Contains(m.Message, s) })
				}
			}
			if len(missing) > 0 {
				return fmt.Errorf("no message of priority %d says %q: %s", priority, missing, raw)
			}
			t.Logf("ntfy shows %s", raw)
			return nil
		})
	}

	t.Cleanup(func() { docker(t, "start", "marineris-authelia") })
	docker(t, "stop", "marineris-authelia")
	docker(t, "exec", stack+"-app-1", "touch", "/tmp/crash")
	want := []string{
		"critical Authelia does not answer: nobody can sign in through the portal.",
		`critical The service "app" of "` + stack + `" stopped by itself, with exit code 3.`,
	}
	waitFor(t, "the two Alerts", time.Minute, func() error {
		if got := alertsAbout(t, a, ""); !slices.Equal(got, want) {
			return fmt.Errorf("the Alerts are %q", got)
		}
		return nil
	})
	phoneShows("both problems", 5, "Critical: Component down\nAuthelia\nSince ", "Critical: Service stopped\napp of "+stack+": exit code 3\nSince ")

	docker(t, "start", "marineris-authelia", stack+"-app-1")
	phoneShows("both ends", 3, "Resolved: Component down\nAuthelia\nFrom ", "Resolved: Service stopped\napp of "+stack+"\nFrom ")
	if got := alertsAbout(t, a, ""); len(got) > 0 {
		t.Errorf("still open: %q", got)
	}

	// The first call came with the address, at any time of the minute.
	waitFor(t, "three calls of the timer", 4*time.Minute, func() error {
		if calls := outside.made(); len(calls) < 4 {
			return fmt.Errorf("%d calls", len(calls))
		}
		return nil
	})
	calls := outside.made()
	t.Logf("the Heartbeat was called at %v", calls)
	for i, at := range calls[2:] {
		if gap := at.Sub(calls[i+1]); gap < 50*time.Second || gap > 70*time.Second {
			t.Errorf("two calls of the timer %s apart", gap)
		}
	}
	if shown := a.must("GET", "/api/alerts/heartbeat", nil); shown["last_success_at"] == nil || shown["last_failure"] != nil {
		t.Errorf("the Heartbeat shows %v", shown)
	}

	freshStepUp(t, a, secret)
	a.must("DELETE", "/api/alerts/heartbeat", nil)
	a.must("DELETE", fmt.Sprintf("/api/webhooks/%v", phone), nil)
	a.must("DELETE", fmt.Sprintf("/api/routes/%v", route), nil)
	a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
	waitFor(t, "the portal again", time.Minute, func() error {
		if status, out, _ := edgeGet(t, "https://auth."+zone+"/", nil); status != 200 {
			return fmt.Errorf("%d %s", status, out)
		}
		return nil
	})
}

// outsideService is called by the Heartbeat. It is on this machine's own address,
// which is on none of Docker's networks.
type outsideService struct {
	*httptest.Server
	mu    sync.Mutex
	calls []time.Time
}

func newOutsideService(t *testing.T) *outsideService {
	t.Helper()
	// Nothing is sent: this only asks which address leads outside.
	way, err := net.Dial("udp", "192.0.2.1:9")
	if err != nil {
		t.Fatal(err)
	}
	defer way.Close()
	listener, err := net.Listen("tcp", net.JoinHostPort(way.LocalAddr().(*net.UDPAddr).IP.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	s := &outsideService{}
	s.Server = &httptest.Server{Listener: listener, Config: &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/beat" {
			t.Errorf("the Heartbeat asked for %s %s", r.Method, r.URL.Path)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, time.Now())
	})}}
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func (s *outsideService) made() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}
