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

const trustedPath = "/api/crowdsec/trusted-addresses"

// expectTrusted waits until the API lists these addresses ("address applied",
// the latest first) and this problem.
func expectTrusted(t *testing.T, a *api, problem string, want ...string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("the Trusted addresses %q", want), 2*time.Minute, func() error {
		body := a.must("GET", trustedPath, nil)
		got := []string{}
		for _, v := range body["addresses"].([]any) {
			one := v.(map[string]any)
			got = append(got, fmt.Sprintf("%v %v", one["address"], one["applied"]))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) || body["problem"] != problem {
			return fmt.Errorf("%q, problem %q", got, body["problem"])
		}
		return nil
	})
}

// allowlist returns the addresses of one of CrowdSec's allowlists.
func allowlist(t *testing.T, name string) string {
	t.Helper()
	var values []string
	for _, line := range strings.Split(docker(t, "exec", "marineris-crowdsec", "cscli", "allowlists", "inspect", name, "-o", "raw"), "\n")[1:] {
		if fields := strings.Split(line, ","); len(fields) > 2 {
			values = append(values, fields[2])
		}
	}
	return strings.Join(values, " ")
}

// trustedAddressesAreApplied: a Trusted address lifts the Ban of this client,
// who gets in and cannot be banned again until it is removed. What was added
// while CrowdSec was stopped is applied when its container is back, a new one
// included, and an allowlist made by hand is never touched. Part of TestStack,
// after a step-up.
func trustedAddressesAreApplied(t *testing.T, a *api) {
	t.Helper()
	expectCrowdSec(t, a, "")
	ip := clientIPSeenByCaddy(t)
	cscli := func(args ...string) (string, error) {
		out, err := exec.Command("docker", append([]string{"exec", "marineris-crowdsec", "cscli"}, args...)...).CombinedOutput()
		return string(out), err
	}
	mustCscli := func(args ...string) {
		t.Helper()
		if out, err := cscli(args...); err != nil {
			t.Fatalf("cscli %v: %v\n%s", args, err, out)
		}
	}
	add := func(address, note string) string {
		t.Helper()
		return fmt.Sprintf("%s/%.0f", trustedPath, a.must("POST", trustedPath, map[string]any{"address": address, "note": note})["id"])
	}
	byHand := func(when string) {
		t.Helper()
		if got := allowlist(t, "by-hand"); got != "203.0.113.5" {
			t.Errorf("%s, the allowlist made by hand holds %q", when, got)
		}
	}

	mustCscli("allowlists", "create", "by-hand", "-d", "made with cscli")
	mustCscli("allowlists", "add", "by-hand", "203.0.113.5")
	mustCscli("decisions", "add", "--ip", ip, "--duration", "20m", "--reason", "before the trust")
	expectWeb(t, "the Ban is not enforced", 403)
	client := add(ip, "$(touch /tmp/note) this computer")
	expectTrusted(t, a, "", ip+" true")
	if _, _, raw := a.do("GET", "/api/crowdsec/bans", nil); strings.Contains(string(raw), `"`+ip+`"`) {
		t.Errorf("still banned once trusted: %s", raw)
	}
	expectWeb(t, "a Trusted address does not get in", 200)
	neverBanned := func(when string) {
		t.Helper()
		if out, err := cscli("decisions", "add", "--ip", ip, "--duration", "20m"); err == nil || !strings.Contains(out, "is allowlisted") {
			t.Errorf("%s, the Trusted address can be banned: %v %s", when, err, out)
		}
	}
	neverBanned("once applied")
	byHand("once applied")

	docker(t, "stop", "marineris-crowdsec")
	ipv6 := add("2001:db8:0::7/64", "added while CrowdSec is stopped")
	expectTrusted(t, a, "crowdsec_not_answering", "2001:db8::/64 false", ip+" false")
	id := func() string { return docker(t, "inspect", "-f", "{{.Id}}", "marineris-crowdsec") }
	old := id()
	docker(t, "compose", "-p", "marineris", "--env-file", os.Getenv("IT_ENV_FILE"), "-f", "../../deploy/compose.yml", "-f", "compose.it.yml",
		"up", "-d", "--no-deps", "--force-recreate", "crowdsec")
	if id() == old {
		t.Fatal("CrowdSec's container was not recreated; the test proves nothing")
	}
	expectTrusted(t, a, "", "2001:db8::/64 true", ip+" true")
	neverBanned("after the container is recreated")
	byHand("after the container is recreated")

	a.must("DELETE", client, nil)
	waitFor(t, "the removal to reach CrowdSec", time.Minute, func() error {
		if got := allowlist(t, "marineris"); got != "2001:db8::/64" {
			return fmt.Errorf("the allowlist holds %q", got)
		}
		return nil
	})
	byHand("after a removal")
	mustCscli("decisions", "add", "--ip", ip, "--duration", "20m", "--reason", "after the trust")
	expectWeb(t, "an address no longer trusted cannot be banned", 403)
	a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": ip})
	expectWeb(t, "the Ban is not lifted", 200)

	a.must("DELETE", ipv6, nil)
	expectTrusted(t, a, "")
	mustCscli("allowlists", "delete", "by-hand")
	// CrowdSec is process 1 and collects none: the loop must leave none.
	if out := docker(t, "exec", "marineris-crowdsec", "ps", "-o", "stat,comm"); strings.Contains("\n"+out, "\nZ") {
		t.Errorf("dead processes are left in CrowdSec's container:\n%s", out)
	}
}
