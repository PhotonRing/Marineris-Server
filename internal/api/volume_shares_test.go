package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

var (
	nfsVolume   = docker.Volume{Name: "films_nas", Driver: "local", Stack: "films", Options: map[string]string{"type": "nfs", "o": "addr=nas,nfsvers=4,timeo=77", "device": ":/films"}}
	smbVolume   = docker.Volume{Name: "by-hand", Driver: "local", Options: map[string]string{"type": "cifs", "o": "username=lea,password=Zebra1,,Tail2", "device": "//nas/photos"}}
	oddVolume   = docker.Volume{Name: "odd", Driver: "local", Options: map[string]string{"type": "cifs", "o": "password=Zebra1", "device": `\\nas\photos`}}
	plainVolume = docker.Volume{Name: "films_data", Driver: "local", Stack: "films"}
)

func TestTheVolumesPageTellsTheShares(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.docker.volumes = []docker.Volume{smbVolume, plainVolume, nfsVolume, oddVolume}
	const want = `[{"name":"by-hand","driver":"local","mountpoint":"","created_at":"","system":false,"share":{"kind":"SMB","address":"//nas/photos"}},` +
		`{"name":"films_data","driver":"local","mountpoint":"","created_at":"","stack":"films","system":false},` +
		`{"name":"films_nas","driver":"local","mountpoint":"","created_at":"","stack":"films","system":false,"share":{"kind":"NFS","address":"nas:/films"}},` +
		`{"name":"odd","driver":"local","mountpoint":"","created_at":"","system":false,"share":{"kind":"SMB"}}]`
	if r := admin.do("GET", "/api/volumes", nil); r.Status != http.StatusOK || strings.TrimSpace(string(r.Raw)) != want {
		t.Errorf("%d %s\nwant %s", r.Status, r.Raw, want)
	}
	e.wantNowhere(admin, "Zebra1", "Tail2", "lea", "timeo=77")
}

func TestAStackTellsTheVolumesThatGoWithIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.stacks.server = volumesDocker{volumes: []docker.Volume{plainVolume, nfsVolume, smbVolume}}
	if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "films", Compose: testCompose}); err != nil {
		t.Fatal(err)
	}
	const want = `[{"name":"films_data","driver":"local","mountpoint":"","created_at":"","stack":"films","system":false},` +
		`{"name":"films_nas","driver":"local","mountpoint":"","created_at":"","stack":"films","system":false,"share":{"kind":"NFS","address":"nas:/films"}}]`
	if r := admin.do("GET", "/api/stacks/films/volumes", nil); r.Status != http.StatusOK || strings.TrimSpace(string(r.Raw)) != want {
		t.Errorf("%d %s\nwant %s", r.Status, r.Raw, want)
	}
	if r := admin.do("GET", "/api/stacks/none/volumes", nil); r.Status != http.StatusNotFound {
		t.Errorf("no such stack: %d %s", r.Status, r.Raw)
	}
	// Nothing of Marineris's own goes with a stack that has its name.
	if err := e.store.CreateStack(t.Context(), &store.Stack{Name: "marineris", Compose: testCompose}); err != nil {
		t.Fatal(err)
	}
	e.stacks.server = marinerisDocker{}
	if r := admin.do("GET", "/api/stacks/marineris/volumes", nil); strings.TrimSpace(string(r.Raw)) != "[]" {
		t.Errorf("a reserved name: %d %s", r.Status, r.Raw)
	}
}
