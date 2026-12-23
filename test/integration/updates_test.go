//go:build integration

package integration

import (
	"fmt"
	"net/http"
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
	return update(t, a, stack, "/api/stacks/"+stack+"/services/"+service+"/update")
}

// update asks for an Update of a stack, or of one of its services, and returns
// its result.
func update(t *testing.T, a *api, stack, path string) map[string]any {
	t.Helper()
	if code, _, raw := a.do("POST", path, nil); code != 202 {
		t.Fatalf("%s: HTTP %d: %s", path, code, raw)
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
	// Marineris deletes the images it replaces once they have no name: the
	// computer's own get another one meanwhile.
	const keptOld, kept = "marineris-it-kept:old", "marineris-it-kept:new"
	for id, ref := range map[string]string{hadOld: keptOld, had: kept} {
		if id != "" {
			docker(t, "tag", id, ref)
		}
	}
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
		for _, ref := range []string{keptOld, kept} {
			if localImage(ref) != "" {
				docker(t, "rmi", ref)
			}
		}
		for _, id := range []string{b.older, b.newer} {
			if id != "" && id != hadOld && id != had {
				removeImage(t, id)
			}
		}
	})
	docker(t, "tag", b.older, name)
	return b
}

// removeImage deletes an image, unless Marineris does it first.
func removeImage(t *testing.T, id string) {
	t.Helper()
	if out, err := exec.Command("docker", "rmi", id).CombinedOutput(); err != nil && localImage(id) != "" {
		t.Errorf("docker rmi %s: %v: %s", id, err, out)
	}
}

// replacedImagesAreDeleted updates a service twice, then returns it. What it runs
// before each Update is made here, so that no name of another image leads there.
func replacedImagesAreDeleted(t *testing.T, a *api) {
	const stack = "it-update-cleaning"
	b := anImageBehind(t, a, stack)
	// made is a new image without a name.
	made := func() string {
		t.Helper()
		from := strings.TrimSpace(docker(t, "create", b.older))
		id := strings.TrimSpace(docker(t, "commit", from))
		docker(t, "rm", from)
		t.Cleanup(func() {
			_, _, _ = a.do("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) // it may run it
			removeImage(t, id)
		})
		return id
	}
	oldest, previous, unrelated := made(), made(), made()
	runs := func(image string) {
		t.Helper()
		id := strings.TrimSpace(docker(t, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+stack))
		if got := strings.TrimSpace(docker(t, "inspect", "--format", "{{.Image}}", id)); got != image {
			t.Fatalf("the service runs %s, want %s", got, image)
		}
	}
	there := func(when string, images map[string]bool) {
		t.Helper()
		for id, want := range images {
			if !want { // right after the result is recorded
				waitFor(t, "the deletion of "+id+" "+when, 30*time.Second, func() error {
					if localImage(id) != "" {
						return fmt.Errorf("it is still there")
					}
					return nil
				})
			} else if localImage(id) == "" {
				t.Errorf("%s the image %s is gone", when, id)
			}
		}
	}

	docker(t, "tag", oldest, b.name)
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n  app:\n    image: " + b.name +
		"\n    command: [sleep, infinity]\n    stop_grace_period: 1s\n    healthcheck: {test: \"true\", interval: 1s}\n"})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	runs(oldest)
	if u := update(t, a, stack, "/api/stacks/"+stack+"/update"); u["outcome"] != "updated" {
		t.Fatalf("first update: %v", u)
	}
	b.newer = localImage(b.name)
	runs(b.newer)
	there("after one update", map[string]bool{oldest: true})

	// The registry gives nothing newer than that: the service goes back to
	// another image, as if it had been published in between.
	docker(t, "tag", previous, b.name)
	a.must("POST", "/api/stacks/"+stack+"/services/app/recreate", nil)
	runs(previous)
	if u := update(t, a, stack, "/api/stacks/"+stack+"/update"); u["outcome"] != "updated" {
		t.Fatalf("second update: %v", u)
	}
	runs(localImage(b.name))
	there("after two updates", map[string]bool{oldest: false, previous: true, unrelated: true})

	// The name goes back to the Previous image, and leaves the newer one without.
	newer := localImage(b.name)
	named := strings.Contains(docker(t, "image", "inspect", "--format", "{{.RepoTags}}", newer), "marineris-it-kept")
	if u := update(t, a, stack, "/api/stacks/"+stack+"/services/app/return"); u["outcome"] != "returned" {
		t.Fatalf("return: %v", u)
	}
	runs(previous)
	there("after the return", map[string]bool{newer: named, previous: true, unrelated: true})
}

