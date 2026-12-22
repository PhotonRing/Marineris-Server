//go:build integration

package integration

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// scanIsDetected scans the route "web" from an address CrowdSec does not take
// for one of the local network, whose traffic it ignores: the Detection names
// the address, what it did and the route. Part of TestStack, with CrowdSec on.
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
	docker(t, "network", "create", "--internal", "--subnet", "198.51.100.0/24", network)
	docker(t, "network", "connect", network, "marineris-caddy")
	const scan = `for part in 1 2 3 4; do
		(for i in $(seq 40); do wget -q -T 5 --no-check-certificate -O /dev/null "https://$0/page-$part-$i"; done) &
	done; wait`
	docker(t, "run", "--rm", "--network", network, "--ip", scanner, "--add-host", "web."+zone+":"+addressesOf(t, "marineris-caddy")[network],
		"--entrypoint", "sh", "marineris-caddy:"+env("IT_TAG", "dev"), "-c", scan, "web."+zone)

	if err := poll(time.Minute, func() error {
		_, _, raw := a.do("GET", "/api/crowdsec/detections?address="+scanner, nil)
		for _, part := range []string{`"address":"` + scanner + `"`, `"behaviour":"Went through many pages very quickly"`, `"name":"web","host":"web.` + zone + `"`, `"ban_followed":true`} {
			if !strings.Contains(string(raw), part) {
				return fmt.Errorf("no %s in %s", part, raw)
			}
		}
		return nil
	}); err != nil {
		crowdsecDiagnostics(t)
		t.Fatalf("the Detection of a scan: %v", err)
	}
	a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": scanner})
}
