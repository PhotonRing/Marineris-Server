//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// scanIsDetected scans the route "web" from an address CrowdSec does not take
// for one of the local network, whose traffic it ignores: the Detection names
// the address, what it did and the route, and opens on its requests. Part of TestStack, with CrowdSec on.
func scanIsDetected(t *testing.T, a *api) {
	t.Helper()
	// A documentation range, internal: Caddy's way out does not change.
	const network, scanner = "it-scanners", "198.51.100.66"
	remove := func() {
		_ = exec.Command("docker", "network", "disconnect", "-f", network, "marineris-caddy").Run()
		_ = exec.Command("docker", "network", "rm", network).Run()
	}
	remove()
	defer remove()
	crowdSecStartsBeforeTheLog(t, a)
	docker(t, "network", "create", "--internal", "--subnet", "198.51.100.0/24", network)
	docker(t, "network", "connect", network, "marineris-caddy")
	const scan = `for part in 1 2 3 4; do
		(for i in $(seq 40); do wget -q -T 5 --no-check-certificate -O /dev/null "https://$0/page-$part-$i"; done) &
	done; wait`
	docker(t, "run", "--rm", "--network", network, "--ip", scanner, "--add-host", "web."+zone+":"+addressesOf(t, "marineris-caddy")[network],
		"--entrypoint", "sh", "marineris-caddy:"+env("IT_TAG", "dev"), "-c", scan, "web."+zone)

	var list struct {
		Detections []struct {
			ID        int64  `json:"id"`
			Behaviour string `json:"behaviour"`
		} `json:"detections"`
	}
	if err := poll(time.Minute, func() error {
		_, _, raw := a.do("GET", "/api/crowdsec/detections?address="+scanner, nil)
		for _, part := range []string{`"address":"` + scanner + `"`, `"behaviour":"Went through many pages very quickly"`, `"name":"web","host":"web.` + zone + `"`, `"ban_followed":true`} {
			if !strings.Contains(string(raw), part) {
				return fmt.Errorf("no %s in %s", part, raw)
			}
		}
		return json.Unmarshal(raw, &list)
	}); err != nil {
		crowdsecDiagnostics(t)
		t.Fatalf("the Detection of a scan: %v", err)
	}
	for _, d := range list.Detections {
		status, _, raw := a.do("GET", fmt.Sprintf("/api/crowdsec/detections/%d", d.ID), nil)
		if status != 200 || !strings.Contains(string(raw), `"behaviour":"`+d.Behaviour+`"`) {
			t.Errorf("open Detection %d (%s): %d %s", d.ID, d.Behaviour, status, raw)
			continue
		}
		for _, part := range []string{`"method":"GET"`, `"host":"web.` + zone + `"`, `"path":"/page-`, `"status":"`, `"user_agent":"Wget`, `"at":"20`} {
			if !strings.Contains(string(raw), part) {
				t.Errorf("Detection %d (%s): no %s in its requests: %s", d.ID, d.Behaviour, part, raw)
			}
		}
	}
	if status, _, raw := a.do("GET", "/api/crowdsec/detections/999999999", nil); status != 404 {
		t.Errorf("a Detection that does not exist: %d %s", status, raw)
	}
	a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": scanner})
}

// crowdSecStartsBeforeTheLog is a new installation: CrowdSec is there before
// Caddy has written its first line, and must read the file once it comes.
func crowdSecStartsBeforeTheLog(t *testing.T, a *api) {
	t.Helper()
	docker(t, "exec", "marineris-caddy", "rm", "-f", "/var/log/caddy/access.log")
	docker(t, "stop", "marineris-caddy")
	docker(t, "restart", "marineris-crowdsec")
	expectCrowdSec(t, a, "")
	docker(t, "start", "marineris-caddy")
	if err := poll(time.Minute, func() error {
		_, err := servedIssuer("web." + zone)
		return err
	}); err != nil {
		t.Fatalf("Caddy after its restart: %v", err)
	}
}
