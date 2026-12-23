package stacks

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/docker/compose/v5/pkg/api"
)

const (
	dataCompose = "services: {app: {image: x, volumes: ['data:/data']}}\nvolumes:\n  data: {}\n"
	ownCompose  = "services: {app: {image: x, volumes: ['own:/own']}}\nvolumes: {own: {}}\n"
	// byHand uses films_data, whose name it writes itself.
	byHand = "services: {app: {image: x, volumes: ['theirs:/data']}}\nvolumes: {theirs: {name: films_data}}\n"
	// borrowed uses films_data without calling it its own.
	borrowed = "services: {app: {image: x, volumes: ['theirs:/data']}}\nvolumes: {theirs: {name: films_data, external: true}}\n"
)

// renamedFilms makes the stack "movies", once called "films", with its data in
// films_data.
func renamedFilms(s *testServer) {
	s.t.Helper()
	s.save("films", dataCompose)
	s.deploy("films")
	s.rename("films", "movies")
	s.deploy("movies")
}

// deployShared deploys a stack as versions before 0.2.8 did: without a look at
// whose data it opens.
func (s *testServer) deployShared(name string) {
	s.t.Helper()
	stored := s.m.stored
	s.m.stored = nil
	s.deploy(name)
	s.m.stored = stored
}

// Each case prepares a stack "films" that is deleted with its volumes while
// films_data, which Docker files under that name, is another stack's too.
func TestDeletingAStackLeavesTheVolumesOfOthers(t *testing.T) {
	movies := KeptVolume{Name: "films_data", Stack: "movies"}
	series := KeptVolume{Name: "films_data", Stack: "series"}
	unread := KeptVolume{Name: "films_data", Stack: "series", Unread: true}
	old := func(s *testServer) { s.save("films", dataCompose); s.deploy("films") }
	for name, c := range map[string]struct {
		prepare func(s *testServer)
		want    KeptVolume
	}{
		"renamed, and stopped": {func(s *testServer) { renamedFilms(s); stop(s.t, s.m, "movies"); s.save("films", dataCompose) }, movies},
		"renamed, and running": {func(s *testServer) { renamedFilms(s); s.save("films", dataCompose) }, movies},
		"renamed, and both used it": {func(s *testServer) {
			renamedFilms(s)
			s.save("films", dataCompose)
			s.deployShared("films")
			stop(s.t, s.m, "movies")
		}, movies},
		"renamed, and its file dropped it": {func(s *testServer) {
			renamedFilms(s)
			s.save("movies", ownCompose)
			s.deploy("movies")
			s.save("films", dataCompose)
		}, movies},
		"renamed before the release that records it": {func(s *testServer) {
			renamedFilms(s)
			stop(s.t, s.m, "movies")
			st := s.stacks["movies"]
			st.FormerVolumes = nil
			s.stacks["movies"] = st
			s.save("films", dataCompose)
		}, movies},
		"written by hand, never deployed": {func(s *testServer) { old(s); s.save("series", byHand) }, series},
		"external":                        {func(s *testServer) { old(s); s.save("series", borrowed) }, series},
		"in the last deployed file, stopped": {func(s *testServer) {
			old(s)
			s.save("series", byHand)
			s.deploy("series")
			stop(s.t, s.m, "series")
			s.save("series", ownCompose)
		}, series},
		"used by a hook that does not declare it": {func(s *testServer) {
			old(s)
			s.save("series", "services: {app: {image: x, pre_start: [{command: [a], volumes: ['films_data:/d']}]}}\n")
		}, series},
		"in a file that cannot be read": {func(s *testServer) { old(s); s.save("series", "services: [") }, unread},
		"in a file whose .env cannot be read": {func(s *testServer) {
			old(s)
			s.stacks["series"] = StoredStack{Name: "series"}
		}, unread},
		"in a deployed file whose .env cannot be read": {func(s *testServer) {
			old(s)
			s.save("series", ownCompose)
			s.deploy("series")
			unreadableEnv(s.t, s.m, "series")
		}, unread},
		"a file cannot be read, another tells": {func(s *testServer) {
			old(s)
			s.save("a", "services: [")
			s.save("series", byHand)
			s.save("z", "services: [")
		}, series},
		"a stopped container of a stack holds it": {func(s *testServer) {
			old(s)
			s.save("series", ownCompose)
			s.e.containers["feed"] = &engineContainer{name: "series-app-1-volumes", labels: map[string]string{api.ProjectLabel: "series"},
				mounts: map[string]map[string]any{"/d": {"Type": "volume", "Name": "films_data"}}}
		}, series},
		"a container made by hand holds it": {func(s *testServer) {
			old(s)
			s.e.containers["feed"] = &engineContainer{name: "by-hand", mounts: map[string]map[string]any{"/d": {"Type": "volume", "Name": "films_data"}}}
		}, KeptVolume{Name: "films_data", Container: "by-hand"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			c.prepare(s)
			kept, err := s.m.Down(t.Context(), "films", true)
			s.must(err)
			if got := s.left(); !slices.Contains(got, "films_data") {
				t.Errorf("left: %v", got)
			}
			if !slices.Contains(kept, c.want) {
				t.Errorf("kept %+v, want %+v", kept, c.want)
			}
			if held, _ := s.e.mounted("films"); len(held) != 0 {
				t.Errorf("containers left: %v", held)
			}
		})
	}
}

