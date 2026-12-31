package stacks

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// testEngine is a Docker engine that remembers its containers. As the real one,
// it gives a new volume to each path that asks for one without saying which.
type testEngine struct {
	mu         sync.Mutex
	made       int
	containers map[string]*engineContainer  // by ID
	volumes    map[string]bool              // those without a name
	named      map[string]map[string]string // labels of the others
	options    map[string]map[string]string // and their driver options
	// refuses fails a request with an error.
	refuses func(method, path string) bool
	// asked is when the last request came.
	asked time.Time
}

type engineContainer struct {
	name    string
	labels  map[string]string
	running bool
	ended   string // "exited" once it stopped, with failed when Docker could not start it
	failed  string
	mounts  map[string]map[string]any // by target
	asked   map[string]any            // Config.Volumes, with the image's
}

// The image of every container has a volume at /from-image.
var engineImage = map[string]any{"Id": "sha256:1", "Os": "linux", "Architecture": "amd64", "Config": map[string]any{"Volumes": map[string]any{"/from-image": struct{}{}}}}

func newTestEngine(t *testing.T) (*testEngine, *Manager) {
	t.Helper()
	e := &testEngine{containers: map[string]*engineContainer{}, volumes: map[string]bool{}, named: map[string]map[string]string{}, options: map[string]map[string]string{}}
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return e, NewManager(filepath.Join(t.TempDir(), "stacks"), "tcp://"+strings.TrimPrefix(srv.URL, "http://"), nil, nil, installation(t, "marineris", "marineris-apps"), "marineris-apps")
}

