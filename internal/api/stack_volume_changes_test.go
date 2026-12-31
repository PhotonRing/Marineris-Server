package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/updates"
)

// volumeChanges are those in the answer on the services of a stack.
func volumeChanges(t *testing.T, c *client, stack string) string {
	t.Helper()
	r := c.do("GET", "/api/stacks/"+stack+"/services", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("services: %d %s", r.Status, r.Raw)
	}
	got, err := json.Marshal(r.Body["volume_changes"])
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

const (
	twoVolumes = appCompose + "    volumes: ['data:/data', 'films:/films']\nvolumes:\n"
	smbShare   = "    driver_opts: {type: cifs, device: //nas/films, o: 'username=u,password=${PASSWORD}'}\n"
	bothChange = `[{"is":"","name":"data","wants":"SMB"},{"is":"SMB","name":"films","wants":""}]`
)

func TestAChangeToAVolumeThatIsNotAppliedIsSaid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.stacks.server = e.docker // the policy and the comparison ask the same Docker
	save := func(volumes, password string) {
		t.Helper()
		body := map[string]any{"name": "blog", "compose": twoVolumes + volumes, "env": "PASSWORD=" + password + "\n"}
		if r := admin.do("PUT", "/api/stacks/blog", body); r.Status != http.StatusOK {
			t.Fatalf("save: %d %s", r.Status, r.Raw)
		}
	}
	want := func(what, changes string) {
		t.Helper()
		if got := volumeChanges(t, admin, "blog"); got != changes {
			t.Fatalf("%s: %s, want %s", what, got, changes)
		}
	}
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": appCompose})
	const before = "  data: {}\n  films:\n" + smbShare
	save(before, "part1secret")
	want("no volume yet", "[]")

	e.docker.mu.Lock()
	e.docker.volumes = []docker.Volume{{Name: "blog_data", Driver: "local", Stack: "blog"}, {Name: "blog_films", Driver: "local", Stack: "blog",
		Options: map[string]string{"type": "cifs", "o": "password=part1secret,username=u", "device": "//nas/films"}}}
	e.docker.mu.Unlock()
	want("as in the file", "[]")

	save(before, "part2secret")
	want("another password", `[{"is":"SMB","name":"films","wants":"SMB"}]`)
	save("  data:\n"+smbShare+"  films: {}\n", "part2secret")
	want("both ways", bothChange)
	e.wantNowhere(admin, "part1secret", "part2secret")
	save(before, "part1secret")
	want("back as it was", "[]")

	save("  data:\n"+smbShare+"  films: {external: true, name: blog_films}\n", "part1secret")
	want("an external volume", `[{"is":"","name":"data","wants":"SMB"}]`)
	e.stacks.server = failingVolumes{}
	want("Docker does not answer", "[]")
}

type failingVolumes struct{ marinerisDocker }

func (failingVolumes) Volumes(context.Context) ([]docker.Volume, error) {
	return nil, errors.New("no answer")
}

// The difference is worked out at each reading: it is shown as long as it is there.
// None of these ever makes a share again.
func TestAChangeToAVolumeStaysShown(t *testing.T) {
	t.Parallel()
	e, admin := updateEnvOf(t, twoVolumes+"  data:\n"+smbShare+"  films: {}\n", 1, staysUp, staysUp)
	e.stacks.server = volumesDocker{volumes: []docker.Volume{{Name: "blog_data", Driver: "local", Stack: "blog"},
		{Name: "blog_films", Driver: "local", Stack: "blog", Options: map[string]string{"type": "cifs"}}}}
	name := "blog"
	for _, step := range []struct {
		what string
		do   func()
	}{
		{"updated", func() {
			if got := updateApp(t, e, admin); got != updates.Updated {
				t.Fatalf("update: %s", got)
			}
		}},
		{"returned", func() {
			if r := admin.do("POST", "/api/stacks/blog/services/app/return", nil); r.Status != http.StatusAccepted {
				t.Fatalf("return: %d %s", r.Status, r.Raw)
			}
			e.srv.Wait()
		}},
		{"renamed", func() {
			mustDo(t, admin, "POST", "/api/stacks/blog/rename", map[string]string{"name": "notes"})
			name = "notes"
		}},
	} {
		step.do()
		if got := volumeChanges(t, admin, name); got != bothChange {
			t.Errorf("%s: %s", step.what, got)
		}
	}
	for _, call := range e.stacks.calls {
		if strings.HasPrefix(call, "shares:") {
			t.Errorf("a share was made again: %v", e.stacks.calls)
		}
	}
}
