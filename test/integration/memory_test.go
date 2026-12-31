//go:build integration

package integration

import (
	"strings"
	"testing"
)

// foldersAreKeptInMemory adds a folder kept in memory through the Mounts tab's
// request, and changes one of the tmpfs key: the container has their size and mode.
func foldersAreKeptInMemory(t *testing.T, a *api) {
	t.Helper()
	const stack = "it-memory"
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-memory
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    tmpfs: /scratch
`})
	t.Cleanup(func() { a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })

	service := a.must("GET", "/api/stacks/"+stack+"/services", nil)["services"].([]any)[0].(map[string]any)
	scratch := service["mounts"].([]any)[0].(map[string]any)
	if scratch["no_size"] != true {
		t.Fatalf("a folder without a size: %v", scratch)
	}
	scratch["size"], scratch["mode"] = 32<<20, "0700"
	a.must("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{
		"version": a.must("GET", "/api/stacks/"+stack, nil)["version"],
		"mounts":  []any{scratch, map[string]any{"type": "tmpfs", "target": "/fast", "size": 64 << 20, "mode": "1777"}},
	})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	for folder, want := range map[string]string{"/fast": "tmpfs 65536 1777", "/scratch": "tmpfs 32768 700"} {
		got := docker(t, "exec", stack, "sh", "-c", "df -kPT "+folder+" | awk 'NR==2 {print $2, $3}'; stat -c %a "+folder)
		if strings.Join(strings.Fields(got), " ") != want {
			t.Errorf("%s is %q, want %q (type, KB, permissions)", folder, got, want)
		}
	}
	docker(t, "exec", stack, "sh", "-c", "echo x > /fast/file")
	docker(t, "restart", stack)
	if got := strings.TrimSpace(docker(t, "exec", stack, "ls", "/fast")); got != "" {
		t.Errorf("after a restart, /fast still has %q", got)
	}
}
