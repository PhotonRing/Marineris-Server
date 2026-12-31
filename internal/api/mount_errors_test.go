package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// What Docker 29.10.2 answers, through Compose and through its API.
const (
	missingFolder = "cannot access path /var/lib/docker/volumes/blog_data/_data/protected/not found: lstat /var/lib/docker/volumes/blog_data/_data/protected: no such file or directory"
	privateDisk   = "path /srv/films is mounted on /srv but it is not a shared or slave mount"
)

// Deploying, recreating and starting say in plain words which mount Docker refused.
func TestAMountThatDockerRefusesIsExplained(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		docker string
		says   []string
	}{
		"a missing sub-folder": {missingFolder, []string{`The volume "blog_data" has no folder "protected/not found"`}},
		"a private disk":       {privateDisk, []string{`The folder "/srv/films" cannot follow the disks mounted later`, `("/srv")`}},
		"another error":        {"no space left on device", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, appCompose, 1, staysUp, staysUp)
			daemon := errors.New("Error response from daemon: " + c.docker)
			restarted := errors.New("Error response from daemon: Cannot restart container blog-app-1: " + c.docker)
			told := func(path string, raw error) {
				t.Helper()
				r := admin.do("POST", path, nil)
				message, _ := r.Body["error"].(string)
				if r.Status != http.StatusBadGateway || r.code() != "docker" || !strings.HasSuffix(message, raw.Error()) {
					t.Errorf("%s: %d %s", path, r.Status, r.Raw)
				}
				details, _ := r.Body["details"].(map[string]any)
				if reason, _ := details["reason"].(string); (reason == "mount") != (c.says != nil) {
					t.Errorf("%s: details %v", path, r.Body["details"])
				}
				for _, want := range c.says {
					if !strings.Contains(message, want) {
						t.Errorf("%s does not say %s: %s", path, want, message)
					}
				}
				if c.says == nil && message != raw.Error() {
					t.Errorf("%s: not as it is: %s", path, message)
				}
			}
			e.engine.mu.Lock()
			e.engine.replaceErr[older] = daemon
			e.engine.mu.Unlock()
			told("/api/stacks/blog/services/app/recreate", daemon)
			told("/api/stacks/blog/deploy", daemon)
			e.setDocker(func(f *fakeDocker) { f.actionErr = daemon })
			told("/api/containers/web/start", daemon)
			e.setDocker(func(f *fakeDocker) { f.actionErr = restarted })
			told("/api/stacks/blog/services/app/restart", restarted)
			told("/api/stacks/blog/restart", restarted)
		})
	}
}
