package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const refusedCompose = "services:\n  app:\n    image: x\n    volumes_from: [other]\n"

// countedDocker counts what the policy asks Docker, which may not answer.
type countedDocker struct {
	marinerisDocker
	asked []string
	err   error
}

func (d *countedDocker) List(ctx context.Context) ([]docker.Container, error) {
	d.asked = append(d.asked, "containers")
	cs, _ := d.marinerisDocker.List(ctx)
	return cs, d.err
}

func (d *countedDocker) Networks(ctx context.Context) ([]docker.Network, error) {
	d.asked = append(d.asked, "networks")
	ns, _ := d.marinerisDocker.Networks(ctx)
	return ns, d.err
}

func (d *countedDocker) Volumes(ctx context.Context) ([]docker.Volume, error) {
	d.asked = append(d.asked, "volumes")
	vs, _ := d.marinerisDocker.Volumes(ctx)
	return vs, d.err
}

// storeStacks stores deployed stacks as an earlier version would have.
func storeStacks(t *testing.T, e *env, composes map[string]string) {
	t.Helper()
	for name, compose := range composes {
		if err := e.store.CreateStack(t.Context(), &store.Stack{Name: name, Compose: compose}); err != nil {
			t.Fatal(err)
		}
		if err := e.store.MarkStackDeployed(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
}

// marks returns what the list says of each stack; "" when it says nothing.
func marks(t *testing.T, c *client) map[string]string {
	t.Helper()
	r := c.do("GET", "/api/stacks", nil)
	if r.Status != 200 {
		t.Fatalf("list: %d %s", r.Status, r.Raw)
	}
	out := map[string]string{}
	for _, s := range r.array() {
		mark, _ := s["policy"].(string)
		out[s["name"].(string)] = mark
		if _, told := s["findings"]; told {
			t.Errorf("%s: the reasons are for its own page", s["name"])
		}
	}
	return out
}

func wantMarks(t *testing.T, c *client, want map[string]string) {
	t.Helper()
	if got := marks(t, c); !maps.Equal(got, want) {
		t.Errorf("marks: %v, want %v", got, want)
	}
}

func TestTheListMarksStacksToAcceptOrRefused(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	e.docker.system = marinerisContainers()
	storeStacks(t, e, map[string]string{
		"plain":   namedCompose,
		"refused": refusedCompose,
		// Refused only because of what Docker says is Marineris's.
		"joins":     namedCompose + "networks:\n  default:\n    external: true\n    name: marineris_ui\n",
		"invalid":   "services: [",
		"marineris": namedCompose,
	})
	want := map[string]string{"home": "waiting", "plain": "clear", "refused": "refused", "joins": "refused", "invalid": "refused", "marineris": "refused"}
	wantMarks(t, bob, want)
	for name, policy := range want {
		if got := policyOf(t, bob, name); got != policy {
			t.Errorf("the page of %s says %s, the list %s", name, got, policy)
		}
	}
	mustAccept(t, owner, "home")
	want["home"] = "accepted"
	wantMarks(t, bob, want)
}

func marinerisContainers() []docker.Container {
	cs, _ := marinerisDocker{}.List(context.Background())
	return cs
}

func TestTheListAsksDockerOnce(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{})
	server := &countedDocker{}
	e.stacks.server = server
	composes := map[string]string{}
	for i := range 60 {
		composes[fmt.Sprintf("stack-%d", i)] = usbCompose
	}
	storeStacks(t, e, composes)
	e.docker.listed.Store(0)
	start := time.Now()
	if got := marks(t, owner); len(got) != 60 || got["stack-59"] != "waiting" {
		t.Errorf("marks: %v", got)
	}
	t.Logf("60 stacks listed in %s", time.Since(start))
	if n := e.docker.listed.Load(); n != 1 {
		t.Errorf("containers listed %d times", n)
	}
	if want := []string{"networks", "volumes"}; !slices.Equal(server.asked, want) {
		t.Errorf("the policy asked Docker for %v, want %v", server.asked, want)
	}
}

func TestTheListLoadsWithoutMarksWhenDockerDoesNotAnswer(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{})
	storeStacks(t, e, map[string]string{"plain": namedCompose, "refused": refusedCompose})
	none := map[string]string{"plain": "", "refused": ""}

	server := &countedDocker{err: errors.New("connection refused")}
	e.stacks.server = server
	wantMarks(t, owner, none) // containers only

	e.docker.listErr = server.err
	wantMarks(t, owner, none)
}

func TestAStackThatCannotBeReadDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{})
	storeStacks(t, e, map[string]string{"plain": namedCompose, "refused": refusedCompose})
	for name, st := range map[string]store.Stack{
		"env":         {Env: "not sealed"},
		"acceptances": {Acceptances: "not sealed"},
	} {
		st.Name, st.Compose = name, namedCompose
		if err := e.store.CreateStack(t.Context(), &st); err != nil {
			t.Fatal(err)
		}
		if st.Acceptances != "" {
			read, err := e.store.GetStack(t.Context(), name)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.store.AcceptStack(t.Context(), read, st.Acceptances); err != nil {
				t.Fatal(err)
			}
		}
	}
	wantMarks(t, owner, map[string]string{"plain": "clear", "refused": "refused", "env": "", "acceptances": ""})
}

func TestARefusedStackIsKeptRunningEditedAndDeleted(t *testing.T) {
	t.Parallel()
	e, owner := namesEnv(t, projectDocker{})
	e.stacks.server = marinerisDocker{}
	storeStacks(t, e, map[string]string{"old": refusedCompose})
	e.docker.system = []docker.Container{{ID: "5", Name: "old-app-1", Stack: "old", Service: "app", State: "exited"}}

	for _, path := range []string{"/deploy", "/update", "/services/app/recreate", "/services/app/update"} {
		if r := owner.do("POST", "/api/stacks/old"+path, nil); r.Status != 422 || r.code() != "policy" {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	for _, path := range []string{"/start", "/restart", "/services/app/start", "/services/app/restart", "/services/app/stop", "/down"} {
		if r := owner.do("POST", "/api/stacks/old"+path, nil); r.Status != 200 {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	want := []string{"stop stack:old", "start:old-app-1", "restart:old-app-1", "start:old-app-1", "restart:old-app-1", "stop:old-app-1"}
	if got := reached(e); !slices.Equal(got, want) {
		t.Errorf("Docker did %v, want %v", got, want)
	}
	for _, compose := range []string{refusedCompose + "    restart: always\n", namedCompose} {
		if r := owner.do("PUT", "/api/stacks/old", map[string]any{"name": "old", "compose": compose}); r.Status != 200 {
			t.Errorf("edit: %d %s", r.Status, r.Raw)
		}
	}
	if r := owner.do("POST", "/api/stacks/old/deploy", nil); r.Status != 200 {
		t.Errorf("deploy once corrected: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", "/api/stacks/old", map[string]any{"name": "old", "compose": refusedCompose}); r.Status != 200 {
		t.Errorf("edit: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("DELETE", "/api/stacks/old", nil); r.Status != 200 {
		t.Errorf("delete: %d %s", r.Status, r.Raw)
	}
}
