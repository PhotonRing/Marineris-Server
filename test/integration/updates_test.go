//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// updateService makes an Update of a service and returns its result.
func updateService(t *testing.T, a *api, stack, service string) map[string]any {
	t.Helper()
	if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/services/"+service+"/update", nil); code != 202 {
		t.Fatalf("update of %s/%s: HTTP %d: %s", stack, service, code, raw)
	}
	var update map[string]any
	waitFor(t, "the end of the update of "+stack, 5*time.Minute, func() error {
		update, _ = a.must("GET", "/api/stacks/"+stack+"/services", nil)["update"].(map[string]any)
		if update["outcome"] == nil {
			return fmt.Errorf("%v", update)
		}
		return nil
	})
	return update
}

// localImage is the ID of the image a name points to, "" without one.
func localImage(name string) string {
	out, err := exec.Command("docker", "image", "inspect", "--format", "{{.Id}}", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// behind is an image whose tag points to an older one on this server only: the
// registry then has an Update for it.
type behind struct {
	name, older string
	// newer is the one downloaded by a test, if it did.
	newer string
}

// anImageBehind makes one, for stacks that are deleted at the end with what was
// downloaded.
func anImageBehind(t *testing.T, a *api, stacks ...string) *behind {
	const oldName, name = "busybox:1.36.1", "busybox:1.37.0"
	hadOld, had := localImage(oldName), localImage(name)
	docker(t, "pull", "-q", oldName)
	b := &behind{name: name, older: localImage(oldName)}
	t.Cleanup(func() {
		for _, stack := range stacks {
			_, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
			for _, id := range strings.Fields(docker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+stack)) {
				docker(t, "rm", "-f", "-v", id)
			}
		}
		// The computer's own images stay, under their names.
		for ref, id := range map[string]string{oldName: hadOld, name: had} {
			if id != "" {
				docker(t, "tag", id, ref)
			} else if localImage(ref) != "" {
				docker(t, "rmi", ref)
			}
		}
		for _, id := range []string{b.older, b.newer} {
			if id != "" && id != hadOld && id != had && localImage(id) != "" {
				docker(t, "rmi", id)
			}
		}
	})
	docker(t, "tag", b.older, name)
	return b
}

// anOlderComposeFileIsNoticed gives the socket proxy the rules of the
// compose.yml of 0.2.7, then those of this version, and leaves Marineris alone.
func anOlderComposeFileIsNoticed(t *testing.T, a *api) {
	const stack, deployed = "it-old-compose", "../../deploy/compose.yml"
	file, err := os.ReadFile(deployed)
	if err != nil {
		t.Fatal(err)
	}
	text := string(file)
	for now, before := range map[string]string{
		"|images/create|images/sha256:[a-f0-9]{64}/tag)'":                              "|images/create)'",
		"/((containers|networks|volumes)/[a-zA-Z0-9_.-]+|images/sha256:[a-f0-9]{64})'": "/(containers|networks|volumes)/[a-zA-Z0-9_.-]+'",
	} {
		if strings.Count(text, now) != 1 {
			t.Fatalf("compose.yml does not hold %q once: the test proves nothing", now)
		}
		text = strings.Replace(text, now, before, 1)
	}
	old := filepath.Join(t.TempDir(), "compose.yml")
	if err := os.WriteFile(old, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	proxyFrom := func(t *testing.T, file string) {
		t.Helper()
		docker(t, "compose", "-p", "marineris", "--project-directory", "../../deploy", "--env-file", os.Getenv("IT_ENV_FILE"), "-f", file, "-f", "compose.it.yml",
			"up", "-d", "--no-deps", "socket-proxy")
	}
	said := func(problem string) error {
		if now := a.must("GET", "/api/stacks/"+stack+"/services", nil)["update_problem"]; fmt.Sprint(now) != problem {
			return fmt.Errorf("the page of the stack says %v, want %s", now, problem)
		}
		return nil
	}
	marineris := docker(t, "inspect", "-f", "{{.Id}} {{.State.StartedAt}}", "marineris")

	b := anImageBehind(t, a, stack)
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n  app:\n    image: " + b.name + "\n    command: [sleep, infinity]\n    stop_grace_period: 1s\n"})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)

	t.Cleanup(func() { proxyFrom(t, deployed) })
	proxyFrom(t, old)
	// Marineris may know already that the file was the right one: an Update asks.
	waitFor(t, "the refusal of an update", time.Minute, func() error {
		code, _, raw := a.do("POST", "/api/stacks/"+stack+"/services/app/update", nil)
		if code != 409 || !strings.Contains(string(raw), "old_compose") {
			if code == 202 {
				t.Fatal("an update has started with the older compose.yml")
			}
			return fmt.Errorf("HTTP %d: %s", code, raw)
		}
		return nil
	})
	if err := said("old_compose"); err != nil {
		t.Error(err)
	}
	if now := localImage(b.name); now != b.older {
		t.Errorf("the refused update downloaded %s", now)
	}

	proxyFrom(t, deployed)
	waitFor(t, "the new compose.yml to be noticed", time.Minute, func() error { return said("<nil>") })
	if u := updateService(t, a, stack, "app"); u["outcome"] != "updated" {
		t.Errorf("update with the new file: %v", u)
	}
	b.newer = localImage(b.name)
	if now := docker(t, "inspect", "-f", "{{.Id}} {{.State.StartedAt}}", "marineris"); now != marineris {
		t.Error("Marineris was restarted; the test proves nothing")
	}
}

// imagesAreUpdatedAndReturned makes an Update that succeeds, and one that fails.
func imagesAreUpdatedAndReturned(t *testing.T, a *api) {
	b := anImageBehind(t, a, "it-update", "it-update-fails")
	older, name := b.older, b.name

	containerOf := func(stack, service string) string {
		return strings.TrimSpace(docker(t, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+stack, "--filter", "label=com.docker.compose.service="+service))
	}
	runs := func(stack, service string) string {
		return strings.TrimSpace(docker(t, "inspect", "--format", "{{.Image}}", containerOf(stack, service)))
	}
	deploy := func(stack, app string) {
		docker(t, "tag", older, name)
		a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: ` + name + `
    command: [sleep, infinity]
    stop_grace_period: 1s
    volumes: [/data]
    depends_on: [other]
` + app + `  other:
    image: ` + name + `
    command: [sleep, infinity]
    stop_grace_period: 1s
`})
		a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
		if got := runs(stack, "app"); got != older {
			t.Fatalf("%s runs %s before the update, want the older image %s", stack, got, older)
		}
	}

	deploy("it-update", "")
	docker(t, "exec", containerOf("it-update", "app"), "touch", "/data/kept")
	other := containerOf("it-update", "other")
	if u := updateService(t, a, "it-update", "app"); u["outcome"] != "updated" {
		t.Fatalf("update: %v", u)
	}
	newer := localImage(name)
	b.newer = newer
	if newer == older || runs("it-update", "app") != newer {
		t.Fatalf("after the update the app runs %s; the tag points to %s, the older image is %s", runs("it-update", "app"), newer, older)
	}
	docker(t, "exec", containerOf("it-update", "app"), "test", "-e", "/data/kept")
	if containerOf("it-update", "other") != other {
		t.Error("the service it depends on was recreated")
	}

	deploy("it-update-fails", `    healthcheck:
      test: busybox | grep -q v1.36
      interval: 1s
      retries: 3
`)
	u := updateService(t, a, "it-update-fails", "app")
	if u["outcome"] != "returned" || !strings.Contains(fmt.Sprint(u["failure"]), "healthcheck") {
		t.Fatalf("update that fails: %v", u)
	}
	check := func(when string) {
		t.Helper()
		if got, tag := runs("it-update-fails", "app"), localImage(name); got != older || tag != older {
			t.Fatalf("%s: the app runs %s and the tag points to %s, want the older image %s", when, got, tag, older)
		}
	}
	check("after the return")
	a.must("POST", "/api/stacks/it-update-fails/services/app/recreate", nil)
	check(`after "Recreate"`)
	a.must("POST", "/api/stacks/it-update-fails/deploy", nil)
	check(`after "Apply changes"`)
}
