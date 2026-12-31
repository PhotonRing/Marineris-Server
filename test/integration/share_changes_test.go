//go:build integration

package integration

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// changedSharesAreApplied corrects the wrong address of a share, then changes its
// folder: the question first, the volumes without a name kept, and the files of the
// server untouched. A share that another stack uses stays, and so does an ordinary
// volume, whatever the file says.
func changedSharesAreApplied(t *testing.T, a *api) {
	const stack, app, other = "it-changed", "it-changed-app", "it-changed-other"
	needsShareClient(t, "nfs")
	server := startNFSServer(t)
	server.sh(t, "mkdir -p /films/old && echo film > /films/film && echo old > /films/old/film")
	const list = "cd /films && find . -type f -exec md5sum {} + | sort"
	files := server.sh(t, list)

	share := func(address, folder string) string {
		return fmt.Sprintf("{driver_opts: {type: nfs, o: 'addr=%s,nfsvers=4,soft,timeo=50,retry=0', device: ':%s'}}", address, folder)
	}
	compose := func(films, data string) map[string]any {
		return map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-changed-app
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["/cache", "films:/films"]
  other:
    image: caddy:2.11-alpine
    container_name: it-changed-other
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["/cache", "films:/films:ro"]
  alone:
    image: caddy:2.11-alpine
    container_name: it-changed-alone
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["data:/kept"]
volumes:
  data: ` + data + `
  films: ` + films + "\n"}
	}
	id := func(name string) string { return strings.TrimSpace(docker(t, "inspect", "-f", "{{.Id}}", name)) }
	cache := func(name string) string {
		return strings.TrimSpace(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/cache"}}{{.Name}}{{end}}{{end}}`, name))
	}
	// asked sends the request without, then with the confirmation it asks for.
	asked := func(path string, confirm bool, services ...any) (int, []byte) {
		t.Helper()
		code, body, raw := a.do("POST", "/api/stacks/"+stack+path, nil)
		details, _ := body["details"].(map[string]any)
		named, _ := details["services"].([]any)
		if code != 409 || body["code"] != "share_changed" || !slices.Equal(named, services) {
			t.Fatalf("%s: HTTP %d: %s, want a question about %v", path, code, raw, services)
		}
		if !confirm {
			return code, raw
		}
		code, _, raw = a.do("POST", "/api/stacks/"+stack+path, map[string]any{"confirmed_shares": details})
		return code, raw
	}

	// First with an address where nothing listens: the app cannot start.
	a.must("POST", "/api/stacks", compose(share("127.0.0.1", "/films"), "{}"))
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/deploy", nil); code == 200 {
		t.Fatalf("deployed with a wrong address: %s", raw)
	}
	a.must("PUT", "/api/stacks/"+stack, compose(share(server.address, "/films"), "{}"))
	code, body, raw := a.do("POST", "/api/stacks/"+stack+"/deploy", nil)
	if code != 409 || body["code"] != "share_changed" {
		t.Fatalf("the address corrected: HTTP %d: %s", code, raw)
	}
	a.must("POST", "/api/stacks/"+stack+"/deploy", map[string]any{"confirmed_shares": body["details"]})
	if got := strings.TrimSpace(docker(t, "exec", app, "cat", "/films/film")); got != "film" {
		t.Fatalf("the app reads %q", got)
	}

	// Another folder, by recreating one service: the other one that uses it goes along.
	docker(t, "exec", app, "sh", "-c", "echo app > /cache/file")
	docker(t, "exec", other, "sh", "-c", "echo other > /cache/file")
	docker(t, "exec", "it-changed-alone", "sh", "-c", "echo kept > /kept/file")
	apps, others, alone, caches := id(app), id(other), id("it-changed-alone"), cache(app)+cache(other)
	a.must("PUT", "/api/stacks/"+stack, compose(share(server.address, "/films/old"), "{}"))
	asked("/services/app/recreate", false, "app", "other")
	if id(app) != apps || id(other) != others {
		t.Fatal("asking replaced a container")
	}
	if code, raw := asked("/services/app/recreate", true, "app", "other"); code != 200 {
		t.Fatalf("recreating the app: HTTP %d: %s", code, raw)
	}
	if id(app) == apps || id(other) == others || id("it-changed-alone") != alone {
		t.Error("the services that use the share, and they alone, have new containers")
	}
	for name, want := range map[string]string{app: "old app", other: "old other"} {
		if got := strings.Join(strings.Fields(docker(t, "exec", name, "cat", "/films/film", "/cache/file")), " "); got != want {
			t.Errorf("%s reads %q, want %q", name, got, want)
		}
	}
	if cache(app)+cache(other) != caches {
		t.Error("the volumes without a name are not those of before")
	}
	if left := docker(t, "ps", "-a", "--format", "{{.Names}}", "--filter", "label=com.docker.compose.project="+stack); len(strings.Fields(left)) != 3 {
		t.Errorf("containers: %s", left)
	}

	// Used by another stack.
	a.must("POST", "/api/stacks", map[string]any{"name": "it-changed-too", "compose": "services: {a: {image: 'caddy:2.11-alpine'}}\nvolumes: {theirs: {external: true, name: it-changed_films}}\n"})
	t.Cleanup(func() { a.do("DELETE", "/api/stacks/it-changed-too", nil) })
	a.must("PUT", "/api/stacks/"+stack, compose(share(server.address, "/films"), "{}"))
	apps = id(app)
	if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/deploy", nil); code != 409 || !strings.Contains(string(raw), "it-changed-too") {
		t.Errorf("a share of another stack: HTTP %d: %s", code, raw)
	}
	if id(app) != apps {
		t.Error("the refusal replaced the app")
	}
	a.must("DELETE", "/api/stacks/it-changed-too", nil)

	// The share applied, and the ordinary volume, now a share in the file, not.
	a.must("PUT", "/api/stacks/"+stack, compose(share(server.address, "/films"), share(server.address, "/films")))
	if code, raw := asked("/deploy", true, "app", "other"); code != 200 {
		t.Fatalf("deploying: HTTP %d: %s", code, raw)
	}
	if got := strings.Join(strings.Fields(docker(t, "exec", app, "cat", "/films/film", "/cache/file")), " "); got != "film app" {
		t.Errorf("the app reads %q", got)
	}
	if got := strings.TrimSpace(docker(t, "exec", "it-changed-alone", "cat", "/kept/file")); got != "kept" {
		t.Errorf("the ordinary volume has %q", got)
	}
	if got := server.sh(t, list); got != files {
		t.Errorf("the files of the server were\n%s\nand are\n%s", files, got)
	}
}
