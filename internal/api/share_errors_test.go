package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

const twoShares = `services:
  app:
    image: ` + appImage + `
    volumes: ["films:/films", "photos:/photos"]
  db:
    image: ` + dbImage + `
volumes:
  films:
    driver_opts: {type: nfs, device: ":/films", o: "addr=nas,nfsvers=4,nosuid,nodev"}
  photos:
    driver_opts: {type: cifs, device: //nas/photos, o: "username=u,password=${SMB},uid=1000,gid=1000,nosuid,nodev"}
`

// What Docker 29.10.2 answers with real servers, to the letter but for the names. Its
// own mask of a password stops at the first comma.
func shareRefused(volume, why string) string {
	source, data := ":/films", "addr=nas,nfsvers=4"
	if volume == "blog_photos" {
		source, data = "//nas/photos", "username=u,password=********,,Tail2,uid=1000,gid=1000"
	}
	return "error while mounting volume '/var/lib/docker/volumes/" + volume + "/_data': failed to mount local volume: mount " + source +
		":/var/lib/docker/volumes/" + volume + "/_data, flags: 0x6, data: " + data + ": " + why
}

// Deploying, recreating and starting say which Network share failed, and why; the
// password of a share is in none of these answers.
func TestAShareThatDockerCannotMountIsExplained(t *testing.T) {
	t.Parallel()
	const films, photos = `The Network share "blog_films" (nas:/films) cannot be mounted: `, `The Network share "blog_photos" (//nas/photos) cannot be mounted: `
	for name, c := range map[string]struct{ docker, says string }{
		"NFS, connection refused": {shareRefused("blog_films", "connection refused"), films + "the machine answers, but refuses the connection."},
		"NFS, no answer":          {shareRefused("blog_films", "connection timed out"), films + "the machine does not answer."},
		"NFS, no such folder":     {shareRefused("blog_films", "no such file or directory"), films + "the machine does not offer this folder to this server."},
		"NFS, access refused":     {shareRefused("blog_films", "permission denied"), films + "the machine does not offer this folder to this server."},
		"NFS, name not found": {"error while mounting volume '/var/lib/docker/volumes/blog_films/_data': error resolving passed in network volume address: lookup nas on 172.17.0.1:53: no such host",
			films + `this server finds no machine named "nas".`},
		"NFS, first use": {"failed to chmod on /var/lib/docker/volumes/blog_films/_data: chmod /var/lib/docker/volumes/blog_films/_data: operation not permitted",
			`The Network share "blog_films" (nas:/films) cannot take the files of the image.`},
		"SMB, connection refused": {shareRefused("blog_photos", "connection refused"), photos + "the machine answers, but refuses the connection."},
		"SMB, no answer":          {shareRefused("blog_photos", "operation now in progress"), photos + "the machine does not answer."},
		"SMB, no such share":      {shareRefused("blog_photos", "no such file or directory"), photos + "the machine has no such share, or no such folder in it."},
		"SMB, access refused":     {shareRefused("blog_photos", "permission denied"), photos + "the machine refuses the account."},
		"SMB, not known":          {shareRefused("blog_photos", "operation not supported"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, appCompose, 1, staysUp, staysUp)
			const env = "SMB=Zebra1,,Tail2"
			mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": twoShares, "env": env})
			options := stacks.DeclaredOptions([]byte(twoShares), []byte(env))
			e.setDocker(func(f *fakeDocker) {
				for _, o := range options {
					v := docker.Volume{Name: "blog_films", Driver: "local", Stack: "blog", Options: o}
					if o["type"] == "cifs" {
						v.Name = "blog_photos"
					}
					if !strings.Contains(o["o"], "${") {
						f.volumes = append(f.volumes, v)
					}
				}
			})
			told := func(path, docker string) {
				t.Helper()
				r := admin.do("POST", path, nil)
				message, _ := r.Body["error"].(string)
				dockers := strings.ReplaceAll("Error response from daemon: "+docker, ",,Tail2", "")
				ok := message == dockers
				if c.says != "" {
					ok = strings.HasPrefix(message, c.says) && strings.HasSuffix(message, "\nDocker's answer: "+dockers)
				}
				if r.Status != http.StatusBadGateway || r.code() != "docker" || !ok {
					t.Errorf("%s: %d %s", path, r.Status, r.Raw)
				}
			}
			e.engine.mu.Lock()
			e.engine.replaceErr[older] = errors.New("Error response from daemon: " + c.docker)
			e.engine.mu.Unlock()
			told("/api/stacks/blog/deploy", c.docker)
			told("/api/stacks/blog/services/app/recreate", c.docker)
			e.setDocker(func(f *fakeDocker) { f.actionErr = errors.New("Error response from daemon: " + c.docker) })
			told("/api/stacks/blog/services/app/start", c.docker)
			told("/api/containers/web/start", c.docker)
			restarted := "Cannot restart container blog-app-1: " + c.docker
			e.setDocker(func(f *fakeDocker) { f.actionErr = errors.New("Error response from daemon: " + restarted) })
			told("/api/stacks/blog/restart", restarted)
			e.wantNowhere(admin, "Zebra1", "Tail2")
		})
	}
}

// A changed share that Docker cannot mount either, once it was made again.
func TestAChangedShareThatFailsIsExplained(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/api/stacks/blog/deploy", "/api/stacks/blog/services/app/recreate"} {
		e, admin, f := sharesEnv(t)
		f.err = errors.New("Error response from daemon: " + strings.ReplaceAll(shareRefused("blog_photos", "no route to host"), "blog_photos", "blog_films"))
		f.made = []docker.Volume{{Name: "blog_films", Driver: "local", Stack: "blog",
			Options: map[string]string{"type": "cifs", "o": "username=u,password=part2secret", "device": "//new/films"}}}
		r := admin.do("POST", path, asksShares(t, admin.do("POST", path, nil)))
		message, _ := r.Body["error"].(string)
		if r.Status != http.StatusBadGateway || r.code() != "docker" || !strings.HasPrefix(message, `The Network share "blog_films" (//new/films) cannot be mounted: the machine does not answer.`) || !strings.Contains(message, "\nDocker's answer: ") {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
		e.wantNowhere(admin, "part1secret", "part2secret")
	}
}
