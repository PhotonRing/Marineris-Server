package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

func TestDeletingAStackTellsTheVolumesThatStay(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"?volumes=true":  `{"kept_volumes":[{"name":"films_data","stack":"movies"},{"name":"films_more","stack":"series","unread":true},{"name":"films_old","container":"by-hand"}],"ok":true}`,
		"?volumes=false": `{"kept_volumes":[],"ok":true}`,
	} {
		e := newEnv(t)
		admin, _ := e.completeSetup()
		e.stacks.kept = []stacks.KeptVolume{{Name: "films_data", Stack: "movies"}, {Name: "films_more", Stack: "series", Unread: true}, {Name: "films_old", Container: "by-hand"}}
		if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "films", Compose: testCompose}); err != nil {
			t.Fatal(err)
		}
		if r := admin.do("DELETE", "/api/stacks/films"+path, nil); r.Status != http.StatusOK || strings.TrimSpace(string(r.Raw)) != want {
			t.Errorf("%s: %d %s, want %s", path, r.Status, r.Raw, want)
		}
		if got, told := e.audited("stack.delete", "%[5]s"), path == "?volumes=true"; len(got) != 1 || strings.Contains(got[0], "films_data kept") != told {
			t.Errorf("%s: audit %q", path, got)
		}
	}
}

// The former name of a stack is free for another one, not its data; and the
// stack itself can take that name back.
func TestANewStackIsRefusedTheVolumeOfARenamedOne(t *testing.T) {
	t.Parallel()
	const compose = "services: {app: {image: x, volumes: ['data:/data']}}\nvolumes:\n  data: {}\n"
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.stacks.server = volumesDocker{volumes: []docker.Volume{{Name: "films_data", Driver: "local", Stack: "films"}}}
	must := func(method, path string, body any) resp {
		t.Helper()
		r := admin.do(method, path, body)
		if r.Status != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
		}
		return r
	}
	films := map[string]any{"name": "films", "compose": compose, "env": ""}
	must("POST", "/api/stacks", films)
	must("POST", "/api/stacks/films/deploy", nil)
	must("POST", "/api/stacks/films/rename", map[string]string{"name": "movies"})
	if r := must("POST", "/api/stacks", films); r.Body["policy"] != "refused" || !strings.Contains(string(r.Raw), `holds the data of the stack \"movies\"`) {
		t.Errorf("the new stack: %s", r.Raw)
	}
	e.stacks.calls = nil
	if r := admin.do("POST", "/api/stacks/films/deploy", nil); r.Status != http.StatusUnprocessableEntity || r.code() != "policy" {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	if slices.Contains(e.stacks.calls, "deploy:films") {
		t.Error("deployed")
	}
	must("POST", "/api/stacks/movies/deploy", nil)
	must("DELETE", "/api/stacks/films", nil)
	must("POST", "/api/stacks/movies/rename", map[string]string{"name": "films"})
	must("POST", "/api/stacks/films/deploy", nil)
}