func (e *testEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = time.Now()
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Content-Type", "application/json")
	answer := func(status int, v any) {
		w.WriteHeader(status)
		if status != http.StatusNoContent {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	_, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if e.refuses != nil && e.refuses(r.Method, path) {
		answer(http.StatusInternalServerError, map[string]string{"message": "the disk is full"})
		return
	}
	part := strings.Split(path, "/")
	kind, id, action := part[0], "", ""
	if len(part) > 1 {
		id = part[1]
	}
	if len(part) > 2 {
		action = part[2]
	}
	missing := map[string]string{"message": "no such " + kind}
	switch {
	case path == "containers/create":
		e.create(w, r)
	case path == "containers/json":
		out := []any{}
		for _, id := range slices.Sorted(maps.Keys(e.containers)) {
			if c := e.containers[id]; c.matches(r.URL.Query().Get("filters")) {
				out = append(out, c.summary(id))
			}
		}
		answer(http.StatusOK, out)
	case kind == "containers":
		c := e.containers[id]
		switch {
		case c == nil:
			answer(http.StatusNotFound, missing)
		case r.Method == http.MethodDelete:
			delete(e.containers, id) // never its volumes: they were given by name
			answer(http.StatusNoContent, nil)
		case action == "json":
			answer(http.StatusOK, map[string]any{"Id": id, "Name": "/" + c.name, "Image": "sha256:1", "State": map[string]any{"Status": c.state(), "Running": c.running, "Error": c.failed},
				"Config": map[string]any{"Labels": c.labels, "Volumes": c.asked}, "Mounts": c.summary(id)["Mounts"], "NetworkSettings": map[string]any{"Networks": map[string]any{}}})
		case action == "rename":
			c.name = r.URL.Query().Get("name")
			answer(http.StatusNoContent, nil)
		default:
			c.running = action == "start"
			answer(http.StatusNoContent, nil)
		}
	case kind == "volumes" && r.Method == http.MethodDelete:
		for _, c := range e.containers {
			for _, m := range c.mounts {
				if m["Name"] == id {
					answer(http.StatusConflict, map[string]string{"message": "volume is in use"})
					return
				}
			}
		}
		delete(e.volumes, id)
		delete(e.named, id)
		delete(e.options, id)
		answer(http.StatusNoContent, nil)
	case path == "volumes/create":
		var asked struct {
			Name       string
			Labels     map[string]string
			DriverOpts map[string]string
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		if _, found := e.named[asked.Name]; !found {
			e.named[asked.Name], e.options[asked.Name] = asked.Labels, asked.DriverOpts
		}
		answer(http.StatusCreated, volumeAnswer(asked.Name, e.named[asked.Name]))
	case path == "volumes":
		out := []any{}
		for _, name := range slices.Sorted(maps.Keys(e.named)) {
			if hasLabels(e.named[name], r.URL.Query().Get("filters")) {
				out = append(out, volumeAnswer(name, e.named[name]))
			}
		}
		answer(http.StatusOK, map[string]any{"Volumes": out})
	case kind == "volumes":
		if labels, found := e.named[id]; found || e.volumes[id] {
			v := volumeAnswer(id, labels)
			v["Options"] = e.options[id]
			answer(http.StatusOK, v)
		} else {
			answer(http.StatusNotFound, missing)
		}
	case path == "networks":
		answer(http.StatusOK, []any{})
	case path == "networks/create":
		answer(http.StatusCreated, map[string]string{"Id": "n"})
	case kind == "networks":
		answer(http.StatusNotFound, missing)
	case kind == "images":
		answer(http.StatusOK, engineImage)
	default:
		answer(http.StatusOK, map[string]string{"ApiVersion": "1.51", "MinAPIVersion": "1.24", "OSType": "linux", "Os": "linux"})
	}
}

func (e *testEngine) create(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		Labels     map[string]string
		Volumes    map[string]any
		HostConfig struct {
			Binds  []string
			Mounts []struct{ Type, Source, Target string }
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&asked)
	e.made++
	c := &engineContainer{name: r.URL.Query().Get("name"), labels: asked.Labels, mounts: map[string]map[string]any{}, asked: map[string]any{"/from-image": struct{}{}}}
	add := func(kind, source, target string) {
		if kind == "volume" && source == "" {
			source = fmt.Sprintf("%064x", 1000*e.made+len(c.mounts))
			e.volumes[source] = true
		}
		c.mounts[target] = map[string]any{"Type": kind, "Name": source, "Source": source, "Destination": target, "RW": true}
	}
	for _, b := range asked.HostConfig.Binds {
		p := strings.Split(b, ":")
		kind := "volume"
		if strings.HasPrefix(p[0], "/") {
			kind = "bind"
		}
		add(kind, p[0], p[1])
	}
	for _, m := range asked.HostConfig.Mounts {
		add(m.Type, m.Source, m.Target)
	}
	for target := range asked.Volumes {
		c.asked[target] = struct{}{}
	}
	for target := range c.asked {
		if c.mounts[target] == nil {
			add("volume", "", target)
		}
	}
	id := fmt.Sprintf("%012d", e.made)
	e.containers[id] = c
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
}

func (c *engineContainer) state() string {
	if c.running {
		return "running"
	}
	return cmp.Or(c.ended, "created")
}

func (c *engineContainer) summary(id string) map[string]any {
	mounts := []any{}
	for _, target := range slices.Sorted(maps.Keys(c.mounts)) {
		mounts = append(mounts, c.mounts[target])
	}
	return map[string]any{"Id": id, "Names": []string{"/" + c.name}, "Image": "x", "ImageID": "sha256:1", "State": c.state(), "Labels": c.labels, "Mounts": mounts}
}

func volumeAnswer(name string, labels map[string]string) map[string]any {
	return map[string]any{"Name": name, "Driver": "local", "Labels": labels}
}

func (c *engineContainer) matches(filters string) bool { return hasLabels(c.labels, filters) }

func hasLabels(labels map[string]string, filters string) bool {
	var f struct {
		Label map[string]bool `json:"label"`
	}
	_ = json.Unmarshal([]byte(filters), &f)
	for l := range f.Label {
		k, v, valued := strings.Cut(l, "=")
		if got, found := labels[k]; !found || valued && got != v {
			return false
		}
	}
	return true
}

// mounted returns what the containers of a project mount: "source" by
// "container target", and whether all of them run.
func (e *testEngine) mounted(project string) (map[string]string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out, running := map[string]string{}, true
	for _, c := range e.containers {
		if c.labels["com.docker.compose.project"] != project {
			continue
		}
		running = running && c.running
		for target, m := range c.mounts {
			if m["Type"] != "tmpfs" {
				out[strings.TrimPrefix(c.name, project+"-")+" "+target] = m["Source"].(string)
			}
		}
	}
	return out, running
}

// refuse sets what the engine refuses; nil ends it. Compose gives up at the first
// refusal, with other requests on their way: they still get the former answer.
func (e *testEngine) refuse(f func(method, path string) bool) {
	for quiet := false; f == nil && !quiet; {
		time.Sleep(10 * time.Millisecond)
		e.mu.Lock()
		quiet = time.Since(e.asked) > 50*time.Millisecond
		e.mu.Unlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refuses = f
}

func (e *testEngine) unnamedLeft() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.volumes)
}

const movedCompose = `services:
  app: {image: x, scale: 2, volumes: ['/cache', 'data:/data']}
  db: {image: x, container_name: db, volumes: ['data:/from-image']}
volumes: {data: {name: s_data}}
`

// deployed deploys the stack "s" and returns what its containers mount.
func deployed(t *testing.T, e *testEngine, m *Manager, compose string) map[string]string {
	t.Helper()
	if err := m.Deploy(t.Context(), "s", []byte(compose), nil, nil); err != nil {
		t.Fatal(err)
	}
	before, running := e.mounted("s")
	if len(before) == 0 || !running {
		t.Fatalf("deployed: %v, running %v", before, running)
	}
	return before
}

func sameMounts(t *testing.T, e *testEngine, project string, want map[string]string) {
	t.Helper()
	if got, running := e.mounted(project); !maps.Equal(got, want) || !running {
		t.Errorf("%s mounts %v (running: %v), want %v", project, got, running, want)
	}
}

func TestARenamedStackKeepsItsVolumesWithoutAName(t *testing.T) {
	e, m := newTestEngine(t)
	before := deployed(t, e, m, movedCompose)
	if len(before) != 7 || before["app-1 /cache"] == before["app-2 /cache"] || before["app-1 /from-image"] == before["app-2 /from-image"] {
		t.Fatalf("two containers with volumes of their own, and db: %v", before)
	}
	volumes := e.unnamedLeft()
	if err := m.Move(t.Context(), "s", "films"); err != nil {
		t.Fatal(err)
	}
	if left, _ := e.mounted("s"); len(left) != 0 {
		t.Errorf("left under the former name: %v", left)
	}
	if err := m.Deploy(t.Context(), "films", []byte(movedCompose), nil, nil); err != nil {
		t.Fatal(err)
	}
	sameMounts(t, e, "films", before)
	if n := e.unnamedLeft(); n != volumes {
		t.Errorf("%d volumes without a name, want %d", n, volumes)
	}
}

func TestVolumesWithoutANameWaitForTheNextDeployment(t *testing.T) {
	// One container: Compose creates several at once, and one it gave up on can
	// still be on its way to the engine when the next deployment starts.
	const compose = "services: {app: {image: x, volumes: ['/cache', 'data:/data']}}\nvolumes: {data: {name: s_data}}\n"
	e, m := newTestEngine(t)
	before := deployed(t, e, m, compose)
	if err := m.Move(t.Context(), "s", "films"); err != nil {
		t.Fatal(err)
	}
	e.refuse(func(_, path string) bool { return path == "containers/create" })
	if err := m.Deploy(t.Context(), "films", []byte(compose), nil, nil); err == nil || !strings.Contains(err.Error(), "the disk is full") {
		t.Fatalf("deployment: %v", err)
	}
	e.refuse(nil)
	if err := m.Deploy(t.Context(), "films", []byte(compose), nil, nil); err != nil {
		t.Fatal(err)
	}
	sameMounts(t, e, "films", before)
}

// What the new file no longer mounts does not come back through a holder.
func TestARenameCarriesOnlyVolumesWithoutAName(t *testing.T) {
	e, m := newTestEngine(t)
	stackDir := m.Dir("s")
	before := deployed(t, e, m, "services: {app: {image: x, volumes: ['/cache', 'data:/data', './files:/files']}}\nvolumes: {data: {name: s_data}}\n")
	if before["app-1 /files"] != filepath.Join(stackDir, "files") || before["app-1 /data"] != "s_data" {
		t.Fatalf("deployed: %v", before)
	}
	if err := m.Move(t.Context(), "s", "films"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app-1-volumes /cache": before["app-1 /cache"], "app-1-volumes /from-image": before["app-1 /from-image"]}
	if got, running := e.mounted("films"); !maps.Equal(got, want) || running {
		t.Errorf("held: %v (running: %v), want %v", got, running, want)
	}
}

func TestAMoveThatFailsLeavesTheVolumesToTheStack(t *testing.T) {
	for name, refused := range map[string]func(method, path string) bool{
		"nothing can be created": func(_, path string) bool { return path == "containers/create" },
		"a container stays": func(method, path string) bool {
			return method == http.MethodDelete && path == "containers/000000000002"
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, m := newTestEngine(t)
			before := deployed(t, e, m, movedCompose)
			e.refuse(refused)
			if err := m.Move(t.Context(), "s", "films"); err == nil {
				t.Fatal("no error")
			}
			e.refuse(nil)
			if held, _ := e.mounted("films"); len(held) != 0 {
				t.Errorf("left under the new name: %v", held)
			}
			if err := m.Deploy(t.Context(), "s", []byte(movedCompose), nil, nil); err != nil {
				t.Fatal(err)
			}
			sameMounts(t, e, "s", before)
		})
	}
}

// Compose gives up at the first refusal, while Docker goes on with what it was
// asked: a container that seems to be there after the failure can go later.
func TestAContainerThatGoesAfterTheFailureLosesNoVolume(t *testing.T) {
	for name, takeDown := range map[string]func(t *testing.T, m *Manager) error{
		"move": func(t *testing.T, m *Manager) error { return m.Move(t.Context(), "s", "films") },
		"stop": func(t *testing.T, m *Manager) error { return m.Stop(t.Context(), "s") },
	} {
		for _, again := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, tried again %v", name, again), func(t *testing.T) {
				e, m := newTestEngine(t)
				before := deployed(t, e, m, movedCompose)
				e.refuse(func(method, path string) bool {
					_, id, _ := strings.Cut(path, "/")
					c := e.containers[id]
					return method == http.MethodDelete && c != nil && !strings.HasSuffix(c.name, "-volumes")
				})
				for range map[bool]int{false: 1, true: 2}[again] {
					if err := takeDown(t, m); err == nil {
						t.Fatal("no error")
					}
				}
				e.refuse(nil)
				e.mu.Lock()
				delete(e.containers, "000000000002")
				e.mu.Unlock()
				if err := m.Deploy(t.Context(), "s", []byte(movedCompose), nil, nil); err != nil {
					t.Fatal(err)
				}
				sameMounts(t, e, "s", before)
			})
		}
	}
}

