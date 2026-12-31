package api

import (
	"net/http"
	"strings"
	"testing"
)

const filmsShare = `volumes:
  films:
    driver: local
    driver_opts:
      type: nfs
      o: "addr=nas,nfsvers=4,nosuid,nodev"
      device: ":/films"
`

func newShare(name string) map[string]any {
	return map[string]any{"name": name, "kind": "NFS", "new": true, "server": "nas", "folder": "/films", "version": "4", "read_only": false, "options": ""}
}

func TestAServiceIsSavedWithItsShare(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	const compose = "services:\n  jellyfin:\n    image: jellyfin/jellyfin:10.11\n  web:\n    image: caddy:2\n"
	if r := admin.do("POST", "/api/stacks", map[string]any{"name": "media", "compose": compose}); r.Status != http.StatusOK {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	path, form, _ := serviceForm(t, admin, "media")
	form["mounts"] = []any{map[string]any{"type": "volume", "source": "films", "target": "/films"}}

	refused := func(what, field string, share map[string]any) {
		t.Helper()
		form["shares"] = []any{share}
		r := admin.do("PUT", path, form)
		if details, _ := r.Body["details"].(map[string]any); r.Status != http.StatusBadRequest || details["field"] != field {
			t.Fatalf("%s: %d %s", what, r.Status, r.Raw)
		}
		if got := admin.do("GET", "/api/stacks/media", nil).Body["compose"]; got != compose {
			t.Fatalf("%s: something was saved:\n%s", what, got)
		}
	}
	comma, secret := newShare("films"), newShare("films")
	comma["folder"] = "/films,ro"
	refused("a comma", "shares.0.folder", comma)
	secret["options"] = "password=hunter22"
	refused("a password", "shares.0.options", secret)

	form["shares"] = []any{newShare("films")}
	want := strings.Replace(compose, "10.11\n", "10.11\n    volumes:\n      - films:/films\n", 1) + filmsShare
	if r := admin.do("PUT", path, form); r.Status != http.StatusOK || r.Body["compose"] != want {
		t.Fatalf("a new share: %d %s", r.Status, r.Raw)
	}
	// The form was filled from the file before.
	if r := admin.do("PUT", path, form); r.Status != http.StatusConflict || r.code() != "stack_changed" {
		t.Fatalf("an older form: %d %s", r.Status, r.Raw)
	}
	e.wantNowhere(admin, "hunter22")

	shares := func() []any { return admin.do("GET", "/api/stacks/media/services", nil).Body["shares"].([]any) }
	share := shares()[0].(map[string]any)
	if share["server"] != "nas" || share["editable"] != true || len(share["used_by"].([]any)) != 1 {
		t.Fatalf("the share: %v", share)
	}
	// Changed from another service of the stack.
	share["server"], share["read_only"] = "192.168.1.10", true
	delete(share, "used_by")
	version := admin.do("GET", "/api/stacks/media", nil).Body["version"]
	want = strings.Replace(want, "addr=nas,nfsvers=4,nosuid,nodev", "addr=192.168.1.10,nfsvers=4,nosuid,nodev,ro", 1)
	if r := admin.do("PUT", "/api/stacks/media/services/web", map[string]any{"version": version, "shares": []any{share}}); r.Status != http.StatusOK || r.Body["compose"] != want {
		t.Fatalf("a change: %d %s", r.Status, r.Raw)
	}
}

func TestSharesOfALockedStackAreTheOwners(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	if r := owner.do("POST", "/api/stacks/home/accept", shown(t, owner, "home")); r.Status != http.StatusOK {
		t.Fatalf("accept: %d %s", r.Status, r.Raw)
	}
	path, form, _ := serviceForm(t, bob, "home")
	form["shares"] = []any{newShare("films")}
	if r := bob.do("PUT", path, form); r.Status != http.StatusForbidden || r.code() != "stack_locked" {
		t.Fatalf("another Administrator: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", path, form); r.Status != http.StatusOK || !strings.Contains(string(r.Raw), "addr=nas") {
		t.Fatalf("the Owner: %d %s", r.Status, r.Raw)
	}
	if got := bob.do("GET", "/api/stacks/home/services", nil).Body["shares"].([]any); len(got) != 1 {
		t.Fatalf("read by another Administrator: %v", got)
	}
}
