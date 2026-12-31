package api

import (
	"net/http"
	"strings"
	"testing"
)

const memoryCompose = `services:
  app:
    image: nginx
    volumes:
      - data:/data
    tmpfs:
      - /run # sockets
      - /cache:size=64m,noexec
volumes:
  data: {}
`

func TestAFolderKeptInMemory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	// Without a size the Stack is accepted, and nothing is found.
	r := admin.do("POST", "/api/stacks", map[string]any{"name": "app", "compose": memoryCompose})
	if r.Status != http.StatusOK {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	if r = admin.do("POST", "/api/stacks/app/deploy", nil); r.Status != http.StatusOK {
		t.Fatalf("deploy: %d %s", r.Status, r.Raw)
	}
	r = admin.do("GET", "/api/stacks/app", nil)
	if findings, _ := r.Body["findings"].([]any); len(findings) != 0 || r.Body["policy"] == "waiting" {
		t.Fatalf("a folder without a size: %s", r.Raw)
	}

	path, form, mounts := serviceForm(t, admin, "app")
	if m := mounts[1].(map[string]any); m["no_size"] != true || m["editable"] != true {
		t.Fatalf("without a size: %v", m)
	}
	if m := mounts[2].(map[string]any); m["size"] != 64.0*(1<<20) || m["editable"] != false || m["no_size"] != nil {
		t.Fatalf("with an unknown option: %v", m)
	}
	save := func(what, want string) {
		t.Helper()
		if r := admin.do("PUT", path, form); r.Status != http.StatusOK || r.Body["compose"] != want {
			t.Fatalf("%s: %d %s\n%s", what, r.Status, r.Raw, r.Body["compose"])
		}
		path, form, mounts = serviceForm(t, admin, "app")
	}
	save("nothing changed", memoryCompose)

	refused := func(what, field string, m map[string]any) {
		t.Helper()
		form["mounts"] = append(mounts[:len(mounts):len(mounts)], m)
		r := admin.do("PUT", path, form)
		if details, _ := r.Body["details"].(map[string]any); r.Status != http.StatusBadRequest || details["field"] != field {
			t.Fatalf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	refused("no size", "mounts.3.size", map[string]any{"type": "tmpfs", "target": "/tmp"})
	refused("a wrong size", "mounts.3.size", map[string]any{"type": "tmpfs", "target": "/tmp", "size": 1000})
	refused("a wrong mode", "mounts.3.mode", map[string]any{"type": "tmpfs", "target": "/tmp", "size": 1 << 20, "mode": "999"})

	form["mounts"] = append(mounts, map[string]any{"type": "tmpfs", "target": "/tmp", "size": 64 << 20, "mode": "1777"})
	mounts[1].(map[string]any)["size"] = 2 << 30
	want := strings.NewReplacer("/run #", "/run:size=2g #",
		"- data:/data\n", "- data:/data\n      - type: tmpfs\n        target: /tmp\n        tmpfs:\n          size: 64m\n          mode: 01777\n").Replace(memoryCompose)
	save("one changed in its key, one added", want)
	if m := mounts[1].(map[string]any); m["type"] != "tmpfs" || m["size"] != 64.0*(1<<20) || m["mode"] != "1777" || m["no_size"] != nil {
		t.Fatalf("read back: %v", m)
	}
}
