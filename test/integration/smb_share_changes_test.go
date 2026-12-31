//go:build integration

package integration

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// aPasswordChangedOnTheNASIsApplied gives a share the new password of its account, as
// the Mounts tab does: one with a mistake first, then the right one. The share is then
// deleted with its stack, and the server still has the files.
func aPasswordChangedOnTheNASIsApplied(t *testing.T, a *api) {
	const stack, app, volume = "it-smb-changed", "it-smb-changed-app", "it-smb-changed_films"
	needsShareClient(t, "cifs")
	server := startSMBServer(t)
	server.addUser(t, "media", "Zebra1")
	server.sh(t, "echo film > /films/film")

	a.must("POST", "/api/stacks", map[string]any{"name": stack, "env": "TZ=UTC\n", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-smb-changed-app
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    volumes: ["/cache"]
`})
	t.Cleanup(func() { // what a failure leaves: unmounted before the server stops
		_, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
	})
	share := func(password string) map[string]any {
		return map[string]any{"kind": "SMB", "name": "films", "server": server.address, "folder": "films", "user": "media", "password": password,
			"uid": "1000", "gid": "1000", "version": "", "read_only": false, "options": ""}
	}
	first := share("Zebra1")
	first["new"] = true
	a.must("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{"shares": []any{first}, "mounts": []any{
		map[string]any{"type": "volume", "source": "", "target": "/cache"}, map[string]any{"type": "volume", "source": "films", "target": "/films"},
	}})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	docker(t, "exec", app, "sh", "-c", "echo written > /films/new && echo kept > /cache/file")

	// "Save & recreate": saved, then the question, then the share made again.
	change := func(password string) (int, map[string]any, []byte) {
		t.Helper()
		saved := a.must("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{"deploy": true, "shares": []any{share(password)}})
		if saved["shares_changed"] != true || saved["deployed"] != false {
			t.Fatalf("saving another password: shares_changed %v, deployed %v", saved["shares_changed"], saved["deployed"])
		}
		code, body, raw := a.do("POST", "/api/stacks/"+stack+"/services/app/recreate", nil)
		details, _ := body["details"].(map[string]any)
		services, _ := details["services"].([]any)
		if code != 409 || body["code"] != "share_changed" || !slices.Equal(services, []any{"app"}) {
			t.Fatalf("recreating with another password: HTTP %d: %s, want a question about app", code, raw)
		}
		return a.do("POST", "/api/stacks/"+stack+"/services/app/recreate", map[string]any{"confirmed_shares": details})
	}
	cmd := exec.Command("docker", "exec", "-i", server.container, "smbpasswd", "-s", "media")
	cmd.Stdin = strings.NewReader("Yak22,Tail2\nYak22,Tail2\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("changing the password on the server: %v %s", err, out)
	}
	code, body, raw := change("Yak22,Tail3")
	if message, _ := body["error"].(string); code != 502 || !strings.HasPrefix(message, fmt.Sprintf(`The Network share %q (//%s/films) cannot be mounted: the machine refuses the account.`, volume, server.address)) {
		t.Fatalf("a new password with a mistake: HTTP %d: %s", code, raw)
	}
	if code, _, raw := change("Yak22,Tail2"); code != 200 {
		t.Fatalf("the new password: HTTP %d: %s", code, raw)
	}
	if got := strings.Join(strings.Fields(docker(t, "exec", app, "cat", "/films/film", "/films/new", "/cache/file")), " "); got != "film written kept" {
		t.Errorf("with the new password, the app reads %q", got)
	}
	if env := fmt.Sprint(a.must("GET", "/api/stacks/"+stack, nil)["env"]); env != "TZ=UTC\nFILMS_PASSWORD=\"Yak22,,Tail2\"\n" {
		t.Errorf(".env is %q", env)
	}

	_, _, audit := a.do("GET", "/api/audit", nil)
	_, _, volumes := a.do("GET", "/api/volumes", nil)
	if !strings.Contains(string(audit), `"volume.recreate"`) || !strings.Contains(string(audit), volume) {
		t.Errorf("the audit log does not tell that the share was made again: %s", audit)
	}
	if want := "//" + server.address + "/films"; !strings.Contains(string(volumes), want) {
		t.Errorf("the volumes do not give the address %s: %s", want, volumes)
	}
	for where, text := range map[string]string{"the error": string(raw), "the audit log": string(audit), "the volumes": string(volumes)} {
		for _, part := range []string{"Zebra1", "Yak22", "Tail2", "Tail3"} {
			if strings.Contains(text, part) {
				t.Errorf("%s holds a password (%s): %s", where, part, text)
			}
		}
	}

	a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
	if left := docker(t, "volume", "ls", "-q", "--filter", "name="+volume); left != "" {
		t.Errorf("the share is still there: %s", left)
	}
	if got := server.sh(t, "cat /films/film /films/new"); got != "film\nwritten" {
		t.Errorf("after the stack was deleted with its share, the server has %q", got)
	}
}
