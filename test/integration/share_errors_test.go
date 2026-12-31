//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"
)

// sharesThatFailAreExplained deploys shares that Docker cannot mount: the answer says
// which one and why. "No answer" is tested with SMB: Docker gives up after ten seconds,
// and after three minutes with NFS.
func sharesThatFailAreExplained(t *testing.T, a *api) {
	const stack, service = "it-share-errors", "/api/stacks/it-share-errors/services/app/"
	needsShareClient(t, "nfs")
	needsShareClient(t, "cifs")
	nfs, smb := startNFSServer(t), startSMBServer(t)
	smb.addUser(t, "media", "Zebra1")
	compose := func(volume, target, options string) map[string]any {
		return map[string]any{"name": stack, "env": "SMB=Yak22,,Tail2", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-share-errors
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["` + volume + ":" + target + `"]
volumes:
  ` + volume + `:
    driver_opts: ` + options + "\n"}
	}
	nfsShare := func(server, folder, version string) string {
		return fmt.Sprintf(`{type: nfs, device: ":%s", o: "addr=%s,%s,nosuid,nodev"}`, folder, server, version)
	}
	smbShare := func(server, folder, password string) string {
		return fmt.Sprintf(`{type: cifs, device: "//%s/%s", o: "username=media,password=%s,uid=1000,gid=1000,nosuid,nodev"}`, server, folder, password)
	}
	a.must("POST", "/api/stacks", compose("first", "/share", "{}"))
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })

	const v4, v3 = "nfsvers=4", "nfsvers=3,nolock"
	const offers = "the machine does not offer this folder to this server."
	for _, c := range []struct{ volume, options, says, docker string }{
		{"nfs-refused", nfsShare(smb.address, "/films", v4), "the machine answers, but refuses the connection.", "connection refused"},
		{"nfs-name", nfsShare("nas.invalid", "/films", v4), `this server finds no machine named "nas.invalid".`, "no such host"},
		{"nfs-folder", nfsShare(nfs.address, "/nothing", v4), offers, "no such file or directory"},
		{"nfs-folder-3", nfsShare(nfs.address, "/nothing", v3), offers, "permission denied"},
		{"smb-refused", smbShare(nfs.address, "films", "${SMB}"), "the machine answers, but refuses the connection.", "connection refused"},
		{"smb-silent", smbShare("192.0.2.1", "films", "${SMB}"), "the machine does not answer.", "operation now in progress"},
		{"smb-name", smbShare("nas.invalid", "films", "${SMB}"), `this server finds no machine named "nas.invalid".`, "no such host"},
		{"smb-folder", smbShare(smb.address, "nothing", "Zebra1"), "the machine has no such share, or no such folder in it.", "no such file or directory"},
		{"smb-account", smbShare(smb.address, "films", "${SMB}"), "the machine refuses the account.", "permission denied"},
	} {
		a.must("PUT", "/api/stacks/"+stack, compose(c.volume, "/share", c.options))
		says := func(path string) {
			t.Helper()
			code, body, raw := a.do("POST", path, nil)
			message, _ := body["error"].(string)
			first, below, _ := strings.Cut(message, "\n")
			if code != 502 || !strings.HasPrefix(first, `The Network share "`+stack+"_"+c.volume+`" (`) || !strings.Contains(first, ") cannot be mounted: "+c.says) || !strings.HasSuffix(below, c.docker) {
				t.Errorf("%s: %s: HTTP %d: %s", c.volume, path, code, raw)
			}
		}
		says("/api/stacks/" + stack + "/deploy")
		if c.volume == "nfs-refused" || c.volume == "smb-account" {
			says(service + "start")
			says(service + "restart")
			says(service + "recreate")
		}
	}

	// The image has files in /etc/caddy: Docker copies them to an empty volume.
	squashed := nfsShare(nfs.address, "/squashed", v4)
	a.must("PUT", "/api/stacks/"+stack, compose("first-use", "/etc/caddy", squashed))
	refusedMount(t, a, "/api/stacks/"+stack+"/deploy", `The Network share "`+stack+`_first-use" (`+nfs.address+`:/squashed) cannot take the files of the image.`, "operation not permitted")
	a.must("PUT", "/api/stacks/"+stack, compose("first-use", "/etc/caddy:nocopy", squashed))
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	// The share that works is changed for one that fails, and made again.
	a.must("PUT", "/api/stacks/"+stack, compose("first-use", "/etc/caddy:nocopy", nfsShare(smb.address, "/squashed", v4)))
	for _, path := range []string{"/api/stacks/" + stack + "/deploy", service + "recreate"} {
		code, body, raw := a.do("POST", path, nil)
		if body["code"] == "share_changed" {
			code, body, raw = a.do("POST", path, map[string]any{"confirmed_shares": body["details"]})
		}
		if message, _ := body["error"].(string); code != 502 || !strings.HasPrefix(message, `The Network share "`+stack+`_first-use" (`+smb.address+`:/squashed) cannot be mounted: the machine answers, but refuses the connection.`) {
			t.Errorf("a changed share that fails: %s: HTTP %d: %s", path, code, raw)
		}
	}

	_, _, audit := a.do("GET", "/api/audit", nil)
	for _, part := range []string{"Zebra1", "Yak22", "Tail2"} {
		if strings.Contains(string(audit), part) {
			t.Errorf("the audit log holds a password (%s): %s", part, audit)
		}
	}
}
