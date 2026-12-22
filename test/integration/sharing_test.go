//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// expectSharing waits until CrowdSec itself, in its container, reports this
// ("enabled" or "disabled"), and checks that the status says the same.
func expectSharing(t *testing.T, a *api, want string) {
	t.Helper()
	waitFor(t, "CrowdSec to report sharing as "+want, 3*time.Minute, func() error {
		out, err := exec.Command("docker", "exec", "marineris-crowdsec", "cscli", "capi", "status").CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		if !strings.Contains(string(out), "Sharing signals is "+want) {
			return fmt.Errorf("it reports: %s", out)
		}
		return nil
	})
	if st := a.must("GET", "/api/crowdsec/status", nil); st["sharing"] != (want == "enabled") || st["sharing_applied"] != true {
		t.Errorf("CrowdSec reports sharing as %s, the status says %v", want, st)
	}
}

// sharingIsChosen: the choice restarts CrowdSec's container, which runs with
// it; with new, empty volumes too, before CrowdSec has an account to send
// anything with. The Trusted addresses still apply. Part of TestStack.
func sharingIsChosen(t *testing.T, a *api, secret string) {
	t.Helper()
	expectCrowdSec(t, a, "")
	expectSharing(t, a, "enabled")
	freshStepUp(t, a, secret)
	const address = "198.51.100.77"
	trusted := fmt.Sprintf("%s/%.0f", trustedPath, a.must("POST", trustedPath, map[string]any{"address": address})["id"])
	expectTrusted(t, a, "", address+" true")
	startedAt := func() string { return docker(t, "inspect", "-f", "{{.State.StartedAt}}", "marineris-crowdsec") }

	before := startedAt()
	if r := a.must("POST", "/api/crowdsec/sharing", map[string]bool{"enabled": false}); r["sharing"] != false || r["sharing_applied"] != true {
		t.Errorf("turned off: %v", r)
	}
	if startedAt() == before {
		t.Error("CrowdSec's container was not restarted")
	}
	expectSharing(t, a, "disabled")
	expectCrowdSec(t, a, "")
	expectTrusted(t, a, "", address+" true")

	// New volumes, and only the database left to know the choice, as after a
	// restore: marineris-init writes the file before CrowdSec starts.
	folder := strings.TrimSpace(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/run/marineris"}}{{.Source}}{{end}}{{end}}`, "marineris-crowdsec"))
	compose := func(args ...string) {
		t.Helper()
		docker(t, append([]string{"compose", "-p", "marineris", "--env-file", os.Getenv("IT_ENV_FILE"), "-f", "../../deploy/compose.yml", "-f", "compose.it.yml"}, args...)...)
	}
	compose("rm", "-s", "-f", "crowdsec")
	docker(t, "volume", "rm", "marineris_crowdsec-db", "marineris_crowdsec-config")
	docker(t, "run", "--rm", "--user", "65532:65532", "--entrypoint", "rm", "-v", folder+":/shared", "marineris-caddy:"+env("IT_TAG", "dev"), "/shared/sharing")
	compose("up", "-d", "crowdsec")
	expectSharing(t, a, "disabled")
	// The first line is the choice; the account CrowdSec sends with comes later.
	logs := docker(t, "logs", "marineris-crowdsec")
	if first, _, _ := strings.Cut(logs, "\n"); first != "Marineris: sharing detected attacks: false" {
		t.Errorf("the log starts with %q", first)
	}
	if !strings.Contains(logs, "Registration to online API done") {
		t.Error("CrowdSec made no new account: the volumes were not new, and the test proves nothing")
	}
	expectCrowdSec(t, a, "")
	expectTrusted(t, a, "", address+" true")

	a.must("POST", "/api/crowdsec/sharing", map[string]bool{"enabled": true})
	expectSharing(t, a, "enabled")
	expectCrowdSec(t, a, "")
	a.must("DELETE", trusted, nil)
	expectTrusted(t, a, "")
}
