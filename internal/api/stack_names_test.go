package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// projectDocker is a server where Marineris runs under another Compose
// project name, or whose Docker does not answer.
type projectDocker struct {
	marinerisDocker
	project string
	err     error
}

func (d projectDocker) List(context.Context) ([]docker.Container, error) {
	return []docker.Container{{ID: "f00d", Name: "marineris", Stack: d.project, System: true}}, d.err
}

const namedCompose = "services:\n  app:\n    image: x\n"

// stackChanges is every request that changes a stack or its containers,
// besides deleting it.
var stackChanges = []struct {
	method, path string
	body         any
}{
	{"PUT", "", map[string]any{"name": "x", "compose": namedCompose, "env": ""}},
	{"POST", "/rename", map[string]any{"name": "other"}},
	{"POST", "/accept", map[string]any{"version": "x", "settings": []any{}}},
	{"POST", "/deploy", nil},
	{"POST", "/down", nil},
	{"POST", "/start", nil},
	{"POST", "/restart", nil},
	{"POST", "/update", nil},
	{"PUT", "/services/app", map[string]any{"image": "y"}},
	{"PUT", "/services/app", map[string]any{"image": "y", "deploy": true}},
	{"POST", "/services/app/start", nil},
	{"POST", "/services/app/stop", nil},
	{"POST", "/services/app/restart", nil},
	{"POST", "/services/app/recreate", nil},
	{"POST", "/services/app/update", nil},
	{"PUT", "/icons/app", map[string]any{"name": "nginx"}},
	{"DELETE", "/icons/app", nil},
}

// namedStack stores a stack as an earlier version would have, with one
// container carrying its name in Docker.
func namedStack(t *testing.T, e *env, name string) {
	t.Helper()
	if err := e.store.CreateStack(t.Context(), &store.Stack{Name: name, Compose: namedCompose}); err != nil {
		t.Fatal(err)
	}
	e.docker.system = append(e.docker.system, docker.Container{ID: "5", Name: name + "-app-1", Stack: name, Service: "app", State: "exited", System: true})
}

// namesEnv is a server signed in as the Owner, whose setup has finished
// restarting Authelia, with the given Docker.
func namesEnv(t *testing.T, server projectDocker) (*env, *client) {
	t.Helper()
	e := newEnv(t)
	owner, _ := e.completeSetup()
	e.srv.Wait()
	e.docker.actions = nil
	e.stacks.server = server
	return e, owner
}

// reached lists what a test made Docker do, and the folders removed.
func reached(e *env) []string {
	// The setup may still be restarting Authelia.
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	return append(slices.Clone(e.stacks.calls), e.docker.actions...)
}

func TestNoStackTakesTheNameOfMarinerisProject(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{project: "homelab"})
	if r := owner.do("POST", "/api/stacks", map[string]any{"name": "media", "compose": namedCompose}); r.Status != http.StatusOK {
		t.Fatalf("another name: %d %s", r.Status, r.Raw)
	}
	for _, name := range []string{"marineris", "homelab"} {
		for path, body := range map[string]any{
			"/api/stacks":              map[string]any{"name": name, "compose": namedCompose},
			"/api/stacks/media/rename": map[string]any{"name": name},
		} {
			r := owner.do("POST", path, body)
			if r.Status != http.StatusBadRequest || !strings.Contains(string(r.Raw), "Compose project") || !strings.Contains(string(r.Raw), `"field":"name"`) {
				t.Errorf("%s %s: %d %s", path, name, r.Status, r.Raw)
			}
		}
		if _, err := e.store.GetStack(t.Context(), name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s is stored: %v", name, err)
		}
		r := owner.do("POST", "/api/stacks/check", map[string]any{"name": name, "compose": namedCompose})
		if r.Status != http.StatusOK || r.Body["policy"] != "refused" || len(r.Body["findings"].([]any)) != 1 || !strings.Contains(string(r.Raw), "Compose project") {
			t.Errorf("check of %s: %d %s", name, r.Status, r.Raw)
		}
		if want := `"setting":"name","value":"` + name + `"`; !strings.Contains(string(r.Raw), want) {
			t.Errorf("check of %s: no finding with %s in %s", name, want, r.Raw)
		}
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
}

