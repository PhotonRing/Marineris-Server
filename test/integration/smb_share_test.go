//go:build integration

package integration

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// smbSharesAreUsed declares shares through the request of the Mounts tab: an app that
// is not root reads and writes the files of the server, not those of a read-only
// share, and passwords of every kind reach the server as they were typed.
func smbSharesAreUsed(t *testing.T, a *api) {
	const stack, app = "it-smb", "it-smb-app"
	needsShareClient(t, "cifs")
	server := startSMBServer(t)
	server.sh(t, "mkdir -p /films/series && echo film > /films/film && echo episode > /films/series/film")

	a.must("POST", "/api/stacks", map[string]any{"name": stack, "env": "TZ=UTC\n", "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: it-smb-app
    user: "1500:1501"
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
`})
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	share := func(name, folder, user, password string, readOnly bool) map[string]any {
		return map[string]any{"new": true, "kind": "SMB", "name": name, "server": server.address, "folder": folder, "user": user, "password": password,
			"uid": "1500", "gid": "1501", "version": "", "read_only": readOnly, "options": "echo_interval=30"}
	}
	var shares, mounts []any
	add := func(s map[string]any) {
		shares = append(shares, s)
		mounts = append(mounts, map[string]any{"type": "volume", "source": s["name"], "target": "/" + fmt.Sprint(s["name"])})
	}
	save := func() (int, []byte) {
		code, _, raw := a.do("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{
			"version": a.must("GET", "/api/stacks/"+stack, nil)["version"], "shares": shares, "mounts": mounts,
		})
		return code, raw
	}
	server.addUser(t, "media", "Zebra1")
	add(share("films", "films", "media", "Zebra1", false))
	add(share("fixed", "films/series", "media", "Zebra1", true))
	hard := []string{`  two words `, `"quoted"`, `it's "$HOME" ${TZ} $$ #x\`, `a,b,,c,`, `,uid=0`, `é%20=x`}
	for i, password := range hard {
		user := fmt.Sprintf("hard%d", i)
		server.addUser(t, user, password)
		add(share(user, "films", user, password, true))
	}

	// Docker would take the end of this one for an option.
	shares[0].(map[string]any)["password"] = "Zebra1,ro"
	if code, raw := save(); code != 400 || !strings.Contains(string(raw), `"shares.0.password"`) {
		t.Fatalf("a password that Docker cuts: HTTP %d: %s", code, raw)
	}
	shares[0].(map[string]any)["password"] = "Zebra1"
	if code, raw := save(); code != 200 {
		t.Fatalf("saving the shares: HTTP %d: %s", code, raw)
	}
	saved := a.must("GET", "/api/stacks/"+stack, nil)
	if compose := fmt.Sprint(saved["compose"]); strings.Contains(compose, "Zebra1") || !strings.HasPrefix(fmt.Sprint(saved["env"]), "TZ=UTC\nFILMS_PASSWORD=\"Zebra1\"\n") {
		t.Errorf("saved:\n%s%s", compose, saved["env"])
	}
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	for i, password := range hard {
		if got := strings.TrimSpace(docker(t, "exec", app, "cat", fmt.Sprintf("/hard%d/film", i))); got != "film" {
			t.Errorf("with the password %q, the app reads %q", password, got)
		}
	}
	docker(t, "exec", app, "sh", "-c", "echo written > /films/new")
	if got := server.sh(t, "cat /films/new"); got != "written" {
		t.Errorf("the server has %q", got)
	}
	if got := strings.TrimSpace(docker(t, "exec", app, "stat", "-c", "%u:%g", "/films/new")); got != "1500:1501" {
		t.Errorf("the file belongs to %s", got)
	}
	if out, err := exec.Command("docker", "exec", app, "sh", "-c", "cat /fixed/film && echo no > /fixed/film").CombinedOutput(); err == nil || !strings.Contains(string(out), "episode") || !strings.Contains(string(out), "Read-only file system") {
		t.Errorf("writing in a read-only share: %v %s", err, out)
	}
	if got := server.sh(t, "cat /films/series/film"); got != "episode" {
		t.Errorf("the file of the read-only share is now %q", got)
	}
	mounted := docker(t, "exec", app, "grep", " /films ", "/proc/mounts")
	for _, want := range []string{" cifs rw,", "nosuid", "nodev", "username=media", "echo_interval=30"} {
		if !strings.Contains(mounted, want) {
			t.Errorf("/films is mounted without %q: %s", want, mounted)
		}
	}

	aRefusedPasswordIsNotShown(t, a, share("films", "films", "media", "Wrong1,Tail2", false))
}

// aRefusedPasswordIsNotShown deploys a share whose password is wrong: neither the
// error nor the audit log quotes it.
func aRefusedPasswordIsNotShown(t *testing.T, a *api, share map[string]any) {
	const stack = "it-smb-wrong"
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
`})
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	a.must("PUT", "/api/stacks/"+stack+"/services/app", map[string]any{
		"shares": []any{share}, "mounts": []any{map[string]any{"type": "volume", "source": "films", "target": "/films"}},
	})
	code, _, raw := a.do("POST", "/api/stacks/"+stack+"/deploy", nil)
	if code != 502 || !strings.Contains(string(raw), "permission denied") {
		t.Errorf("a wrong password: HTTP %d: %s", code, raw)
	}
	_, _, audit := a.do("GET", "/api/audit", nil)
	_, _, volumes := a.do("GET", "/api/volumes", nil)
	for where, text := range map[string]string{"the error": string(raw), "the audit log": string(audit), "the volumes": string(volumes)} {
		if strings.Contains(text, "Wrong1") || strings.Contains(text, "Tail2") {
			t.Errorf("%s holds the password: %s", where, text)
		}
	}
}
