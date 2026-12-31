//go:build integration

package integration

import (
	"strings"
	"testing"
)

// disksMountedLaterAreSeen mounts disks (in memory) under a folder of the server
// once an app runs: the app sees them where its mount follows them, and only
// there. Docker refuses that where the folder's disk is mounted privately.
func disksMountedLaterAreSeen(t *testing.T, a *api) {
	const root = "/srv/it-later-disks"
	onServer(t, "mkdir -p "+root+"/shared "+root+"/private && "+
		"mount -t tmpfs it-disk "+root+"/shared && mount --make-shared "+root+"/shared && "+
		"mount -t tmpfs it-disk "+root+"/private && mount --make-private "+root+"/private")
	compose := func(folder string) map[string]any {
		return map[string]any{"name": "it-later-disks", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-later-disks
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes:
      - ` + root + "/" + folder + `:/follows:ro,rslave
      - ` + root + "/" + folder + `:/fixed:ro
`}
	}
	t.Cleanup(func() {
		a.must("DELETE", "/api/stacks/it-later-disks?volumes=true", nil) // before the disks it holds
		onServer(t, "umount "+root+"/shared/usb; umount "+root+"/shared "+root+"/private && rm -r "+root)
	})
	a.must("POST", "/api/stacks", compose("shared"))
	a.must("POST", "/api/stacks/it-later-disks/deploy", nil)
	onServer(t, "mkdir "+root+"/shared/usb && mount -t tmpfs it-disk "+root+"/shared/usb && echo plugged > "+root+"/shared/usb/file")
	if got := docker(t, "exec", "it-later-disks", "sh", "-c", "cat /follows/usb/file; ls /fixed/usb"); strings.TrimSpace(got) != "plugged" {
		t.Errorf("a disk mounted once the app runs: %q", got)
	}

	a.must("PUT", "/api/stacks/it-later-disks", compose("private"))
	refusedMount(t, a, "/api/stacks/it-later-disks/deploy", `The folder "`+root+`/private" cannot follow the disks mounted later`, "not a shared or slave mount")
}

// aFolderOfAVolumeIsMounted mounts one folder of a volume, then one that is not
// there, and restarts the service once its folder is gone.
func aFolderOfAVolumeIsMounted(t *testing.T, a *api) {
	compose := func(folder string) map[string]any {
		return map[string]any{"name": "it-sub-folder", "compose": `services:
  all:
    image: caddy:2.11-alpine
    container_name: it-sub-folder-all
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["files:/files"]
  part:
    image: caddy:2.11-alpine
    container_name: it-sub-folder-part
    depends_on: [all]
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: [{type: volume, source: files, target: /part, volume: {subpath: "` + folder + `"}}]
volumes:
  files: {}
`}
	}
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/it-sub-folder?volumes=true", nil) })
	const missing = `The volume "it-sub-folder_files" has no folder "films/new"`
	a.must("POST", "/api/stacks", compose("films/new"))
	refusedMount(t, a, "/api/stacks/it-sub-folder/deploy", missing, "no such file or directory")
	docker(t, "exec", "it-sub-folder-all", "sh", "-c", "mkdir -p /files/films/new && echo mine > /files/films/new/file && echo other > /files/other")
	a.must("POST", "/api/stacks/it-sub-folder/deploy", nil)
	if got := docker(t, "exec", "it-sub-folder-part", "sh", "-c", "ls /part; cat /part/file"); strings.Join(strings.Fields(got), " ") != "file mine" {
		t.Errorf("the service sees %q", got)
	}
	docker(t, "exec", "it-sub-folder-all", "rm", "-r", "/files/films")
	refusedMount(t, a, "/api/stacks/it-sub-folder/services/part/restart", missing, "no such file or directory")
	refusedMount(t, a, "/api/stacks/it-sub-folder/services/part/start", missing, "no such file or directory")
	refusedMount(t, a, "/api/stacks/it-sub-folder/services/part/recreate", missing, "no such file or directory")
}

// refusedMount wants an action to fail with a sentence, and Docker's own text below.
func refusedMount(t *testing.T, a *api, path, sentence, dockers string) {
	t.Helper()
	code, body, raw := a.do("POST", path, nil)
	message, _ := body["error"].(string)
	first, below, _ := strings.Cut(message, "\n")
	if code != 502 || !strings.HasPrefix(first, sentence) || !strings.Contains(below, dockers) {
		t.Errorf("%s: HTTP %d: %s", path, code, raw)
	}
}

// onServer runs a script among the mounts of the server Docker runs on, as root.
func onServer(t *testing.T, script string) {
	t.Helper()
	docker(t, "run", "--rm", "--privileged", "--pid=host", "--network=none", "--entrypoint", "nsenter", "caddy:2.11-alpine", "-t", "1", "-m", "sh", "-c", script)
}
