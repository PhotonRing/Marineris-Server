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

// expectWeb waits until the public route answers this computer with status.
func expectWeb(t *testing.T, what string, status int) {
	t.Helper()
	if err := poll(2*time.Minute, func() error {
		if got, _, _ := edgeGet(t, "https://web."+zone+"/", nil); got != status {
			return fmt.Errorf("status %d", got)
		}
		return nil
	}); err != nil {
		crowdsecDiagnostics(t)
		t.Fatalf("%s: %v", what, err)
	}
}

// expectCrowdSec waits until the status gives this problem ("" for none).
func expectCrowdSec(t *testing.T, a *api, problem string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("the CrowdSec status %q", problem), 2*time.Minute, func() error {
		st := a.must("GET", "/api/crowdsec/status", nil)
		if st["problem"] != problem || st["answering"] != (problem == "") || st["enabled"] != true {
			return fmt.Errorf("status %v", st)
		}
		return nil
	})
}

// bansAreSeenAndLifted: a Ban made on the command line is listed, refuses the
// visitor, and a lift lets them in. Then what holds while CrowdSec is stopped,
// and after Marineris's password has changed.
func bansAreSeenAndLifted(t *testing.T, a *api) {
	t.Helper()
	expectCrowdSec(t, a, "")
	ip := clientIPSeenByCaddy(t)
	t.Logf("Caddy sees this client as %s", ip)
	ban := func(reason string) {
		docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "add", "--ip", ip, "--duration", "20m", "--reason", reason)
	}
	bans := func() string {
		_, _, raw := a.do("GET", "/api/crowdsec/bans", nil)
		return string(raw)
	}
	lift := func() {
		t.Helper()
		if r := a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": ip}); fmt.Sprint(r["still_covered_by"]) != "[]" || r["still_banned_by"] != "" {
			t.Errorf("lift: %v", r)
		}
		if got := bans(); strings.Contains(got, `"`+ip+`"`) {
			t.Errorf("listed after the lift: %s", got)
		}
	}

	ban("integration-test")
	ban("a second reason")
	for _, part := range []string{`"address":"` + ip + `"`, `"reason":"integration-test","source":"command_line"`, `"reason":"a second reason"`} {
		if got := bans(); !strings.Contains(got, part) {
			t.Errorf("the list of Bans misses %s: %s", part, got)
		}
	}
	expectWeb(t, "the Ban is not enforced", 403)
	searchFindsBans(t, a, ip)
	lift()
	expectWeb(t, "the Ban is not lifted", 200)
	if out := docker(t, "exec", "marineris-crowdsec", "cscli", "alerts", "list", "-o", "json"); !strings.Contains(out, "integration-test") {
		t.Error("the lift deleted the history")
	}

	refusedByAnotherKind(t, a, ip)

	// CrowdSec stopped: a running Caddy keeps the Bans it knows (it asks for
	// news every 15 seconds), one that restarts lets everyone through.
	ban("kept while CrowdSec is stopped")
	expectWeb(t, "the second Ban is not enforced", 403)
	docker(t, "stop", "marineris-crowdsec")
	expectCrowdSec(t, a, "crowdsec_not_answering")
	if c, body, raw := a.do("POST", "/api/crowdsec/bans/lift", map[string]string{"address": ip}); c != 503 || body["code"] != "crowdsec_not_answering" {
		t.Errorf("a lift while CrowdSec is stopped: %d %s", c, raw)
	}
	time.Sleep(20 * time.Second)
	if got, _, _ := edgeGet(t, "https://web."+zone+"/", nil); got != 403 {
		t.Errorf("a running Caddy forgot its Bans while CrowdSec is stopped: status %d", got)
	}
	docker(t, "restart", "marineris-caddy")
	expectWeb(t, "traffic does not pass while CrowdSec is stopped", 200)

	// A new password is taken when CrowdSec starts, and the Bans are back.
	path := strings.TrimSpace(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/run/secrets/machine_password"}}{{.Source}}{{end}}{{end}}`, "marineris-crowdsec"))
	const newPassword = "another-password-for-the-integration-test"
	docker(t, "run", "--rm", "--user", "65532:65532", "--entrypoint", "sh", "-v", path+":/password", "marineris-caddy:"+env("IT_TAG", "dev"),
		"-c", "printf %s "+newPassword+" > /password")
	docker(t, "start", "marineris-crowdsec")
	expectCrowdSec(t, a, "")
	expectWeb(t, "the Ban is not enforced again", 403)
	lift()
	expectWeb(t, "the Ban is not lifted after CrowdSec's restart", 200)
	for _, name := range []string{"marineris", "marineris-crowdsec"} {
		if strings.Contains(docker(t, "logs", name), newPassword) {
			t.Errorf("the log of %s holds the password", name)
		}
	}
}
