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

const usbEnv = "DEVICE=/dev/ttyACM0"

// lockedEnv is acceptEnv once the Owner accepted the stack "home", with dave, a
// Proxy & SSO Administrator.
func lockedEnv(t *testing.T) (e *env, owner, bob, dave *client) {
	t.Helper()
	e, owner, bob = acceptEnv(t)
	mustAccept(t, owner, "home")
	e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
	e.docker.system = append(e.docker.system, docker.Container{ID: "77", Name: "home-app-1", Stack: "home", Service: "app", State: "exited"})
	e.srv.Wait()
	e.docker.actions = nil
	return e, owner, bob, e.signedIn("dave")
}

func lockRefusal(r resp) bool {
	return r.Status == http.StatusForbidden && r.code() == "stack_locked" && strings.Contains(string(r.Raw), "only the Owner")
}

func TestOnlyTheOwnerChangesAnAcceptedStack(t *testing.T) {
	t.Parallel()
	e, owner, bob, dave := lockedEnv(t)
	image := strings.Replace(usbCompose, "x:1", "y:1", 1)
	changes := []struct {
		name, method, path string
		body               any
	}{
		{"compose file", "PUT", "", stackBody(image, usbEnv)},
		{"the same file", "PUT", "", stackBody(usbCompose, usbEnv)},
		{".env", "PUT", "", stackBody(usbCompose, usbEnv+"\nMODE=other")},
		{"a service", "PUT", "/services/app", map[string]any{"image": "y:1"}},
		{"a service, deployed", "PUT", "/services/app", map[string]any{"image": "y:1", "deploy": true}},
		{"rename", "POST", "/rename", map[string]any{"name": "house"}},
		{"delete", "DELETE", "", nil},
		{"delete with volumes", "DELETE", "?volumes=true", nil},
	}
	before, _ := e.store.GetStack(t.Context(), "home")
	for who, c := range map[string]*client{"bob": bob, "dave": dave} {
		for _, ch := range changes {
			if r := c.do(ch.method, "/api/stacks/home"+ch.path, ch.body); !lockRefusal(r) {
				t.Errorf("%s, %s: %d %s", who, ch.name, r.Status, r.Raw)
			}
		}
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	if after, err := e.store.GetStack(t.Context(), "home"); err != nil || after.Compose != before.Compose || after.Env != before.Env || after.Acceptances != before.Acceptances {
		t.Errorf("the stack changed: %+v %v", after, err)
	}
	if got := e.audited("stack_locked", "%[1]s %[3]s %[4]v"); len(got) != 2*len(changes) {
		t.Errorf("audit log: %q", got)
	}
	// The Owner does all of it; the first image keeps the acceptances.
	for _, ch := range changes[:6] {
		if r := owner.do(ch.method, "/api/stacks/home"+ch.path, ch.body); r.Status != http.StatusOK {
			t.Fatalf("Owner, %s: %d %s", ch.name, r.Status, r.Raw)
		}
	}
	if r := bob.do("DELETE", "/api/stacks/house", nil); !lockRefusal(r) {
		t.Errorf("delete once renamed: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("DELETE", "/api/stacks/house", nil); r.Status != http.StatusOK {
		t.Errorf("Owner, delete: %d %s", r.Status, r.Raw)
	}
}

func TestEveryAdministratorRunsAnAcceptedStack(t *testing.T) {
	t.Parallel()
	e, owner, bob, dave := lockedEnv(t)
	for who, c := range map[string]*client{"owner": owner, "bob": bob, "dave": dave} {
		for _, a := range []struct {
			method, path string
			body         any
		}{
			{"GET", "", nil},
			{"GET", "/services", nil},
			{"POST", "/deploy", nil},
			{"POST", "/start", nil},
			{"POST", "/restart", nil},
			{"POST", "/update", nil},
			{"POST", "/services/app/start", nil},
			{"POST", "/services/app/stop", nil},
			{"POST", "/services/app/restart", nil},
			{"POST", "/services/app/recreate", nil},
			{"POST", "/services/app/update", nil},
			{"PUT", "/icons/app", map[string]any{"data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}},
			{"DELETE", "/icons/app", nil},
			{"POST", "/down", nil},
		} {
			if r := c.do(a.method, "/api/stacks/home"+a.path, a.body); r.Status != http.StatusOK && r.Status != http.StatusAccepted {
				t.Errorf("%s, %s %s: %d %s", who, a.method, a.path, r.Status, r.Raw)
			}
			e.srv.Wait() // for the Update: a stack has one at a time
		}
	}
	if r := bob.do("GET", "/api/stacks/home", nil); r.Body["locked"] != true {
		t.Errorf("open: %s", r.Raw)
	}
	if r := bob.do("GET", "/api/stacks", nil); r.array()[0]["locked"] != true || r.array()[0]["policy"] != "accepted" {
		t.Errorf("list: %s", r.Raw)
	}
}

func TestAStackIsLockedFromItsFirstAcceptance(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	if r := bob.do("GET", "/api/stacks/home", nil); r.Body["locked"] != false {
		t.Errorf("waiting: %s", r.Raw)
	}
	mustSaveStack(t, bob, usbCompose, usbEnv+"\nMODE=other")
	mustAccept(t, owner, "home")
	// One accepted setting is enough: this one waits again, for the other.
	mustSaveStack(t, owner, usbCompose, "DEVICE=/dev/sda")
	if p := policyOf(t, bob, "home"); p != "waiting" {
		t.Fatalf("after another value: %s", p)
	}
	if r := bob.do("PUT", "/api/stacks/home", stackBody(namedCompose, "")); !lockRefusal(r) {
		t.Errorf("partly accepted: %d %s", r.Status, r.Raw)
	}
	// Without any, every Administrator changes it again.
	mustSaveStack(t, owner, namedCompose, "")
	if r := bob.do("DELETE", "/api/stacks/home", nil); r.Status != http.StatusOK {
		t.Errorf("nothing accepted: %d %s", r.Status, r.Raw)
	}
}

// A file that cannot be fully checked says nothing of what was accepted.
func TestASaveThatCannotBeCheckedKeepsTheAcceptances(t *testing.T) {
	t.Parallel()
	e, owner, bob, _ := lockedEnv(t)
	locked := func(what string) {
		t.Helper()
		if r := bob.do("PUT", "/api/stacks/home", stackBody(usbCompose, usbEnv)); !lockRefusal(r) {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	for what, compose := range map[string]string{
		"not YAML":            "services: [",
		"no service":          "volumes: {}\n",
		"not a Compose file":  "services: {app: {image: x, ports: {a: b}}}\n",
		"refused before load": usbCompose + "include: [other.yaml]\n",
	} {
		mustSaveStack(t, owner, compose, usbEnv)
		if p := policyOf(t, owner, "home"); p != "refused" {
			t.Errorf("%s: %s", what, p)
		}
		locked(what)
		mustSaveStack(t, owner, usbCompose, usbEnv)
		if p := policyOf(t, owner, "home"); p != "accepted" {
			t.Errorf("%s, then the first file: %s", what, p)
		}
	}
	answers := e.stacks.server
	e.stacks.server = projectDocker{err: errors.New("connection refused")}
	mustSaveStack(t, owner, namedCompose, "")
	e.stacks.server = answers
	locked("Docker silent")
	// The next save that can be checked drops what is gone.
	mustSaveStack(t, owner, namedCompose, "")
	if r := bob.do("PUT", "/api/stacks/home", stackBody(namedCompose, "")); r.Status != http.StatusOK {
		t.Errorf("checked: %d %s", r.Status, r.Raw)
	}
}

// hookedDocker calls onList once, when the server's containers are read.
type hookedDocker struct {
	marinerisDocker
	onList func()
}

func (d *hookedDocker) List(ctx context.Context) ([]docker.Container, error) {
	if f := d.onList; f != nil {
		d.onList = nil
		f()
	}
	return d.marinerisDocker.List(ctx)
}

// Each change starts while the Owner's acceptance is under way: the acceptance
// has read the stack and not yet written it. Whatever comes first, no one but
// the Owner changes the stack once it is accepted, and Docker is not reached.
func TestAnAcceptanceDuringAChangeLocksTheStack(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(c *client) resp{
		"save": func(c *client) resp { return c.do("PUT", "/api/stacks/home", stackBody(namedCompose, "")) },
		"service": func(c *client) resp {
			return c.do("PUT", "/api/stacks/home/services/app", map[string]any{"image": "y"})
		},
		"rename": func(c *client) resp { return c.do("POST", "/api/stacks/home/rename", map[string]any{"name": "house"}) },
		"delete": func(c *client) resp { return c.do("DELETE", "/api/stacks/home?volumes=true", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, bob := acceptEnv(t)
			body := shown(t, owner, "home")
			answer := make(chan resp, 1)
			e.stacks.server = &hookedDocker{onList: func() { go func() { answer <- change(bob) }() }}
			if r := owner.do("POST", "/api/stacks/home/accept", body); r.Status != http.StatusOK {
				t.Fatalf("accept: %d %s", r.Status, r.Raw)
			}
			if r := <-answer; !lockRefusal(r) {
				t.Errorf("%d %s", r.Status, r.Raw)
			}
			if st, err := e.store.GetStack(t.Context(), "home"); err != nil || st.Compose != usbCompose || st.Acceptances == "" {
				t.Errorf("stored: %+v %v", st, err)
			}
			if got := reached(e); slices.ContainsFunc(got, func(c string) bool { return strings.HasSuffix(c, ":home") }) {
				t.Errorf("reached Docker: %v", got)
			}
		})
	}
}

// The other way round: a deletion that has begun is not accepted meanwhile.
func TestADeletionUnderWayIsNotAccepted(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	body := shown(t, owner, "home")
	answer := make(chan resp, 1)
	e.stacks.server = &hookedDocker{onList: func() {
		go func() { answer <- owner.do("POST", "/api/stacks/home/accept", body) }()
	}}
	if r := bob.do("DELETE", "/api/stacks/home", nil); r.Status != http.StatusOK {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if r := <-answer; r.Status != http.StatusNotFound {
		t.Errorf("accept: %d %s", r.Status, r.Raw)
	}
}

const volumeCompose = usbCompose + "    volumes: ['data:/data']\nvolumes: {data: {}}\n"

// volumesDocker is a server with volumes.
type volumesDocker struct {
	marinerisDocker
	volumes []docker.Volume
}

func (d volumesDocker) Volumes(context.Context) ([]docker.Volume, error) { return d.volumes, nil }

// What a container runs is also in its volumes.
func TestTheVolumesOfAnAcceptedStackAreTheOwners(t *testing.T) {
	t.Parallel()
	e, owner, bob, _ := lockedEnv(t)
	mustSaveStack(t, owner, volumeCompose, usbEnv)
	other := map[string]any{"name": "other", "compose": "services: {a: {image: x, volumes: ['v:/v']}}\nvolumes: {v: {external: true, name: home_data}}\n", "env": ""}
	r := bob.do("POST", "/api/stacks", other)
	if r.Status != http.StatusOK || r.Body["policy"] != "waiting" || !strings.Contains(string(r.Raw), `"setting":"volumes.v.name","value":"home_data"`) {
		t.Fatalf("another stack with its volume: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("POST", "/api/stacks/other/deploy", nil); r.Status != 422 || r.code() != "waits_for_owner" {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	for _, c := range []*client{bob, owner} {
		if p := policyOf(t, c, "home"); p != "accepted" {
			t.Errorf("the stack itself: %s", p)
		}
	}
	if r := bob.do("DELETE", "/api/volumes/home_data", nil); !lockRefusal(r) {
		t.Errorf("delete the volume: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("DELETE", "/api/volumes/other_data", nil); r.Status != http.StatusOK {
		t.Errorf("delete another volume: %d %s", r.Status, r.Raw)
	}
	// Once accepted there too, the volume is still home's: neither waits.
	mustAccept(t, owner, "other")
	for _, name := range []string{"home", "other"} {
		if p := policyOf(t, bob, name); p != "accepted" {
			t.Errorf("%s, both accepted: %s", name, p)
		}
	}
	// It follows a rename, which does not wait for the volume of the former name.
	e.stacks.server = volumesDocker{volumes: []docker.Volume{{Name: "home_data", Driver: "local", Stack: "home"}}}
	if r := owner.do("POST", "/api/stacks/home/rename", map[string]any{"name": "house"}); r.Status != http.StatusOK {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	if p := policyOf(t, bob, "house"); p != "accepted" {
		t.Errorf("renamed: %s", p)
	}
	if r := bob.do("DELETE", "/api/volumes/home_data", nil); !lockRefusal(r) {
		t.Errorf("delete the volume of the renamed stack: %d %s", r.Status, r.Raw)
	}
	// Docker still files the volume under "home", a name that is free again.
	if r := bob.do("POST", "/api/stacks", stackBody(namedCompose, "")); r.Status != http.StatusOK || r.Body["policy"] != "clear" {
		t.Fatalf("a new stack under the former name: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("DELETE", "/api/stacks/home?volumes=true", nil); !lockRefusal(r) {
		t.Errorf("delete with volumes: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("DELETE", "/api/stacks/home", nil); r.Status != http.StatusOK {
		t.Errorf("delete without: %d %s", r.Status, r.Raw)
	}
}
