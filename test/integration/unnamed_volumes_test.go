//go:build integration

package integration

import (
	"os/exec"
	"strings"
	"testing"
)

// unnamedVolumesAreKept writes a file in a volume without a name, then has the
// container replaced in both ways.
func unnamedVolumesAreKept(t *testing.T, a *api) {
	t.Helper()
	compose := func(greeting string) map[string]any {
		return map[string]any{"name": "it-volumes", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-volumes
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    environment: {GREETING: "` + greeting + `"}
    volumes: ["/cache"]
`}
	}
	id := func() string {
		return strings.TrimSpace(docker(t, "inspect", "-f", "{{.Id}}", "it-volumes"))
	}
	a.must("POST", "/api/stacks", compose("first"))
	a.must("POST", "/api/stacks/it-volumes/deploy", nil)
	docker(t, "exec", "it-volumes", "sh", "-c", "echo kept > /cache/file")

	last := id()
	replaced := func(how string) {
		t.Helper()
		now := id()
		if now == last {
			t.Fatalf("%s: the container was not replaced; the test proves nothing", how)
		}
		last = now
		if got := docker(t, "exec", "it-volumes", "sh", "-c", "cat /cache/file || true"); strings.TrimSpace(got) != "kept" {
			t.Fatalf("%s: the file is %q", how, got)
		}
	}
	a.must("POST", "/api/stacks/it-volumes/services/app/recreate", nil)
	replaced("recreate")
	a.must("PUT", "/api/stacks/it-volumes", compose("second"))
	a.must("POST", "/api/stacks/it-volumes/deploy", nil)
	replaced("apply changes")
	volumes := unnamedVolumes(t, "it-volumes")
	a.must("DELETE", "/api/stacks/it-volumes?volumes=true", nil)
	for _, v := range volumes {
		_ = exec.Command("docker", "volume", "rm", v).Run() // left by Docker once a container has replaced another
	}
}
