package api

import (
	"net/http"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
	"time"
)

// deployments is every request that deploys a stack or recreates its services.
var deployments = map[string]struct {
	method, path string
	body         any
}{
	"apply changes":      {"POST", "/deploy", nil},
	"update the stack":   {"POST", "/update", nil},
	"recreate a service": {"POST", "/services/app/recreate", nil},
	"update a service":   {"POST", "/services/app/update", nil},
	"edit and recreate":  {"PUT", "/services/app", map[string]any{"image": "y", "deploy": true}},
}

// queued sends a request about the stack "home" while another one has its turn,
// and returns once it waits. What it does not wait for is an error.
func queued(t *testing.T, e *env, send func() resp) <-chan resp {
	t.Helper()
	answer := make(chan resp, 1)
	go func() { answer <- send() }()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		e.srv.stackChanges.mu.Lock()
		n := e.srv.stackChanges.names["home"]
		waits := n != nil && n.users == 2
		e.srv.stackChanges.mu.Unlock()
		if waits {
			return answer
		}
		if len(answer) > 0 {
			t.Error("did not wait for its turn")
			return answer
		}
	}
	t.Error("neither waits nor answers")
	return answer
}

func TestADeploymentDecidesOnTheStackReadInItsTurn(t *testing.T) {
	t.Parallel()
	for name, d := range deployments {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, bob := acceptEnv(t)
			mustSaveStack(t, bob, namedCompose, "")
			end, err := e.srv.stackChanges.begin(t.Context(), "home")
			if err != nil {
				t.Fatal(err)
			}
			answer := queued(t, e, func() resp { return bob.do(d.method, "/api/stacks/home"+d.path, d.body) })
			// The change under way takes the service "app" out.
			read, err := e.store.GetStack(t.Context(), "home")
			if err != nil {
				t.Fatal(err)
			}
			next := *read
			next.Compose = "services: {other: {image: x, privileged: true}}\n"
			if _, err := e.store.UpdateStack(t.Context(), read, &next, nil, store.SafetyUnknown); err != nil {
				t.Error(err)
			}
			end()
			if r := <-answer; r.Status != http.StatusNotFound && r.code() != "waits_for_owner" {
				t.Errorf("%d %s", r.Status, r.Raw)
			}
			if got := e.stacks.calls; len(got) != 0 {
				t.Errorf("reached Docker: %v", got)
			}
		})
	}
}

func TestAChangeWaitsForTheDeploymentUnderWay(t *testing.T) {
	t.Parallel()
	for name, d := range deployments {
		if name == "update a service" || name == "update the stack" {
			continue // an Update takes its turn to start only, then goes on in the background
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, bob := acceptEnv(t)
			mustSaveStack(t, bob, namedCompose, "")
			var saved <-chan resp
			e.stacks.onCall = func(string) {
				e.stacks.onCall = nil
				saved = queued(t, e, func() resp { return owner.do("PUT", "/api/stacks/home", stackBody(namedCompose, "A=1")) })
			}
			if r := bob.do(d.method, "/api/stacks/home"+d.path, d.body); r.Status != http.StatusOK {
				t.Errorf("%d %s", r.Status, r.Raw)
			}
			if saved == nil {
				t.Fatal("nothing was deployed")
			}
			if r := <-saved; r.Status != http.StatusOK {
				t.Errorf("save: %d %s", r.Status, r.Raw)
			}
		})
	}
}