func TestAStackNamedLikeMarinerisProjectIsOnlyOpenedAndDeleted(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"marineris", "homelab"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner := namesEnv(t, projectDocker{project: "homelab"})
			namedStack(t, e, name)

			// Nor are its logs read here: its containers may be Marineris's.
			for _, path := range []string{"/logs/live", "/services/app/logs/live"} {
				if r := owner.do("GET", "/api/stacks/"+name+path, nil); r.Status != http.StatusForbidden || r.Body["code"] != "protected" {
					t.Errorf("GET %s: %d %s", path, r.Status, r.Raw)
				}
			}
			for _, c := range stackChanges {
				r := owner.do(c.method, "/api/stacks/"+name+c.path, c.body)
				if r.Status != http.StatusForbidden || r.Body["code"] != "protected" || !strings.Contains(string(r.Raw), "Compose project") {
					t.Errorf("%s %s: %d %s", c.method, c.path, r.Status, r.Raw)
				}
			}
			if st, err := e.store.GetStack(t.Context(), name); err != nil || st.Compose != namedCompose {
				t.Fatalf("the stack changed: %v %v", st, err)
			}

			if r := owner.do("GET", "/api/stacks/"+name, nil); r.Status != http.StatusOK || r.Body["reserved"] != true {
				t.Errorf("open: %d %s", r.Status, r.Raw)
			}
			if r := owner.do("GET", "/api/stacks/"+name+"/services", nil); r.Status != http.StatusOK {
				t.Errorf("services: %d %s", r.Status, r.Raw)
			}
			if r := owner.do("GET", "/api/stacks", nil); r.Status != http.StatusOK || !strings.Contains(string(r.Raw), `"reserved":true`) {
				t.Errorf("list: %d %s", r.Status, r.Raw)
			}

			if r := owner.do("DELETE", "/api/stacks/"+name+"?volumes=true", nil); r.Status != http.StatusOK {
				t.Fatalf("delete: %d %s", r.Status, r.Raw)
			}
			if _, err := e.store.GetStack(t.Context(), name); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("still stored: %v", err)
			}
			if got := reached(e); !slices.Equal(got, []string{"remove:" + name}) {
				t.Errorf("only the folder is removed, got %v", got)
			}
		})
	}
}

// Without an answer from Docker the name of Marineris's project is unknown:
// nothing that could act on its containers goes through.
func TestStackActionsWaitForTheNameOfMarinerisProject(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{err: errors.New("connection refused")})
	namedStack(t, e, "media")
	namedStack(t, e, "marineris")

	if r := owner.do("GET", "/api/stacks/media/logs/live", nil); r.Status != http.StatusServiceUnavailable {
		t.Errorf("its logs: %d %s", r.Status, r.Raw)
	}
	for _, c := range stackChanges {
		if c.path == "" || strings.HasPrefix(c.path, "/icons/") {
			continue // changes no container
		}
		if r := owner.do(c.method, "/api/stacks/media"+c.path, c.body); r.Status < 400 {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.Status, r.Raw)
		}
	}
	if r := owner.do("DELETE", "/api/stacks/media", nil); r.Status != http.StatusServiceUnavailable {
		t.Errorf("delete: %d %s", r.Status, r.Raw)
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	// The stack can still be opened and its file saved.
	if r := owner.do("GET", "/api/stacks/media", nil); r.Status != http.StatusOK || r.Body["reserved"] != false {
		t.Errorf("open: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", "/api/stacks/media", map[string]any{"name": "media", "compose": namedCompose}); r.Status != http.StatusOK {
		t.Errorf("save: %d %s", r.Status, r.Raw)
	}
	// "marineris" is refused whatever Docker says, so it can be deleted.
	if r := owner.do("DELETE", "/api/stacks/marineris", nil); r.Status != http.StatusOK {
		t.Errorf("delete marineris: %d %s", r.Status, r.Raw)
	}
}