func TestAMoveDoesNotMixWithAnotherProject(t *testing.T) {
	e, m := newTestEngine(t)
	before := deployed(t, e, m, movedCompose)
	if err := m.Deploy(t.Context(), "films", []byte("services: {app: {image: x}}\n"), nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Move(t.Context(), "s", "films"); err == nil || !strings.Contains(err.Error(), "already has containers") {
		t.Errorf("move: %v", err)
	}
	sameMounts(t, e, "s", before)
}

func TestDeletingVolumesRemovesThoseWithoutAName(t *testing.T) {
	const kept = "4444444444444444444444444444444444444444444444444444444444444444"
	compose := "services: {app: {image: x, volumes: ['/cache', 'mine:/mine']}}\nvolumes: {mine: {external: true, name: '" + kept + "'}}\n"
	for name, after := range map[string]func(t *testing.T, e *testEngine, m *Manager){
		"once renamed": func(t *testing.T, _ *testEngine, m *Manager) {
			if err := m.Deploy(t.Context(), "films", []byte(compose), nil, nil); err != nil {
				t.Fatal(err)
			}
		},
		"after a deployment that failed": func(t *testing.T, e *testEngine, m *Manager) {
			e.refuse(func(_, path string) bool { return path == "containers/create" })
			if err := m.Deploy(t.Context(), "films", []byte(compose), nil, nil); err == nil {
				t.Fatal("no error")
			}
			e.refuse(nil)
		},
	} {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, volumes %v", name, remove), func(t *testing.T) {
				e, m := newTestEngine(t)
				e.volumes[kept] = true
				deployed(t, e, m, compose)
				if err := m.Move(t.Context(), "s", "films"); err != nil {
					t.Fatal(err)
				}
				after(t, e, m)
				if _, err := m.Down(t.Context(), "films", remove); err != nil {
					t.Fatal(err)
				}
				want := 3
				if remove {
					want = 1
				}
				if n := e.unnamedLeft(); n != want || !e.volumes[kept] {
					t.Errorf("%d volumes left, want %d with the one the file names: %v", n, want, e.volumes)
				}
			})
		}
	}
}

