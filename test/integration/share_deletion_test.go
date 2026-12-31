//go:build integration

package integration

import (
	"encoding/json"
	"strings"
	"testing"
)

// deletedSharesKeepTheirFiles deletes a share alone, then others with their
// stack: Docker has them no more, and the server still has the files.
func deletedSharesKeepTheirFiles(t *testing.T, a *api) {
	const stack, app = "it-share-deleted", "it-share-deleted-app"
	needsShareClient(t, "nfs")
	server := startNFSServer(t)
	server.sh(t, "mkdir -p /films/alone /films/with && echo alone > /films/alone/film && echo with > /films/with/film")
	share := func(folder string) string {
		return `{driver: local, driver_opts: {type: nfs, o: "addr=` + server.address + `,nfsvers=4,nosuid,nodev", device: ":/films/` + folder + `"}}`
	}
	compose := func(mounts, volumes string) map[string]any {
		return map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: ` + app + `
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: [` + mounts + `]
volumes:
` + volumes}
	}
	t.Cleanup(func() { // what a failure leaves: unmounted before the server stops
		_, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
		_, _, _ = a.do("DELETE", "/api/volumes/"+stack+"_alone", nil)
	})
	a.must("POST", "/api/stacks", compose(`"data:/more", "alone:/alone", "with:/with"`, "  data: {}\n  alone: "+share("alone")+"\n  with: "+share("with")+"\n"))
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	docker(t, "exec", app, "sh", "-c", "echo new > /alone/new && echo new > /with/new")

	// listed gives the address of each share of a list, "" for another volume.
	listed := func(path string) map[string]string {
		t.Helper()
		code, _, raw := a.do("GET", path, nil)
		var volumes []struct {
			Name  string
			Share struct{ Kind, Address string }
		}
		if err := json.Unmarshal(raw, &volumes); code != 200 || err != nil {
			t.Fatalf("%s: HTTP %d: %s", path, code, raw)
		}
		out := map[string]string{}
		for _, v := range volumes {
			if name, ok := strings.CutPrefix(v.Name, stack+"_"); ok {
				out[name] = strings.TrimSpace(v.Share.Kind + " " + v.Share.Address)
			}
		}
		return out
	}
	wants := func(path string, want map[string]string) {
		t.Helper()
		got := listed(path)
		for name, share := range want {
			if s, found := got[name]; !found || s != share {
				t.Errorf("%s: %s is %q (listed: %t), want %q", path, name, s, found, share)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	alone, with := "NFS "+server.address+":/films/alone", "NFS "+server.address+":/films/with"
	for _, path := range []string{"/api/volumes", "/api/stacks/" + stack + "/volumes"} {
		wants(path, map[string]string{"data": "", "alone": alone, "with": with})
	}

	// The file no longer declares it: it is still a share, and deleted alone.
	a.must("PUT", "/api/stacks/"+stack, compose(`"data:/more", "with:/with"`, "  data: {}\n  with: "+share("with")+"\n"))
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	wants("/api/volumes", map[string]string{"data": "", "alone": alone, "with": with})
	a.must("DELETE", "/api/volumes/"+stack+"_alone", nil)
	wants("/api/volumes", map[string]string{"data": "", "with": with})
	if got := server.sh(t, "cat /films/alone/film /films/alone/new"); got != "alone\nnew" {
		t.Errorf("after the share was deleted, the server has %q", got)
	}

	a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
	wants("/api/volumes", map[string]string{})
	if got := server.sh(t, "cat /films/with/film /films/with/new"); got != "with\nnew" {
		t.Errorf("after the stack was deleted with its shares, the server has %q", got)
	}
}
