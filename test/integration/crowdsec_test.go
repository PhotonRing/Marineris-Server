//go:build integration

package integration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// withCrowdSec tells whether the CrowdSec part of the suite runs: it does,
// unless IT_CROWDSEC=0 (its first start downloads its rules).
func withCrowdSec() bool { return os.Getenv("IT_CROWDSEC") != "0" }

// addressesOf returns a container's address on each of its networks.
func addressesOf(t *testing.T, name string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, line := range strings.Fields(docker(t, "inspect", "-f", `{{range $n, $e := .NetworkSettings.Networks}}{{$n}}={{$e.IPAddress}} {{end}}`, name)) {
		network, ip, _ := strings.Cut(line, "=")
		out[network] = ip
	}
	return out
}

// answering returns which of the URLs answer a container's network, all asked
// at once, with a header claiming to be the Owner.
func answering(t *testing.T, container string, urls ...string) []string {
	t.Helper()
	const script = `for u in "$@"; do
		(wget -q -S -O /dev/null -T 4 -t 1 --header "Remote-User: admin" "$u" 2>&1 | grep -q "HTTP/1.1" && echo "$u") &
	done; wait`
	args := append([]string{"run", "--rm", "--network", "container:" + container, "--entrypoint", "sh", "marineris-caddy:" + env("IT_TAG", "dev"),
		"-c", script, "sh"}, urls...)
	return strings.Fields(docker(t, args...))
}

// checkListenersRefuseCrowdSec: whatever CrowdSec's container tries, it gets
// no answer from Marineris, on either listener and at any of its addresses.
func checkListenersRefuseCrowdSec(t *testing.T) {
	t.Helper()
	hosts := []string{"marineris", "marineris-crowdsec-side"}
	for _, ip := range addressesOf(t, "marineris") {
		hosts = append(hosts, ip)
	}
	const own = "http://127.0.0.1:8080/health" // CrowdSec's own API
	urls := []string{own}
	for _, host := range hosts {
		urls = append(urls, "http://"+host+":8080/api/health", "http://"+host+":8081/api/health")
	}
	if got := answering(t, "marineris-crowdsec", urls...); !slices.Equal(got, []string{own}) {
		t.Errorf("CrowdSec's container gets answers from %v, want only its own API", got)
	}
	// Caddy is on that network too, and reaches Marineris through another.
	const ui = "http://marineris-ui:8080/api/health"
	if got := answering(t, "marineris-caddy", ui, "http://marineris-crowdsec-side:8080/api/health"); !slices.Equal(got, []string{ui}) {
		t.Errorf("Caddy gets answers from %v, want only %s", got, ui)
	}
}

func TestCrowdSecCannotReachTheListeners(t *testing.T) {
	if !withCrowdSec() {
		t.Skip("IT_CROWDSEC=0")
	}
	waitFor(t, "CrowdSec's own API", 5*time.Minute, func() error {
		if len(answering(t, "marineris-crowdsec", "http://127.0.0.1:8080/health")) == 0 {
			return errors.New("no answer")
		}
		return nil
	})
	checkListenersRefuseCrowdSec(t)
	if t.Failed() {
		return
	}

	// Docker gives Marineris another address on that network.
	const network = "marineris_crowdsec"
	before := addressesOf(t, "marineris")[network]
	docker(t, "network", "disconnect", network, "marineris")
	for i := range 8 {
		placeholder := fmt.Sprintf("it-takes-address-%d", i)
		docker(t, "run", "-d", "--rm", "--name", placeholder, "--network", network, "--entrypoint", "sleep", "marineris-caddy:"+env("IT_TAG", "dev"), "600")
		defer func() { _ = exec.Command("docker", "rm", "-f", placeholder).Run() }()
		if addressesOf(t, placeholder)[network] == before {
			break
		}
	}
	docker(t, "network", "connect", "--alias", "marineris-crowdsec-side", "--alias", "marineris", network, "marineris")
	if after := addressesOf(t, "marineris")[network]; after == before || after == "" {
		t.Fatalf("Marineris still has the address %q", after)
	}
	checkListenersRefuseCrowdSec(t)
	waitFor(t, "the local listener, from the host", 30*time.Second, func() error {
		if code, _, _ := (&api{t: t}).do("GET", "/api/health", nil); code != 200 {
			return fmt.Errorf("HTTP %d", code)
		}
		return nil
	})
}
