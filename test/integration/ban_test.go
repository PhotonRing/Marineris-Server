//go:build integration

package integration

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// banMadeByAnAdministrator: a Ban made through the API refuses a visitor and
// no other, a lift lets them in, and what must never be banned is refused.
// This computer reaches Caddy from a private address, which cannot be banned,
// so the visitors are containers on a network of public addresses. Part of
// TestStack, with the route "web" served.
func banMadeByAnAdministrator(t *testing.T, a *api) {
	t.Helper()
	const (
		network  = "it-visitors"
		caddyIP  = "203.0.113.2"
		visitor  = "203.0.113.9"
		other    = "203.0.113.200"
		bansPath = "/api/crowdsec/bans"
	)
	expectCrowdSec(t, a, "")
	private := clientIPSeenByCaddy(t)
	image := "marineris-caddy:" + env("IT_TAG", "dev")
	docker(t, "network", "create", "--internal", "--subnet", "203.0.113.0/24", network)
	defer func() {
		_ = exec.Command("docker", "network", "disconnect", "-f", network, "marineris-caddy").Run()
		docker(t, "network", "rm", network)
	}()
	docker(t, "network", "connect", "--ip", caddyIP, network, "marineris-caddy")

	// want waits until the route answers a visitor with this status.
	want := func(what, ip, status string) {
		t.Helper()
		if err := poll(2*time.Minute, func() error {
			out, _ := exec.Command("docker", "run", "--rm", "--network", network, "--ip", ip, "--add-host", "web."+zone+":"+caddyIP,
				"--entrypoint", "wget", image, "--no-check-certificate", "-S", "-T", "10", "-O", "/dev/null", "https://web."+zone+"/").CombinedOutput()
			if !strings.Contains(string(out), "HTTP/1.1 "+status) {
				return fmt.Errorf("%s", out)
			}
			return nil
		}); err != nil {
			crowdsecDiagnostics(t)
			t.Fatalf("%s: %v", what, err)
		}
	}
	ban := func(address, reason string) {
		t.Helper()
		if r := a.must("POST", bansPath, map[string]string{"address": address, "duration": "1d", "reason": reason}); r["address"] != address {
			t.Errorf("ban of %s: %v", address, r)
		}
	}
	lift := func(address string) {
		t.Helper()
		a.must("POST", bansPath+"/lift", map[string]string{"address": address})
	}
	refused := func(address, code, names string) {
		t.Helper()
		c, body, raw := a.do("POST", bansPath, map[string]string{"address": address})
		if c != 409 || body["code"] != code || !strings.Contains(fmt.Sprint(body["error"]), names) {
			t.Errorf("a Ban of %s: %d %s, want %s", address, c, raw, code)
		}
	}

	want("before any Ban", visitor, "200")
	ban(visitor, `it's $(id) "<b>" é`)
	if _, _, raw := a.do("GET", bansPath, nil); !strings.Contains(string(raw), `"address":"`+visitor+`"`) || !strings.Contains(string(raw), `"source":"marineris"`) {
		t.Errorf("the Ban is not listed: %s", raw)
	}
	want("the banned visitor", visitor, "403")
	want("another visitor", other, "200")
	lift(visitor)
	want("the visitor once the Ban is lifted", visitor, "200")

	const half = "203.0.113.128/25"
	ban(half, "")
	want("a visitor in the banned range", other, "403")
	want("a visitor outside the banned range", visitor, "200")
	lift(half)
	want("the visitor once the range is lifted", other, "200")

	refused(private, "special_address", "private networks")
	docker(t, "exec", "marineris-crowdsec", "cscli", "allowlists", "create", "it-ban", "-d", "made with cscli")
	defer docker(t, "exec", "marineris-crowdsec", "cscli", "allowlists", "delete", "it-ban")
	docker(t, "exec", "marineris-crowdsec", "cscli", "allowlists", "add", "it-ban", visitor)
	refused("203.0.113.0/24", "trusted_elsewhere", visitor)
}
