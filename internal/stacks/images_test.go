package stacks

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// appAndDatabase is a Docker engine that runs the stack "s": its service "app"
// and the database it depends on. It records what Compose changes.
type appAndDatabase struct {
	mu      sync.Mutex
	changes []string
	created []string // the bodies
	state   string   // of the containers, running when empty
}

// volumeOf is the volume without a name of each service, named as Docker does.
var volumeOf = map[string]string{"app": strings.Repeat("a1", 32), "db": strings.Repeat("d2", 32)}

func (e *appAndDatabase) container(id, service string) map[string]any {
	return map[string]any{
		"Id": id, "Names": []string{"/s-" + service + "-1"}, "Image": service + ":1", "ImageID": "sha256:old", "State": cmp.Or(e.state, "running"),
		"Labels": map[string]string{
			"com.docker.compose.project": "s", "com.docker.compose.service": service, "com.docker.compose.container-number": "1",
			"com.docker.compose.oneoff": "False",
			// Neither was made from the file given: Compose would recreate both.
			"com.docker.compose.config-hash": "another",
		},
		"Mounts": []map[string]string{{"Type": "volume", "Name": volumeOf[service], "Destination": "/data", "Driver": "local"}},
	}
}

func (e *appAndDatabase) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	_, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if !strings.HasPrefix(r.URL.Path, "/v1.") {
		path = strings.TrimPrefix(r.URL.Path, "/")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		change := r.Method + " " + path
		if path == "images/create" {
			change += " " + r.URL.Query().Get("fromImage")
		}
		e.changes = append(e.changes, change)
	}
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Content-Type", "application/json")
	answer := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case path == "containers/json":
		answer(http.StatusOK, []any{e.container("aaaaaaaaaaaaaaaa", "app"), e.container("dddddddddddddddd", "db")})
	case path == "containers/create":
		e.created = append(e.created, string(body))
		answer(http.StatusCreated, map[string]any{"Id": "bbbbbbbbbbbbbbbb"})
	case strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json"):
		c := e.container(strings.Split(path, "/")[1], "app")
		answer(http.StatusOK, map[string]any{"Id": c["Id"], "Name": "/s-app-1", "State": map[string]any{"Status": "running", "Running": true},
			"Config": map[string]any{"Labels": c["Labels"]}, "HostConfig": map[string]any{}, "Mounts": c["Mounts"], "NetworkSettings": map[string]any{}})
	case strings.HasPrefix(path, "containers/"):
		w.WriteHeader(http.StatusNoContent)
	case path == "images/create":
		answer(http.StatusOK, map[string]string{"status": "Downloaded"})
	case strings.HasPrefix(path, "images/"):
		answer(http.StatusOK, map[string]any{"Id": "sha256:new", "Os": "linux", "Architecture": "amd64", "Config": map[string]any{}})
	case path == "networks":
		answer(http.StatusOK, []any{map[string]any{"Id": "n", "Name": "s_default", "Labels": map[string]string{"com.docker.compose.project": "s", "com.docker.compose.network": "default"}}})
	case path == "volumes":
		answer(http.StatusOK, map[string]any{"Volumes": []any{}})
	default:
		answer(http.StatusOK, map[string]any{"Id": "n", "Name": "s_default", "ApiVersion": "1.51", "MinAPIVersion": "1.24", "OSType": "linux", "Os": "linux"})
	}
}

func startAppAndDatabase(t *testing.T) (*appAndDatabase, *Manager) {
	t.Helper()
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	e := &appAndDatabase{}
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return e, NewManager(filepath.Join(t.TempDir(), "stacks"), "tcp://"+strings.TrimPrefix(srv.URL, "http://"), nil, nil,
		installation(t, "marineris", "marineris-apps"), "marineris-apps")
}

func appWith(pullPolicy string) Definition {
	return Definition{Name: "s", Compose: []byte("services:\n  app: {image: 'app:1', volumes: [/data], depends_on: [db], pull_policy: " + pullPolicy + "}\n" +
		"  db: {image: 'db:1', volumes: [/data], pull_policy: " + pullPolicy + "}\n")}
}

var pullPolicies = []string{"always", "missing", "never", "daily", "every_1h"}

