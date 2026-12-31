package stacks

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/docker/compose/v5/pkg/api"

	"github.com/photonring/marineris-server/internal/docker"
)

// testServer is Marineris over a testEngine: the stacks it stores, and what the
// API does with them.
type testServer struct {
	t      *testing.T
	e      *testEngine
	m      *Manager
	stacks map[string]StoredStack
}

// engineDocker lists the volumes of a testEngine.
type engineDocker struct {
	Docker
	e *testEngine
}

func (d engineDocker) Volumes(context.Context) ([]docker.Volume, error) {
	d.e.mu.Lock()
	defer d.e.mu.Unlock()
	var out []docker.Volume
	for name, labels := range d.e.named {
		out = append(out, docker.Volume{Name: name, Driver: "local", Stack: labels[api.ProjectLabel], Options: d.e.options[name]})
	}
	return out, nil
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	e, m := newTestEngine(t)
	m.docker = engineDocker{m.docker, e}
	s := &testServer{t: t, e: e, m: m, stacks: map[string]StoredStack{}}
	m.SetStored(func(context.Context) ([]StoredStack, error) { return slices.Collect(maps.Values(s.stacks)), nil })
	return s
}

func (s *testServer) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *testServer) save(name, compose string) {
	st := s.stacks[name]
	st.Name, st.Compose = name, []byte(compose)
	s.stacks[name] = st
}

func (s *testServer) deploy(name string) {
	s.t.Helper()
	s.must(s.m.Deploy(s.t.Context(), name, s.stacks[name].Compose, nil, nil))
}

func (s *testServer) down(name string, removeVolumes bool) {
	s.t.Helper()
	_, err := s.m.Down(s.t.Context(), name, removeVolumes)
	s.must(err)
}

func (s *testServer) rename(from, to string) {
	s.t.Helper()
	st := s.stacks[from]
	var err error
	st.Compose, err = s.m.PinVolumes(s.t.Context(), from, st.Compose, true)
	s.must(err)
	st.FormerVolumes, err = s.m.FormerVolumes(s.t.Context(), st, true)
	s.must(err)
	s.must(s.m.Move(s.t.Context(), from, to))
	st.Name = to
	delete(s.stacks, from)
	s.stacks[to] = st
	s.must(s.m.Remove(from))
}

// left returns the names of the volumes with a name.
func (s *testServer) left() []string {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	return slices.Sorted(maps.Keys(s.e.named))
}

const filmsCompose = "services: {app: {image: x, volumes: ['data:/data', 'mine:/mine']}}\nvolumes:\n  data: {}\n  mine: {name: my-films}\n"

func TestDeletingARenamedStackRemovesItsNamedVolumes(t *testing.T) {
	for name, renamed := range map[string]func(s *testServer){
		"never": func(*testServer) {},
		"once":  func(s *testServer) { s.rename("films", "movies"); s.deploy("movies") },
		"twice": func(s *testServer) {
			s.rename("films", "cinema")
			s.deploy("cinema")
			s.rename("cinema", "movies")
			s.deploy("movies")
		},
		"and back": func(s *testServer) { s.rename("films", "movies"); s.rename("movies", "films"); s.deploy("films") },
		"back, then again": func(s *testServer) {
			s.rename("films", "movies")
			s.rename("movies", "films")
			s.rename("films", "movies")
		},
		"while stopped":        func(s *testServer) { stop(s.t, s.m, "films"); s.rename("films", "movies"); s.deploy("movies") },
		"deleted stopped":      func(s *testServer) { s.rename("films", "movies"); s.deploy("movies"); stop(s.t, s.m, "movies") },
		"never deployed again": func(s *testServer) { stop(s.t, s.m, "films"); s.rename("films", "movies") },
		"with a volume added since": func(s *testServer) {
			s.rename("films", "cinema")
			s.save("cinema", string(s.stacks["cinema"].Compose)+"  more: {}\n")
			s.deploy("cinema")
			s.rename("cinema", "movies")
		},
	} {
		for _, remove := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				s := newTestServer(t)
				s.save("films", filmsCompose)
				s.deploy("films")
				renamed(s)
				before := s.left()
				if len(before) < 2 {
					t.Fatalf("volumes: %v", before)
				}
				for stack := range s.stacks {
					s.down(stack, remove)
				}
				want := before
				if remove {
					want = nil
				}
				if got := s.left(); !slices.Equal(got, want) {
					t.Errorf("volumes removed %v: left %v, want %v", remove, got, want)
				}
			})
		}
	}
}

