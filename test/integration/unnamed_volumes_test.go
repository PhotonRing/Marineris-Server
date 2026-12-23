//go:build integration

package integration

import (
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
}