func TestReplacingAContainerDownloadsNothingAndLeavesTheOthers(t *testing.T) {
	for _, policy := range pullPolicies {
		e, m := startAppAndDatabase(t)
		if err := m.ReplaceContainers(context.Background(), appWith(policy), []string{"app"}); err != nil {
			t.Fatalf("%s: %v", policy, err)
		}
		if len(e.created) != 1 || !strings.Contains(e.created[0], `"app:1"`) {
			t.Fatalf("%s: %d containers created: %q", policy, len(e.created), e.changes)
		}
		if !strings.Contains(e.created[0], volumeOf["app"]) {
			t.Errorf("%s: the volume without a name is not kept", policy)
		}
		if !slices.Contains(e.changes, "DELETE containers/aaaaaaaaaaaaaaaa") {
			t.Errorf("%s: the former container is still there: %q", policy, e.changes)
		}
		for _, c := range e.changes {
			if strings.Contains(c, "images/") || strings.Contains(c, "dddddddddddddddd") {
				t.Errorf("%s: %s", policy, c)
			}
		}
	}
}

func TestAStoppedContainerIsReplacedWithoutAStart(t *testing.T) {
	starts := func(e *appAndDatabase) bool {
		return slices.ContainsFunc(e.changes, func(c string) bool { return strings.HasSuffix(c, "/start") })
	}
	e, m := startAppAndDatabase(t)
	e.state = "exited"
	if err := m.ReplaceStoppedContainers(context.Background(), appWith("always"), []string{"app"}); err != nil {
		t.Fatal(err)
	}
	if len(e.created) != 1 || !strings.Contains(e.created[0], `"app:1"`) || !strings.Contains(e.created[0], volumeOf["app"]) ||
		!slices.Contains(e.changes, "DELETE containers/aaaaaaaaaaaaaaaa") {
		t.Errorf("not replaced, or without its volume: %q %q", e.changes, e.created)
	}
	if starts(e) || slices.ContainsFunc(e.changes, func(c string) bool { return strings.Contains(c, "images/") || strings.Contains(c, "dddddddddddddddd") }) {
		t.Errorf("more than the container was replaced: %q", e.changes)
	}

	e, m = startAppAndDatabase(t)
	if err := m.ReplaceContainers(context.Background(), appWith("always"), []string{"app"}); err != nil || !starts(e) {
		t.Errorf("one that runs is started: %q %v", e.changes, err)
	}
}

func TestATaskIsAServiceAnotherOneWaitsForTheEndOf(t *testing.T) {
	_, m := startAppAndDatabase(t)
	var tasks []string
	for _, i := range m.Images(t.Context(), "s", []byte(`services:
  migrate: {image: a}
  db: {image: a, healthcheck: {test: [CMD, "true"]}}
  cache: {image: a}
  app:
    image: a
    depends_on:
      migrate: {condition: service_completed_successfully}
      db: {condition: service_healthy}
      cache: {condition: service_started}
`), nil) {
		if i.Task {
			tasks = append(tasks, i.Service)
		}
	}
	if !slices.Equal(tasks, []string{"migrate"}) {
		t.Errorf("tasks: %q", tasks)
	}
}

func TestDownloadingAnImageIgnoresThePullPolicyAndTheDependencies(t *testing.T) {
	for _, policy := range pullPolicies {
		e, m := startAppAndDatabase(t)
		if err := m.DownloadImages(context.Background(), appWith(policy), []string{"app"}); err != nil {
			t.Fatalf("%s: %v", policy, err)
		}
		if got := strings.Join(e.changes, ", "); got != "POST images/create docker.io/library/app" {
			t.Errorf("%s: %s", policy, got)
		}
	}
}

func TestWhatAServiceSharesAndNeeds(t *testing.T) {
	_, m := startAppAndDatabase(t)
	got := map[string]string{}
	for _, i := range m.Images(t.Context(), "s", []byte(`services:
  vpn: {image: a}
  named: {image: a, container_name: my-vpn}
  network: {image: a, network_mode: "service:vpn", depends_on: [named]}
  ipc: {image: a, ipc: "service:vpn", pid: "service:named"}
  by-container: {image: a, network_mode: "container:s-vpn-1", pid: "container:my-vpn"}
  elsewhere: {image: a, network_mode: "container:other-vpn-1", ipc: "container:s-vpn-x", pid: host}
  after: {image: a, depends_on: [vpn]}
`), nil) {
		got[i.Service] = strings.Join(i.Shares, " ") + "|" + strings.Join(i.Needs, " ")
	}
	for service, want := range map[string]string{
		"vpn": "|", "named": "|", "network": "vpn|named vpn", "ipc": "named vpn|named vpn",
		"by-container": "named vpn|named vpn", "elsewhere": "|", "after": "|vpn",
	} {
		if got[service] != want {
			t.Errorf("%s: %q, want %q", service, got[service], want)
		}
	}
}