// anOlderComposeFileIsNoticed gives the socket proxy the rules of the
// compose.yml of 0.2.7, then those of this version, and leaves Marineris alone.
func anOlderComposeFileIsNoticed(t *testing.T, a *api) {
	const stack = "it-old-compose"
	deployed := filepath.Join(os.Getenv("IT_COMPOSE_DIR"), "compose.yml")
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
		stackComposeWith(t, file, "up", "-d", "--no-deps", "socket-proxy")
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

// onlyWhatChangedIsUpdated updates whole stacks where some images changed: one
// succeeds, one returns. The service "web" answers through a route, with the
// version it runs; "beside" shares its network.
func onlyWhatChangedIsUpdated(t *testing.T, a *api) {
	const stack, fails, same = "it-update-stack", "it-update-stack-fails", "caddy:2.11-alpine"
	docker(t, "pull", "-q", same) // the registry has nothing newer for it
	b := anImageBehind(t, a, stack, fails)

	// Judged by a healthcheck, a service takes a second instead of thirty.
	const healthy = `    healthcheck: {test: "true", interval: 1s}
`
	container := func(stack, service, format string) string {
		id := strings.TrimSpace(docker(t, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+stack, "--filter", "label=com.docker.compose.service="+service))
		return strings.TrimSpace(docker(t, "inspect", "--format", format, id))
	}
	deploy := func(stack, healthcheck string) {
		t.Helper()
		docker(t, "tag", b.older, b.name)
		a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  web:
    image: ` + b.name + `
    command: ["sh", "-c", "mkdir -p /www && busybox | head -n 1 > /www/index.html && exec httpd -f -p 8000 -h /www"]
    stop_grace_period: 1s
    depends_on: [db, first]
` + healthcheck + `  beside:
    image: ` + same + `
    command: [sleep, infinity]
    stop_grace_period: 1s
    network_mode: service:web
` + healthy + `  inside:
    image: ` + same + `
    command: [sleep, infinity]
    stop_grace_period: 1s
    pid: service:web
    volumes: [/kept]
` + healthy + `  asleep:
    image: ` + same + `
    command: [sleep, infinity]
    stop_grace_period: 1s
    network_mode: service:web
  db:
    image: ` + same + `
    command: [sleep, infinity]
    stop_grace_period: 1s
  first:
    image: ` + b.name + `
    command: [sleep, infinity]
    stop_grace_period: 1s
` + healthy + `  halted:
    image: ` + b.name + `
    command: [sleep, infinity]
    stop_grace_period: 1s
`})
		a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
		a.must("POST", "/api/stacks/"+stack+"/services/halted/stop", nil)
		a.must("POST", "/api/stacks/"+stack+"/services/asleep/stop", nil)
		id := a.must("POST", "/api/routes", map[string]any{"name": stack, "host": stack + "." + zone, "kind": "container", "connect_network": true,
			"target": map[string]any{"container": stack + "-web-1", "port": 8000}, "auth": "none", "enabled": true})["id"]
		t.Cleanup(func() { a.must("DELETE", fmt.Sprintf("/api/routes/%.0f", id), nil) })
	}
	routed := func(stack, version string) {
		t.Helper()
		waitFor(t, "the route to "+stack, 3*time.Minute, func() error {
			if status, body, _ := edgeGet(t, "https://"+stack+"."+zone+"/", nil); status != 200 || !strings.Contains(body, version) {
				return fmt.Errorf("HTTP %d: %s, want %s", status, body, version)
			}
			return nil
		})
	}
	answers := func(stack, version string) {
		t.Helper()
		routed(stack, version)
		beside := container(stack, "beside", "{{.Id}}")
		if body := docker(t, "exec", beside, "wget", "-qO-", "http://127.0.0.1:8000/"); !strings.Contains(body, version) {
			t.Errorf("the service that shares the network of web reads %q", body)
		}
	}
	runs := func(stack, image string) {
		t.Helper()
		for _, service := range []string{"web", "first", "halted"} {
			if got := container(stack, service, "{{.Image}}"); got != image {
				t.Errorf("%s of %s runs %s, want %s", service, stack, got, image)
			}
		}
		if got := container(stack, "halted", "{{.State.Running}}"); got != "false" {
			t.Errorf("the stopped service of %s runs", stack)
		}
	}

	deploy(stack, healthy)
	answers(stack, "v1.36.1")
	db, beside := container(stack, "db", "{{.Id}}"), container(stack, "beside", "{{.Id}}")
	u := update(t, a, stack, "/api/stacks/"+stack+"/update")
	b.newer = localImage(b.name)
	if u["outcome"] != "updated" || fmt.Sprint(u["updated"]) != "[first web halted]" && fmt.Sprint(u["updated"]) != "[first halted web]" {
		t.Fatalf("update: %v", u)
	}
	runs(stack, b.newer)
	answers(stack, "v1.37.0")
	if container(stack, "db", "{{.Id}}") != db {
		t.Error("the service whose image did not change was recreated")
	}
	if container(stack, "beside", "{{.Id}}") == beside {
		t.Error("the service that shares the network of web was not recreated")
	}
	web := container(stack, "web", "{{.Id}}")
	if u := update(t, a, stack, "/api/stacks/"+stack+"/update"); u["outcome"] != "up_to_date" || container(stack, "web", "{{.Id}}") != web {
		t.Errorf("a second update: %v", u)
	}

	// The registry still has the newer image: nothing downloads it again.
	service := func(name string) map[string]any {
		t.Helper()
		for _, s := range a.must("GET", "/api/stacks/"+stack+"/services", nil)["services"].([]any) {
			if s := s.(map[string]any); s["name"] == name {
				return s
			}
		}
		t.Fatalf("no service %s", name)
		return nil
	}
	if p, _ := service("web")["previous_image"].(map[string]any); p["gone"] != false {
		t.Errorf("Previous image of web: %v", p)
	}
	if u := update(t, a, stack, "/api/stacks/"+stack+"/services/web/return"); u["outcome"] != "returned" || u["return"] != true {
		t.Fatalf("return: %v", u)
	}
	webKeeps := func(when string) {
		t.Helper()
		if got, tag := container(stack, "web", "{{.Image}}"), localImage(b.name); got != b.older || tag != b.older {
			t.Errorf("%s web runs %s and the tag points to %s, want the older image %s", when, got, tag, b.older)
		}
		routed(stack, "v1.36.1")
	}
	webKeeps("after the return")
	answers(stack, "v1.36.1")
	if got := container(stack, "first", "{{.Image}}"); got != b.newer {
		t.Errorf("the return of web gave first the image %s", got)
	}
	returned := service("web")
	if check, _ := returned["update_check"].(map[string]any); returned["previous_image"] != nil || check["state"] != "update_available" || check["left"] != "returned" {
		t.Errorf("after the return: %v, Previous image %v", check, returned["previous_image"])
	}
	followersKeepUp(t, a, stack, func(service, format string) string { return container(stack, service, format) },
		func() { t.Helper(); answers(stack, "v1.36.1") })
	stored := a.must("GET", "/api/stacks/"+stack, nil)
	always := strings.Replace(fmt.Sprint(stored["compose"]), "    image: "+b.name+"\n", "    image: "+b.name+"\n    pull_policy: always\n", 1)
	a.must("PUT", "/api/stacks/"+stack, map[string]any{"compose": always, "env": stored["env"]})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	webKeeps(`after "Apply changes"`)
	a.must("POST", "/api/stacks/"+stack+"/services/web/recreate", nil)
	webKeeps(`after "Recreate"`)

	deploy(fails, `    healthcheck:
      test: busybox | grep -q v1.36
      interval: 1s
      retries: 3
`)
	answers(fails, "v1.36.1")
	db = container(fails, "db", "{{.Id}}")
	if u := update(t, a, fails, "/api/stacks/"+fails+"/update"); u["outcome"] != "returned" || !strings.Contains(fmt.Sprint(u["failure"]), "web") {
		t.Fatalf("update that fails: %v", u)
	}
	runs(fails, b.older)
	answers(fails, "v1.36.1")
	if container(fails, "db", "{{.Id}}") != db {
		t.Error("the return recreated the service whose image did not change")
	}
}

// followersKeepUp recreates, restarts, and stops then starts the service
// "web" of a stack alone: "beside" shares its network and "inside" its processes.
// "asleep", which shares its network, is stopped.
func followersKeepUp(t *testing.T, a *api, stack string, container func(service, format string) string, answers func()) {
	t.Helper()
	docker(t, "exec", container("inside", "{{.Id}}"), "touch", "/kept/file")
	web := "/api/stacks/" + stack + "/services/web"
	services := []string{"beside", "inside", "asleep"}
	image := map[string]string{}
	for _, s := range services {
		image[s] = container(s, "{{.Image}}")
	}
	for _, change := range []struct {
		name     string
		replaces bool
		do       func()
	}{
		{"Recreate", true, func() { a.must("POST", web+"/recreate", nil) }},
		{"Apply changes", true, func() {
			a.must("PUT", web, map[string]any{"restart": "no", "deploy": false})
			a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
			for _, s := range []string{"asleep", "halted"} { // it starts the whole stack
				a.must("POST", "/api/stacks/"+stack+"/services/"+s+"/stop", nil)
			}
		}},
		{"Restart", false, func() { a.must("POST", web+"/restart", nil) }},
		{"Stop then Start", false, func() {
			a.must("POST", web+"/stop", nil)
			a.must("POST", web+"/start", nil)
			// It ended with web, as if someone had stopped it.
			a.must("POST", "/api/stacks/"+stack+"/services/inside/start", nil)
		}},
	} {
		before := map[string]string{}
		for _, s := range services {
			before[s] = container(s, "{{.Id}}")
		}
		change.do()
		answers()
		for _, s := range services {
			if replaced := container(s, "{{.Id}}") != before[s]; replaced != change.replaces {
				t.Errorf("after %q: %s has a new container: %v", change.name, s, replaced)
			}
			if got := container(s, "{{.Image}}"); got != image[s] {
				t.Errorf("after %q: %s runs %s, want %s", change.name, s, got, image[s])
			}
			if got := container(s, "{{.State.Running}}"); got != fmt.Sprint(s != "asleep") {
				t.Errorf("after %q: %s runs: %s", change.name, s, got)
			}
		}
		if got := docker(t, "exec", container("inside", "{{.Id}}"), "sh", "-c", "ls /kept; cat /proc/1/cmdline | tr '\\0' ' '"); !strings.Contains(got, "file") || !strings.Contains(got, "httpd") {
			t.Errorf("after %q: inside sees %q", change.name, got)
		}
	}
}

// anUpdateCutShortIsConcluded restarts Marineris while an Update watches a
// service, then kills it while another one replaces a container.
func anUpdateCutShortIsConcluded(t *testing.T, a *api) {
	const stack, killed = "it-update-cut", "it-update-killed"
	b := anImageBehind(t, a, stack, killed)
	container := func(stack, format string) string {
		id := strings.TrimSpace(docker(t, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+stack))
		return strings.TrimSpace(docker(t, "inspect", "--format", format, id))
	}
	deploy := func(stack, rest string) {
		t.Helper()
		docker(t, "tag", b.older, b.name)
		a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": "services:\n  app:\n    image: " + b.name +
			"\n    command: [sleep, infinity]\n    volumes: [/data]\n" + rest})
		a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
		docker(t, "exec", container(stack, "{{.Id}}"), "touch", "/data/kept")
	}
	// asked starts an Update, and waits for a step of it.
	asked := func(stack, step string) {
		t.Helper()
		if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/update", nil); code != 202 {
			t.Fatalf("update of %s: HTTP %d: %s", stack, code, raw)
		}
		waitFor(t, "the step "+step, 3*time.Minute, func() error {
			u, _ := a.must("GET", "/api/stacks/"+stack+"/services", nil)["update"].(map[string]any)
			if u["outcome"] != nil {
				t.Fatalf("the update of %s was over before the step %s: %v", stack, step, u)
			}
			if u["step"] != step {
				return fmt.Errorf("%v", u)
			}
			return nil
		})
	}
	// concluded waits for Marineris, then for the result of an Update.
	concluded := func(stack string) map[string]any {
		t.Helper()
		waitFor(t, "Marineris", time.Minute, func() error {
			res, err := http.Get(localURL + "/api/health")
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("HTTP %d", res.StatusCode)
			}
			return nil
		})
		var u map[string]any
		waitFor(t, "the end of the update of "+stack, 3*time.Minute, func() error {
			code, body, raw := a.do("GET", "/api/stacks/"+stack+"/services", nil)
			if code != 200 {
				return fmt.Errorf("HTTP %d: %s", code, raw)
			}
			if u, _ = body["update"].(map[string]any); u["outcome"] == nil {
				return fmt.Errorf("%v", u)
			}
			return nil
		})
		return u
	}
	check := func(stack, image string) {
		t.Helper()
		if got, tag := container(stack, "{{.Image}}"), localImage(b.name); got != image || tag != image {
			t.Errorf("%s runs %s and the tag points to %s, want %s", stack, got, tag, image)
		}
		if got := container(stack, "{{.Name}} {{.State.Running}}"); got != "/"+stack+"-app-1 true" {
			t.Errorf("the container of %s: %s", stack, got)
		}
		docker(t, "exec", container(stack, "{{.Id}}"), "test", "-e", "/data/kept")
	}

	deploy(stack, "    stop_grace_period: 1s\n")
	asked(stack, "watching")
	b.newer = localImage(b.name)
	app := container(stack, "{{.Id}}")
	docker(t, "restart", "marineris")
	if u := concluded(stack); u["outcome"] != "updated" {
		t.Errorf("restarted while the service is watched: %v", u)
	}
	check(stack, b.newer)
	if container(stack, "{{.Id}}") != app {
		t.Error("the service was replaced again")
	}

	// sleep does not end when asked to: Docker is still waiting for it.
	deploy(killed, "    stop_grace_period: 8s\n    healthcheck: {test: \"true\", interval: 1s}\n")
	asked(killed, "starting")
	time.Sleep(time.Second)
	docker(t, "kill", "marineris")
	docker(t, "start", "marineris")
	if u := concluded(killed); u["outcome"] != "returned" || !strings.Contains(fmt.Sprint(u["failure"]), "restarted") {
		t.Errorf("killed while the container is replaced: %v", u)
	}
	check(killed, b.older)
}
