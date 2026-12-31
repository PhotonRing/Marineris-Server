package api

import (
	"net/http"
	"strings"
	"testing"
)

const mountsCompose = `# Films
services:
  jellyfin:
    image: "jellyfin/jellyfin:10.11"

    environment:
    - TZ=UTC      # as the NAS
    volumes:
    - config:/config
    - /srv/films:/films:ro,z   # SELinux
    - type: volume
      source: config
      target: /plugins
      volume: { nocopy: true }
    tmpfs: /transcode:size=1g
volumes:
    config:
`

// serviceForm is what the page sends back of the first service, all its fields.
func serviceForm(t *testing.T, c *client, stack string) (path string, form map[string]any, mounts []any) {
	t.Helper()
	r := c.do("GET", "/api/stacks/"+stack+"/services", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("services: %d %s", r.Status, r.Raw)
	}
	svc := r.Body["services"].([]any)[0].(map[string]any)
	mounts = svc["mounts"].([]any)
	form = map[string]any{"version": c.do("GET", "/api/stacks/"+stack, nil).Body["version"], "mounts": mounts}
	for _, k := range []string{"image", "restart", "environment", "ports", "networks", "labels"} {
		form[k] = svc[k]
	}
	return "/api/stacks/" + stack + "/services/" + svc["name"].(string), form, mounts
}

func TestSavingAMountLeavesTheRestOfTheFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	if r := admin.do("POST", "/api/stacks", map[string]any{"name": "media", "compose": mountsCompose}); r.Status != http.StatusOK {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}

	path, form, mounts := serviceForm(t, admin, "media")
	var seen []string
	for _, m := range mounts {
		m := m.(map[string]any)
		editable := "kept"
		if m["editable"] == true {
			editable = "edited"
		}
		seen = append(seen, m["type"].(string)+" "+m["target"].(string)+" "+editable)
	}
	if got := strings.Join(seen, ", "); got != "volume /config edited, bind /films kept, volume /plugins kept, tmpfs /transcode edited" {
		t.Fatalf("mounts: %s", got)
	}

	save := func(what, want string) {
		t.Helper()
		if r := admin.do("PUT", path, form); r.Status != http.StatusOK || r.Body["compose"] != want {
			t.Fatalf("%s: %d\n%s", what, r.Status, r.Body["compose"])
		}
		path, form, mounts = serviceForm(t, admin, "media")
	}
	save("nothing changed", mountsCompose)
	mounts[0].(map[string]any)["read_only"] = true
	want := strings.Replace(mountsCompose, "config:/config", "config:/config:ro", 1)
	save("one mount", want)
	form["mounts"] = mounts[:3]
	want = strings.Replace(want, "    tmpfs: /transcode:size=1g\n", "", 1)
	save("one that cannot be edited, removed", want)

	// By hand, one that cannot be edited does not change either.
	mounts[1].(map[string]any)["read_only"] = false
	mounts[1].(map[string]any)["editable"] = true
	r := admin.do("PUT", path, form)
	if details, _ := r.Body["details"].(map[string]any); r.Status != http.StatusBadRequest || details["field"] != "mounts.1" || !strings.Contains(string(r.Raw), "compose.yaml") {
		t.Fatalf("changed by hand: %d %s", r.Status, r.Raw)
	}
	mounts[1].(map[string]any)["read_only"] = true
	mounts[0].(map[string]any)["target"] = "config"
	r = admin.do("PUT", path, form)
	if details, _ := r.Body["details"].(map[string]any); r.Status != http.StatusBadRequest || details["field"] != "mounts.0.target" {
		t.Fatalf("a relative path: %d %s", r.Status, r.Raw)
	}
	if got := admin.do("GET", "/api/stacks/media", nil).Body["compose"]; got != want {
		t.Fatalf("after the refusals:\n%s", got)
	}
}

func TestMountsOfALockedStackAreTheOwners(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	if r := owner.do("POST", "/api/stacks/home/accept", shown(t, owner, "home")); r.Status != http.StatusOK {
		t.Fatalf("accept: %d %s", r.Status, r.Raw)
	}
	added := map[string]any{"type": "volume", "source": "data", "target": "/data"}
	path, form, mounts := serviceForm(t, owner, "home")
	form["mounts"] = append(mounts, added)
	if r := owner.do("PUT", path, form); r.Status != http.StatusOK {
		t.Fatalf("the Owner: %d %s", r.Status, r.Raw)
	}
	path, form, mounts = serviceForm(t, bob, "home")
	if len(mounts) == 0 || mounts[len(mounts)-1].(map[string]any)["target"] != "/data" {
		t.Fatalf("read by another Administrator: %v", mounts)
	}
	form["mounts"] = []any{}
	if r := bob.do("PUT", path, form); r.Status != http.StatusForbidden || r.code() != "stack_locked" {
		t.Fatalf("changed by another Administrator: %d %s", r.Status, r.Raw)
	}
}
