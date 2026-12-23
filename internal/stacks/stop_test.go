package stacks

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

const stoppedCompose = `services:
  app: {image: x, scale: 2, volumes: ['/cache', 'data:/data']}
  db: {image: x, volumes: ['data:/from-image']}
volumes: {data: {name: s_data}}
`

func stop(t *testing.T, m *Manager, name string) {
	t.Helper()
	if err := m.Stop(t.Context(), name); err != nil {
		t.Fatal(err)
	}
}

// Volumes from the file (/cache) and from the image (/from-image).
func TestAStoppedStackFindsItsVolumesWithoutANameAgain(t *testing.T) {
	edited := strings.Replace(stoppedCompose, "image: x, scale", "image: x, environment: {A: b}, scale", 1)
	for name, c := range map[string]struct {
		between  func(t *testing.T, m *Manager) *Manager
		project  string
		deployed string
	}{
		"at once":       {func(_ *testing.T, m *Manager) *Manager { return m }, "s", stoppedCompose},
		"edited":        {func(_ *testing.T, m *Manager) *Manager { return m }, "s", edited},
		"stopped twice": {func(t *testing.T, m *Manager) *Manager { stop(t, m, "s"); return m }, "s", stoppedCompose},
		"Marineris restarted": {func(_ *testing.T, m *Manager) *Manager {
			return NewManager(m.root, m.dockerHost, nil, nil, m.docker, m.appsNetwork)
		}, "s", stoppedCompose},
		"renamed": {func(t *testing.T, m *Manager) *Manager {
			if err := m.Move(t.Context(), "s", "films"); err != nil {
				t.Fatal(err)
			}
			return m
		}, "films", stoppedCompose},
	} {
		t.Run(name, func(t *testing.T) {
			e, m := newTestEngine(t)
			before := deployed(t, e, m, stoppedCompose)
			if before["app-1 /cache"] == before["app-2 /cache"] || before["app-1 /from-image"] == before["app-2 /from-image"] {
				t.Fatalf("two containers with volumes of their own: %v", before)
			}
			volumes := e.unnamedLeft()
			stop(t, m, "s")
			m = c.between(t, m)
			if err := m.Deploy(t.Context(), c.project, []byte(c.deployed), nil, nil); err != nil {
				t.Fatal(err)
			}
			sameMounts(t, e, c.project, before)
			if n := e.unnamedLeft(); n != volumes {
				t.Errorf("%d volumes without a name, want %d", n, volumes)
			}
		})
	}
}

// Nothing but the volumes without a name is held.
func TestAStoppedStackHoldsOnlyVolumesWithoutAName(t *testing.T) {
	e, m := newTestEngine(t)
	before := deployed(t, e, m, "services: {app: {image: x, volumes: ['/cache', 'data:/data', './files:/files']}, db: {image: x, volumes: ['data:/from-image']}}\nvolumes: {data: {name: s_data}}\n")
	stop(t, m, "s")
	want := map[string]string{"app-1-volumes /cache": before["app-1 /cache"], "app-1-volumes /from-image": before["app-1 /from-image"]}
	if got, running := e.mounted("s"); !maps.Equal(got, want) || running {
		t.Errorf("held: %v (running: %v), want %v", got, running, want)
	}
}

func TestAStackWithoutVolumesWithoutANameLeavesNothing(t *testing.T) {
	e, m := newTestEngine(t)
	deployed(t, e, m, "services: {db: {image: x, volumes: ['data:/from-image']}}\nvolumes: {data: {name: s_data}}\n")
	made := e.made
	stop(t, m, "s")
	if len(e.containers) != 0 || e.made != made {
		t.Errorf("%d containers left, %d made", len(e.containers), e.made-made)
	}
}

