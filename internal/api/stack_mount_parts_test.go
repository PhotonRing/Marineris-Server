package api

import (
	"net/http"
	"testing"
)

// A folder that follows the disks mounted later in it, and one folder of a volume:
// from the page to the file and back, in a stack that stays safe.
func TestAMountOfLaterDisksAndOneOfASubFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "media", "compose": "services:\n  jellyfin:\n    image: x\n    volumes:\n    - /srv/films:/films:ro\n    - data:/data\nvolumes:\n  data: {}\n"})
	path, form, mounts := serviceForm(t, admin, "media")
	disks, data := mounts[0].(map[string]any), mounts[1].(map[string]any)
	if disks["later_disks"] != false || data["sub_folder"] != "" {
		t.Fatalf("at first: %v", mounts)
	}

	disks["later_disks"], data["sub_folder"] = true, "../other"
	if r := admin.do("PUT", path, form); r.Status != http.StatusBadRequest || r.field() != "mounts.1.sub_folder" {
		t.Fatalf("a folder outside the volume: %d %s", r.Status, r.Raw)
	}
	data["sub_folder"] = "jellyfin/films"
	r := admin.do("PUT", path, form)
	if want := "services:\n  jellyfin:\n    image: x\n    volumes:\n    - /srv/films:/films:ro,rslave\n    - type: volume\n      source: data\n      target: /data\n      volume:\n        subpath: jellyfin/films\nvolumes:\n  data: {}\n"; r.Status != http.StatusOK || r.Body["compose"] != want {
		t.Fatalf("saved: %d\n%s", r.Status, r.Body["compose"])
	}
	if r.Body["policy"] != "clear" {
		t.Errorf("policy: %v", r.Body["policy"])
	}
	_, _, mounts = serviceForm(t, admin, "media")
	disks, data = mounts[0].(map[string]any), mounts[1].(map[string]any)
	if disks["later_disks"] != true || disks["editable"] != true || data["sub_folder"] != "jellyfin/films" || data["editable"] != true {
		t.Errorf("read back: %v", mounts)
	}
}
