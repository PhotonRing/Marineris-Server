//go:build integration

package integration

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// unnamedVolumesAreKept writes a file in a volume without a name, and one in a
// named volume, then has the container replaced in every way: recreated, changed,
// renamed, stopped then deployed, renamed while stopped.
func unnamedVolumesAreKept(t *testing.T, a *api) {
	t.Helper()
	compose := func(greeting string) map[string]any {
		return map[string]any{"name": "it-volumes", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-volumes
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    environment: {GREETING: "` + greeting + `"}
    volumes: ["/cache", "named:/named"]
volumes:
  named: {}
`}
	}
	id := func() string {
		return strings.TrimSpace(docker(t, "inspect", "-f", "{{.Id}}", "it-volumes"))
	}
	a.must("POST", "/api/stacks", compose("first"))
	a.must("POST", "/api/stacks/it-volumes/deploy", nil)
	docker(t, "exec", "it-volumes", "sh", "-c", "echo kept > /cache/file; echo kept > /named/file")

	last := id()
	replaced := func(how string) {
		t.Helper()
		now := id()
		if now == last {
			t.Fatalf("%s: the container was not replaced; the test proves nothing", how)
		}
		last = now
		if got := docker(t, "exec", "it-volumes", "sh", "-c", "cat /cache/file /named/file || true"); strings.Join(strings.Fields(got), " ") != "kept kept" {
			t.Fatalf("%s: the files of the volumes without and with a name are %q", how, got)
		}
	}
	a.must("POST", "/api/stacks/it-volumes/services/app/recreate", nil)
	replaced("recreate")
	a.must("PUT", "/api/stacks/it-volumes", compose("second"))
	a.must("POST", "/api/stacks/it-volumes/deploy", nil)
	replaced("apply changes")
	// Stopped, it has no container as far as the UI knows.
	stop := func(stack string) {
		t.Helper()
		a.must("POST", "/api/stacks/"+stack+"/down", nil)
		if state := a.must("GET", "/api/stacks/"+stack+"/services", nil)["state"]; state != "not_deployed" {
			t.Fatalf("state of the stopped stack: %v", state)
		}
		if code, _, raw := a.do("GET", "/api/containers", nil); code != 200 || strings.Contains(string(raw), stack) {
			t.Fatalf("containers once stopped: HTTP %d: %s", code, raw)
		}
	}
	stop("it-volumes")
	a.must("POST", "/api/stacks/it-volumes/deploy", nil)
	replaced("stop, then deploy")
	// Renamed while stopped first: a rename writes the name of the named volume.
	stop("it-volumes")
	stop("it-volumes")
	a.must("POST", "/api/stacks/it-volumes/rename", map[string]any{"name": "it-volumes-renamed"})
	a.must("POST", "/api/stacks/it-volumes-renamed/deploy", nil)
	replaced("stop twice, rename, then deploy")
	a.must("POST", "/api/stacks/it-volumes-renamed/rename", map[string]any{"name": "it-volumes"})
	replaced("rename while it runs")

	volume := strings.TrimSpace(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/cache"}}{{.Name}}{{end}}{{end}}`, "it-volumes"))
	if volume == "" || !strings.Contains(docker(t, "volume", "ls", "-q"), volume) {
		t.Fatalf("the volume %q is not listed", volume)
	}
	stop("it-volumes")
	if !strings.Contains(docker(t, "volume", "ls", "-q"), volume) {
		t.Fatal("the volume without a name went with Stop")
	}
	named := func() bool {
		return slices.Contains(strings.Fields(docker(t, "volume", "ls", "-q")), "it-volumes_named")
	}
	// Under another name than the one Docker files the named volume under.
	a.must("POST", "/api/stacks/it-volumes/rename", map[string]any{"name": "it-volumes-renamed"})
	if !named() {
		t.Fatal("the volume with a name went with the rename")
	}
	a.must("DELETE", "/api/stacks/it-volumes-renamed?volumes=true", nil)
	if named() {
		t.Error("the volume with a name is still there once deleted with the renamed stack")
	}
	if left := docker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project=it-volumes-renamed"); strings.TrimSpace(left) != "" {
		t.Errorf("containers left by the deleted stack: %s", left)
	}
	if strings.Contains(docker(t, "volume", "ls", "-q"), volume) {
		t.Error("the volume without a name is still there once deleted with the stack")
	}
	anotherStacksVolumeIsKept(t, a)
}

// anotherStacksVolumeIsKept renames a stack, then deletes a new one that took
// the name Docker files its volume under.
func anotherStacksVolumeIsKept(t *testing.T, a *api) {
	t.Helper()
	const volume = "it-films_data"
	compose := func(name, volumes string) map[string]any {
		return map[string]any{"name": name, "compose": `services:
  app:
    image: caddy:2.11-alpine
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["data:/data"]
volumes: ` + volumes + "\n"}
	}
	exists := func() bool {
		return slices.Contains(strings.Fields(docker(t, "volume", "ls", "-q")), volume)
	}
	a.must("POST", "/api/stacks", compose("it-films", "{data: {}}"))
	a.must("POST", "/api/stacks/it-films/deploy", nil)
	docker(t, "exec", "it-films-app-1", "sh", "-c", "echo kept > /data/file")
	a.must("POST", "/api/stacks/it-films/rename", map[string]any{"name": "it-movies"})
	for _, running := range []bool{true, false} {
		if !running {
			a.must("POST", "/api/stacks/it-movies/down", nil)
		}
		// Without being told to share it, the new stack does not open it.
		a.must("POST", "/api/stacks", compose("it-films", "{data: {}}"))
		if code, body, raw := a.do("POST", "/api/stacks/it-films/deploy", nil); code != 422 || body["code"] != "policy" || !strings.Contains(string(raw), "it-movies") {
			t.Fatalf("a new stack opens the volume of the renamed one (running %v): HTTP %d: %s", running, code, raw)
		}
		a.must("PUT", "/api/stacks/it-films", compose("it-films", "{data: {external: true, name: "+volume+"}}"))
		a.must("POST", "/api/stacks/it-films/deploy", nil)
		kept := fmt.Sprint(a.must("DELETE", "/api/stacks/it-films?volumes=true", nil)["kept_volumes"])
		if want := "[map[name:" + volume + " stack:it-movies]]"; kept != want {
			t.Errorf("volumes kept (running %v): %s, want %s", running, kept, want)
		}
		if !exists() {
			t.Fatalf("the volume of the renamed stack went with another one (running %v)", running)
		}
	}
	a.must("POST", "/api/stacks/it-movies/deploy", nil)
	if got := strings.TrimSpace(docker(t, "exec", "it-movies-app-1", "cat", "/data/file")); got != "kept" {
		t.Errorf("the file of the renamed stack is %q", got)
	}
	if kept := a.must("DELETE", "/api/stacks/it-movies?volumes=true", nil)["kept_volumes"]; fmt.Sprint(kept) != "[]" {
		t.Errorf("volumes kept for nobody: %v", kept)
	}
	if exists() {
		t.Error("the volume is still there once deleted with its own stack")
	}
}
