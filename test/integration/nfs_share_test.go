//go:build integration

package integration

import (
	"os/exec"
	"strings"
	"testing"
)

// nfsSharesAreUsed declares shares through the request of the Mounts tab: an app
// reads and writes the files of the server with versions 4 and 3, not those of a
// read-only share, and sees one folder of a share.
func nfsSharesAreUsed(t *testing.T, a *api) {
	const stack, app = "it-nfs", "it-nfs-app"
	needsShareClient(t, "nfs")
	server := startNFSServer(t)
	server.sh(t, "mkdir -p /films/old/series && echo film > /films/film && echo episode > /films/old/series/file")

	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-nfs-app
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
  other:
    image: caddy:2.11-alpine
    container_name: it-nfs-other
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["films:/films:ro"]
volumes:
  films: {}
`})
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	share := func(name, folder, version string, readOnly bool) map[string]any {
		return map[string]any{"new": true, "kind": "NFS", "name": name, "server": server.address, "folder": folder, "version": version, "read_only": readOnly, "options": "timeo=50"}
	}
	mount := func(source, target, subFolder string) map[string]any {
		return map[string]any{"type": "volume", "source": source, "target": target, "sub_folder": subFolder}
	}
	save := func(shares ...any) (int, []byte) {
		code, _, raw := a.do("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{
			"version": a.must("GET", "/api/stacks/"+stack, nil)["version"],
			"shares":  shares,
			"mounts":  []any{mount("four", "/four", ""), mount("three", "/three", ""), mount("fixed", "/fixed", ""), mount("three", "/series", "series")},
		})
		return code, raw
	}
	// "films" is an ordinary volume of the stack already.
	if code, raw := save(share("films", "/films", "4", false)); code != 400 || !strings.Contains(string(raw), `"shares.0.name"`) {
		t.Fatalf("a share with a name that is taken: HTTP %d: %s", code, raw)
	}
	if code, raw := save(share("four", "/films", "4", false), share("three", "/films/old", "3", false), share("fixed", "/films", "4", true)); code != 200 {
		t.Fatalf("saving the shares: HTTP %d: %s", code, raw)
	}
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	if got := docker(t, "exec", app, "cat", "/four/film", "/fixed/film", "/series/file"); strings.Join(strings.Fields(got), " ") != "film film episode" {
		t.Errorf("the app reads %q", got)
	}
	docker(t, "exec", app, "sh", "-c", "echo with-4 > /four/new && echo with-3 > /three/new")
	if got := server.sh(t, "cat /films/new /films/old/new"); got != "with-4\nwith-3" {
		t.Errorf("the server has %q", got)
	}
	if out, err := exec.Command("docker", "exec", app, "sh", "-c", "echo no > /fixed/film").CombinedOutput(); err == nil || !strings.Contains(string(out), "Read-only file system") {
		t.Errorf("writing in a read-only share: %v %s", err, out)
	}
	if got := server.sh(t, "cat /films/film"); got != "film" {
		t.Errorf("the file of the read-only share is now %q", got)
	}
	mounts := docker(t, "exec", app, "cat", "/proc/mounts")
	for target, wants := range map[string][]string{"/four": {" nfs4 rw,", "vers=4"}, "/three": {" nfs rw,", "vers=3", "nolock"}, "/fixed": {" nfs4 ro,", "vers=4"}} {
		for line := range strings.Lines(mounts) {
			if strings.Contains(line, " "+target+" ") {
				for _, want := range append(wants, "nosuid", "nodev", "timeo=50") {
					if !strings.Contains(line, want) {
						t.Errorf("%s is mounted without %q: %s", target, want, line)
					}
				}
				wants = nil
			}
		}
		if wants != nil {
			t.Errorf("%s is not mounted:\n%s", target, mounts)
		}
	}

	// Several services use a share that is declared once.
	a.must("PUT", "/api/stacks/"+stack+"/services/other", map[string]any{"mounts": []any{mount("four", "/films", "")}})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	if got := strings.TrimSpace(docker(t, "exec", "it-nfs-other", "cat", "/films/new")); got != "with-4" {
		t.Errorf("another service reads %q", got)
	}
}
