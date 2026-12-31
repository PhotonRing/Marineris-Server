//go:build integration

package integration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// aShareThatIsOffIsAnAlert has the share's server off for a deployment, then while
// Docker starts again, as after a power cut: the Alert names the share each time, the
// service is left as Docker left it, and the Alert closes once it runs.
//
// The share is always unmounted before its server goes. Its name first leads to an
// address where nothing listens, then to the server, then away again while the share
// is mounted: only the next mount asks for it.
func aShareThatIsOffIsAnAlert(t *testing.T, a *api) {
	const stack, app, name = "it-share-off", "it-share-off-app", "it-nas.test"
	if os.Getenv("ISOLATED") != "1" {
		t.Skip("NOT TESTED: it restarts Docker, which only the tests' own Docker is for (docs/testing.md)")
	}
	needsShareClient(t, "nfs")
	hosts, err := os.ReadFile("/etc/hosts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile("/etc/hosts", hosts, 0o644) })
	leadsTo := func(address string) {
		t.Helper()
		// In place: the file is mounted.
		if err := os.WriteFile("/etc/hosts", []byte(strings.TrimSpace(string(hosts))+"\n"+address+" "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(6 * time.Second) // Docker keeps what it read for five seconds
	}
	// When Docker stops, this one goes on for 20 seconds, and the app, which stops at
	// once, unmounts the share meanwhile.
	server := startShareServer(t, "nfs", "it-nfs-server", 2049, "--cap-add", "SYS_ADMIN", "--cap-add", "DAC_READ_SEARCH", "--stop-signal", "SIGCONT", "--stop-timeout", "20")
	server.sh(t, "echo film > /films/film")

	leadsTo("127.0.0.1")
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: caddy:2.11-alpine
    container_name: ` + app + `
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    restart: unless-stopped
    volumes: ["films:/films"]
  other:
    image: caddy:2.11-alpine
    command: ["caddy", "respond", "--listen", ":8000", "hello"]
    restart: unless-stopped
volumes:
  films:
    driver_opts: {type: nfs, device: ":/films", o: "addr=` + name + `,nfsvers=4,soft,timeo=50,retry=0,nosuid,nodev"}
`})
	t.Cleanup(func() { a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil) })
	alert := `critical The service "app" of "` + stack + `" could not start: the Network share "` + stack + `_films" could not be mounted.`
	want := func(what, alert string) {
		t.Helper()
		waitFor(t, what, time.Minute, func() error {
			if got := strings.Join(alertsAbout(t, a, stack), "\n"); got != alert {
				return fmt.Errorf("the Alerts are %q", got)
			}
			return nil
		})
	}
	state := func(want, why string) {
		t.Helper()
		got := docker(t, "inspect", "-f", "{{.State.Status}} {{.RestartCount}} {{.State.Error}}", app)
		if !strings.HasPrefix(got, want) || !strings.Contains(got, why) {
			t.Errorf("the container is %q, want %q and %q", got, want, why)
		}
	}

	if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/deploy", nil); code != 502 {
		t.Fatalf("deployed without the share's server: HTTP %d: %s", code, raw)
	}
	want("the Alert of the deployment", alert)
	state("created 0 ", "connection refused")
	leadsTo(server.address)
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	want("its end", "")

	leadsTo("127.0.0.1")
	restartDocker(t)
	if out, err := exec.Command("grep", stack+"_films", "/proc/mounts").CombinedOutput(); err == nil {
		t.Fatalf("the share is mounted: %s", out)
	}
	waitFor(t, "Marineris to answer again", time.Minute, func() error {
		_, err := exec.Command("curl", "-fsS", "-m", "5", localURL+"/api/health").Output()
		return err
	})
	want("the Alert after Docker started again", alert)
	time.Sleep(15 * time.Second)
	want("still that one alone", alert)
	state("exited 0 ", "connection refused") // Marineris started nothing

	docker(t, "start", "it-nfs-server")
	leadsTo(strings.TrimSpace(docker(t, "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", "it-nfs-server")))
	waitFor(t, "the app to start", time.Minute, func() error {
		if code, _, raw := a.do("POST", "/api/stacks/"+stack+"/services/app/start", nil); code != 200 {
			return fmt.Errorf("HTTP %d: %s", code, raw)
		}
		return nil
	})
	if got := strings.TrimSpace(docker(t, "exec", app, "cat", "/films/film")); got != "film" {
		t.Errorf("the app reads %q", got)
	}
	want("the end of the Alert", "")
}

// restartDocker stops the Docker of the tests (test/isolated/Dockerfile), which starts
// again by itself, as when a server does. The containers of the test CA have no
// restart policy.
func restartDocker(t *testing.T) {
	t.Helper()
	pid, err := os.ReadFile("/run/docker.pid")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("kill", strings.TrimSpace(string(pid))).CombinedOutput(); err != nil {
		t.Fatalf("stopping Docker: %v %s", err, out)
	}
	waitFor(t, "Docker to start again", 2*time.Minute, func() error {
		if now, err := os.ReadFile("/run/docker.pid"); err != nil {
			return err
		} else if string(now) == string(pid) {
			return errors.New("it has not stopped yet")
		}
		return exec.Command("docker", "version").Run()
	})
	docker(t, "start", "marineris-it-pebble", "marineris-it-challtestsrv")
}