// Each case prepares the stack "movies", once called "films", whose volume
// films_data stays when it is deleted with its volumes.
func TestDeletingARenamedStackLeavesTheVolumesOfOthers(t *testing.T) {
	const file = "services: {app: {image: x, volumes: ['data:/data']}}\nvolumes:\n  data: {}\n"
	const named = "services: {app: {image: x, volumes: ['data:/data', 'own:/own']}}\nvolumes: {data: {name: films_data}, own: {}}\n"
	const external = "services: {app: {image: x, volumes: ['data:/data']}}\nvolumes: {data: {name: films_data, external: true}}\n"
	const without = "services: {app: {image: x, volumes: ['own:/data']}}\nvolumes: {own: {}}\n"
	renamed := func(s *testServer) {
		s.save("films", file)
		s.deploy("films")
		s.rename("films", "movies")
		s.deploy("movies")
	}
	for name, prepare := range map[string]func(s *testServer){
		"left by a deleted stack, named by hand": func(s *testServer) {
			s.save("films", file)
			s.deploy("films")
			s.down("films", false)
			delete(s.stacks, "films")
			s.save("movies", named)
			s.deploy("movies")
		},
		"the same, then renamed": func(s *testServer) {
			s.save("films", file)
			s.deploy("films")
			s.down("films", false)
			delete(s.stacks, "films")
			s.save("series", named)
			s.deploy("series")
			s.rename("series", "movies")
			s.deploy("movies")
		},
		"external from the start": func(s *testServer) {
			s.e.named["films_data"] = map[string]string{api.ProjectLabel: "films"}
			s.save("films", external)
			s.deploy("films")
			s.rename("films", "movies")
			s.deploy("movies")
		},
		"external until it was renamed": func(s *testServer) {
			s.e.named["films_data"] = map[string]string{api.ProjectLabel: "films"}
			s.save("films", external)
			s.deploy("films")
			s.rename("films", "movies")
			s.save("movies", named)
			s.deploy("movies")
		},
		"external since": func(s *testServer) {
			renamed(s)
			s.save("movies", external)
			s.deploy("movies")
		},
		"not declared anymore": func(s *testServer) {
			renamed(s)
			s.save("movies", without)
			s.deploy("movies")
		},
		"made by nobody Compose knows": func(s *testServer) {
			s.e.named["films_data"] = nil
			renamed(s)
		},
		"made again by hand": func(s *testServer) {
			renamed(s)
			s.e.named["films_data"] = nil
		},
		"a new stack took the former name": func(s *testServer) {
			renamed(s)
			s.save("films", file)
			s.deployShared("films")
			stop(s.t, s.m, "films")
		},
		"another stack is going to use it": func(s *testServer) { renamed(s); s.save("series", external) },
		"another stack used it in its last deployment": func(s *testServer) {
			renamed(s)
			s.save("series", external)
			s.deploy("series")
			stop(s.t, s.m, "series")
			s.save("series", without)
		},
		"the file of another stack cannot be read": func(s *testServer) { renamed(s); s.save("series", "services: [") },
		"the .env of another stack cannot be read": func(s *testServer) {
			renamed(s)
			s.stacks["series"] = StoredStack{Name: "series"}
		},
		"a stopped container uses it": func(s *testServer) {
			renamed(s)
			s.e.containers["feed"] = &engineContainer{name: "by-hand", mounts: map[string]map[string]any{"/d": {"Type": "volume", "Name": "films_data"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			prepare(s)
			s.down("movies", true)
			if got := s.left(); !slices.Contains(got, "films_data") {
				t.Errorf("left: %v", got)
			}
			if held, _ := s.e.mounted("movies"); len(held) != 0 {
				t.Errorf("containers left: %v", held)
			}
		})
	}
}

// As for a stack never renamed.
func TestAVolumeDockerRefusesToRemoveIsReported(t *testing.T) {
	for _, renamed := range []bool{false, true} {
		s := newTestServer(t)
		s.save("films", filmsCompose)
		s.deploy("films")
		name := "films"
		if renamed {
			name = "movies"
			s.rename("films", name)
			s.deploy(name)
		}
		s.e.refuse(func(method, path string) bool { return method == http.MethodDelete && path == "volumes/films_data" })
		if _, err := s.m.Down(t.Context(), name, true); err == nil || !strings.Contains(err.Error(), "the disk is full") {
			t.Errorf("renamed %v: %v", renamed, err)
		}
		s.e.refuse(nil)
		s.down(name, true)
		if got := s.left(); len(got) != 0 {
			t.Errorf("renamed %v, deleted again: left %v", renamed, got)
		}
	}
}

// Nothing is taken down before what goes with it is known.
func TestAStackIsNotDeletedWithoutKnowingTheOthers(t *testing.T) {
	s := newTestServer(t)
	s.save("films", filmsCompose)
	s.deploy("films")
	s.m.SetStored(func(context.Context) ([]StoredStack, error) { return nil, errors.New("disk") })
	if _, err := s.m.Down(t.Context(), "films", true); err == nil {
		t.Error("no error")
	}
	if held, running := s.e.mounted("films"); len(held) == 0 || !running {
		t.Errorf("the stack is down: %v", held)
	}
	s.down("films", false)
}