// unreadableEnv makes the .env last deployed one that is there but cannot be
// read, whoever runs the test.
func unreadableEnv(t *testing.T, m *Manager, name string) {
	t.Helper()
	path := filepath.Join(m.Dir(name), ".env")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o750); err != nil {
		t.Fatal(err)
	}
}

// Without its .env, a file does not tell which volumes it names: all stay.
func TestVolumesWithoutANameStayWhenTheEnvCannotBeRead(t *testing.T) {
	const theirs = "4444444444444444444444444444444444444444444444444444444444444444"
	const compose = "services: {app: {image: x, volumes: ['/cache', 'mine:/mine']}}\nvolumes: {mine: {external: true, name: '${THEIRS:-other}'}}\n"
	env := []byte("THEIRS=" + theirs + "\n")
	for name, c := range map[string]struct {
		before func(t *testing.T, m *Manager) (stack string)
		left   int
	}{
		"read": {func(*testing.T, *Manager) string { return "s" }, 1},
		"unreadable when deleted": {func(t *testing.T, m *Manager) string {
			unreadableEnv(t, m, "s")
			return "s"
		}, 3},
		"unreadable when renamed": {func(t *testing.T, m *Manager) string {
			unreadableEnv(t, m, "s")
			if err := m.Move(t.Context(), "s", "films"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(m.Dir("films"), "compose.yaml")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the new name has a file without its .env: %v", err)
			}
			return "films"
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			e, m := newTestEngine(t)
			e.volumes[theirs] = true
			if err := m.Deploy(t.Context(), "s", []byte(compose), env, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Down(t.Context(), c.before(t, m), true); err != nil {
				t.Fatal(err)
			}
			if n := e.unnamedLeft(); n != c.left || !e.volumes[theirs] {
				t.Errorf("%d volumes left, want %d with the one the file names: %v", n, c.left, e.volumes)
			}
		})
	}
}
