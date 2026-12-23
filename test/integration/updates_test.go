//go:build integration

package integration

import (
	"fmt"
	"os/exec"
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

// unnamedVolumes lists the volumes without a name of a container: for tests to
// delete, because "docker rm -v" leaves those taken from a former container.
func unnamedVolumes(t *testing.T, container string) (names []string) {
	t.Helper()
	for _, v := range strings.Fields(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}`, container)) {
		if len(v) == 64 {
			names = append(names, v)
		}
	}
	return names
}

// imagesAreUpdatedAndReturned gives an older image the tag of a newer one, on
// this server only: the registry then has an Update for it.
func imagesAreUpdatedAndReturned(t *testing.T, a *api) {
	const oldName, name = "busybox:1.36.1", "busybox:1.37.0"
	hadOld, had := localImage(oldName), localImage(name)
	docker(t, "pull", "-q", oldName)
	older, newer := localImage(oldName), ""
	t.Cleanup(func() {
		for _, stack := range []string{"it-update", "it-update-fails"} {
			for _, id := range strings.Fields(docker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+stack)) {
				volumes := unnamedVolumes(t, id)
				docker(t, "rm", "-f", id)
				for _, v := range volumes {
					docker(t, "volume", "rm", v)
				}
			}
			_, _, _ = a.do("DELETE", "/api/stacks/"+stack, nil)
		}
		// The computer's own images stay, under their names.
		for ref, id := range map[string]string{oldName: hadOld, name: had} {
			if id != "" {
				docker(t, "tag", id, ref)
			} else if localImage(ref) != "" {
				docker(t, "rmi", ref)
			}
		}
		for _, id := range []string{older, newer} {
			if id != "" && id != hadOld && id != had && localImage(id) != "" {
				docker(t, "rmi", id)
			}
		}
	})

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
	newer = localImage(name)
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