// A Stop that fails, wherever it does, loses nothing and can be done again.
func TestAStopThatFailsLosesNoVolume(t *testing.T) {
	for name, refused := range map[string]func(method, path string) bool{
		"nothing can be created": func(_, path string) bool { return path == "containers/create" },
		"a container stays": func(method, path string) bool {
			return method == http.MethodDelete && path == "containers/000000000002"
		},
		"nothing can be removed": func(method, _ string) bool { return method == http.MethodDelete },
	} {
		for _, again := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, stopped again %v", name, again), func(t *testing.T) {
				e, m := newTestEngine(t)
				before := deployed(t, e, m, stoppedCompose)
				e.refuse(refused)
				if err := m.Stop(t.Context(), "s"); err == nil {
					t.Fatal("no error")
				}
				e.refuse(nil)
				if again {
					stop(t, m, "s")
				}
				if err := m.Deploy(t.Context(), "s", []byte(stoppedCompose), nil, nil); err != nil {
					t.Fatal(err)
				}
				sameMounts(t, e, "s", before)
			})
		}
	}
}

func TestDeletingAStoppedStack(t *testing.T) {
	const kept = "4444444444444444444444444444444444444444444444444444444444444444"
	compose := "services: {app: {image: x, volumes: ['/cache', 'mine:/mine']}}\nvolumes: {mine: {external: true, name: '" + kept + "'}}\n"
	for _, name := range []string{"s", "films"} {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, volumes %v", name, remove), func(t *testing.T) {
				e, m := newTestEngine(t)
				e.volumes[kept] = true
				deployed(t, e, m, compose)
				stop(t, m, "s")
				if name != "s" {
					if err := m.Move(t.Context(), "s", name); err != nil {
						t.Fatal(err)
					}
					if err := m.Remove("s"); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := m.Down(t.Context(), name, remove); err != nil {
					t.Fatal(err)
				}
				want := 3
				if remove {
					want = 1
				}
				if n := e.unnamedLeft(); n != want || !e.volumes[kept] || len(e.containers) != 0 {
					t.Errorf("%d volumes left, want %d with the one the file names: %v; %d containers", n, want, e.volumes, len(e.containers))
				}
			})
		}
	}
}

// serverVolumes is a server with more volumes.
type serverVolumes struct {
	Docker
	more []docker.Volume
}

func (d serverVolumes) Volumes(ctx context.Context) ([]docker.Volume, error) {
	vols, err := d.Docker.Volumes(ctx)
	return append(vols, d.more...), err
}

func TestARenameNamesOnlyTheVolumesOfTheStack(t *testing.T) {
	const file = "services: {app: {image: x, volumes: ['data:/data']}}\nvolumes:\n  data: {}\n"
	const without = "services: {app: {image: x}}\n"
	failedDeployment := func(t *testing.T, e *testEngine, m *Manager) {
		e.refuse(func(_, path string) bool { return path == "containers/create" })
		if err := m.Deploy(t.Context(), "films", []byte(file), nil, nil); err == nil {
			t.Fatal("no error")
		}
		e.refuse(nil)
	}
	for name, c := range map[string]struct {
		before   func(t *testing.T, e *testEngine, m *Manager)
		file     string // as saved since
		deployed bool
		pinned   []string
	}{
		"never deployed":                  {nil, file, false, nil},
		"stopped":                         {nil, file, true, []string{"films_data"}},
		"first deployment failed":         {failedDeployment, file, false, []string{"films_data"}},
		"a volume declared since":         {nil, file + "  new: {}\n", true, []string{"films_data"}},
		"the volume not declared anymore": {nil, without, true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e, m := newTestEngine(t)
			m.docker = serverVolumes{m.docker, []docker.Volume{{Name: "films_data", Driver: "local", Stack: "films"}}}
			if c.before != nil {
				c.before(t, e, m)
			}
			out, err := m.PinVolumes(t.Context(), "films", []byte(c.file), c.deployed)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.pinned) == 0 && string(out) != c.file {
				t.Errorf("the file changed:\n%s", out)
			}
			project, _, err := m.parse(t.Context(), "movies", out, nil)
			if err != nil || project == nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			var pinned []string
			for _, v := range project.Volumes {
				if strings.HasPrefix(v.Name, "films_") {
					pinned = append(pinned, v.Name)
				}
			}
			if !slices.Equal(pinned, c.pinned) {
				t.Errorf("names %v, want %v:\n%s", pinned, c.pinned, out)
			}
		})
	}
}