// Those of the deleted stack alone go, next to one that stays.
func TestDeletingAStackStillRemovesItsOwnVolumes(t *testing.T) {
	s := newTestServer(t)
	s.save("films", dataCompose+"  more: {}\n")
	s.deploy("films")
	s.save("series", byHand)
	before := s.e.unnamedLeft()
	kept, err := s.m.Down(t.Context(), "films", true)
	s.must(err)
	if got := s.left(); !slices.Equal(got, []string{"films_data"}) {
		t.Errorf("left: %v", got)
	}
	if want := []KeptVolume{{Name: "films_data", Stack: "series"}}; !slices.Equal(kept, want) {
		t.Errorf("kept %+v, want %+v", kept, want)
	}
	if n := s.e.unnamedLeft(); before == 0 || n != 0 {
		t.Errorf("volumes without a name: %d, then %d", before, n)
	}
}

func TestNothingIsKeptOrToldWithoutDeletingVolumes(t *testing.T) {
	s := newTestServer(t)
	renamedFilms(s)
	s.save("films", dataCompose)
	kept, err := s.m.Down(t.Context(), "films", false)
	if err != nil || len(kept) != 0 {
		t.Errorf("kept %+v, %v", kept, err)
	}
}

// A new stack does not open the data of another one by the chance of its name.
func TestANewStackDoesNotOpenTheVolumeOfAnother(t *testing.T) {
	refused := func(t *testing.T, s *testServer, name string) {
		t.Helper()
		err := s.m.Deploy(t.Context(), name, s.stacks[name].Compose, nil, nil)
		var policy *PolicyError
		if !errors.As(err, &policy) || policy.State() != StateRefused || len(policy.Violations) != 1 ||
			policy.Violations[0].Setting != "volumes.data.name" || !strings.Contains(policy.Violations[0].Message, `"movies"`) {
			t.Fatalf("deployment: %v", err)
		}
		if held, _ := s.e.mounted(name); len(held) != 0 {
			t.Errorf("containers: %v", held)
		}
	}
	t.Run("renamed", func(t *testing.T) {
		s := newTestServer(t)
		renamedFilms(s)
		s.save("films", dataCompose)
		refused(t, s, "films")
		refused(t, s, "films") // being refused is not having used it
		stop(t, s.m, "movies")
		refused(t, s, "films")
		s.deploy("movies")
	})
	t.Run("renamed before the release that records it", func(t *testing.T) {
		s := newTestServer(t)
		renamedFilms(s)
		st := s.stacks["movies"]
		st.FormerVolumes = nil
		s.stacks["movies"] = st
		s.save("films", dataCompose)
		refused(t, s, "films")
	})
	t.Run("its file dropped it", func(t *testing.T) {
		s := newTestServer(t)
		renamedFilms(s)
		s.save("movies", ownCompose)
		s.deploy("movies")
		s.save("films", dataCompose)
		refused(t, s, "films")
	})
}

func TestVolumesSharedOnPurposeAreNotRefused(t *testing.T) {
	for name, prepare := range map[string]func(s *testServer){
		"external":      func(s *testServer) { renamedFilms(s); s.save("films", borrowed) },
		"named by hand": func(s *testServer) { renamedFilms(s); s.save("films", strings.ReplaceAll(byHand, "theirs", "other")) },
		"another name":  func(s *testServer) { renamedFilms(s); s.save("films", ownCompose) },
		"already used it": func(s *testServer) {
			renamedFilms(s)
			s.save("films", dataCompose)
			s.deployShared("films")
			stop(s.t, s.m, "films")
		},
		"another stack borrows it": func(s *testServer) {
			s.save("films", dataCompose)
			s.deploy("films")
			s.down("films", false)
			s.must(s.m.Remove("films"))
			s.save("series", borrowed)
		},
		"left by a deleted stack": func(s *testServer) {
			s.save("films", dataCompose)
			s.deploy("films")
			s.down("films", false)
			s.must(s.m.Remove("films"))
		},
		"the volume does not exist": func(s *testServer) { s.save("films", dataCompose); s.save("series", byHand) },
		"renamed back":              func(s *testServer) { renamedFilms(s); s.rename("movies", "films") },
		"another file cannot be read": func(s *testServer) {
			s.save("films", dataCompose)
			s.save("series", "services: [")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			prepare(s)
			s.deploy("films")
			s.deploy("films")
		})
	}
}

// The page of the stacks says it as the deployment does.
func TestTheSurveyTellsTheVolumeOfAnother(t *testing.T) {
	s := newTestServer(t)
	renamedFilms(s)
	cs, err := s.m.docker.List(t.Context())
	s.must(err)
	vs, err := s.m.Survey(t.Context(), cs).Check(context.Background(), "films", []byte(dataCompose), nil)
	if err != nil || len(vs) != 1 || vs[0].Level != Refused || vs[0].VolumeOf != "movies" {
		t.Errorf("%+v, %v", vs, err)
	}
}