func TestWhichServicesFollow(t *testing.T) {
	_, m := startAppAndDatabase(t)
	images := m.Images(t.Context(), "s", []byte(`services:
  a-pid: {image: a, pid: "service:network"}
  named: {image: a, network_mode: "container:s-vpn-1"}
  behind-named: {image: a, ipc: "service:named"}
  network: {image: a, network_mode: "service:vpn"}
  after: {image: a, depends_on: [vpn]}
  vpn: {image: a}
`), nil)
	for _, tc := range []struct{ replaced, followers, left string }{
		{"vpn", "a-pid behind-named named network vpn", "a-pid behind-named named network"},
		{"network", "a-pid network", "a-pid"},
		// Compose replaced them all, in an order that ignores the name.
		{"a-pid after behind-named named network vpn", "a-pid after behind-named named network vpn", "behind-named named"},
		{"named", "behind-named named", "behind-named"},
		{"after", "after", ""},
		{"", "", ""},
	} {
		followers, left := WithFollowers(images, strings.Fields(tc.replaced)), LeftBehind(images, strings.Fields(tc.replaced))
		slices.Sort(followers)
		slices.Sort(left)
		if got := strings.Join(followers, " "); got != tc.followers {
			t.Errorf("%s: followers %q, want %q", tc.replaced, got, tc.followers)
		}
		if got := strings.Join(left, " "); got != tc.left {
			t.Errorf("%s: left behind %q, want %q", tc.replaced, got, tc.left)
		}
	}
}

// Compose finds the container whose namespace a service shares, though that
// service is left out of the replacement.
func TestAServiceThatSharesANamespaceIsReplacedAlone(t *testing.T) {
	d := Definition{Name: "s", Compose: []byte("services:\n  app: {image: 'app:1', network_mode: 'service:db'}\n  db: {image: 'db:1'}\n")}
	for name, replace := range map[string]func(*Manager) error{
		"running": func(m *Manager) error { return m.ReplaceContainers(context.Background(), d, []string{"app"}) },
		"stopped": func(m *Manager) error { return m.ReplaceStoppedContainers(context.Background(), d, []string{"app"}) },
	} {
		e, m := startAppAndDatabase(t)
		if err := replace(m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(e.created) != 1 || !strings.Contains(e.created[0], `"NetworkMode":"container:dddddddddddddddd"`) {
			t.Errorf("%s: created %q", name, e.created)
		}
		if slices.ContainsFunc(e.changes, func(c string) bool { return strings.Contains(c, "dddddddddddddddd") }) {
			t.Errorf("%s: %q", name, e.changes)
		}
	}
}

// Compose downloads the image of a service whose pull_policy says so each time
// it is deployed: it would bring back an image that was left. The other services
// follow their file.
func TestAnImageThatWasLeftIsNotDownloadedAgain(t *testing.T) {
	file := func(policy string) []byte {
		return []byte("services:\n  app: {image: 'app:1', pull_policy: " + policy + "}\n  db: {image: 'db:1', pull_policy: always}\n" +
			"  same: {image: 'app:1', pull_policy: always}\n")
	}
	for name, deploy := range map[string]func(m *Manager, policy string) error{
		"apply changes": func(m *Manager, policy string) error {
			return m.Deploy(context.Background(), "s", file(policy), nil, nil)
		},
		"recreate": func(m *Manager, policy string) error {
			return m.Recreate(context.Background(), "s", file(policy), nil, nil, []string{"app", "db", "same"})
		},
	} {
		for _, policy := range []string{"always", "every_1h", "never"} {
			for _, left := range []bool{false, true} {
				e, m := startAppAndDatabase(t)
				m.SetImagesLeft(func(_ context.Context, stack string) (map[string]bool, error) {
					return map[string]bool{"app:1": left && stack == "s"}, nil
				})
				if err := deploy(m, policy); err != nil {
					t.Fatalf("%s, %s: %v", name, policy, err)
				}
				var downloads []string
				for _, c := range e.changes {
					if image, ok := strings.CutPrefix(c, "POST images/create "); ok && !slices.Contains(downloads, image) {
						downloads = append(downloads, image)
					}
				}
				slices.Sort(downloads)
				want := []string{"docker.io/library/app", "docker.io/library/db"}
				if left {
					want = want[1:]
				}
				if !slices.Equal(downloads, want) {
					t.Errorf("%s, %s, left %v: downloads %q, want %q", name, policy, left, downloads, want)
				}
			}
		}
	}
}
