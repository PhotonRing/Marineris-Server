//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// dashboardOnCrowdSec is what the Status dashboard says of CrowdSec, "" for nothing.
func dashboardOnCrowdSec(t *testing.T, a *api) string {
	t.Helper()
	start := time.Now()
	overview := a.must("GET", "/api/overview", nil)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the Status dashboard took %s", took)
	}
	var out []string
	for _, v := range append(overview["alerts"].([]any), overview["suggestions"].([]any)...) {
		if one := v.(map[string]any); one["link"] == "/crowdsec" {
			out = append(out, fmt.Sprintf("%v: %v", one["level"], one["message"]))
		}
	}
	return strings.Join(out, "\n")
}

// expectOnDashboard waits for the rounds that open the Alert of CrowdSec, or close
// it when prefix is "".
func expectOnDashboard(t *testing.T, a *api, prefix string) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		if got = dashboardOnCrowdSec(t, a); got == prefix || prefix != "" && strings.HasPrefix(got, prefix) {
			return
		}
	}
	t.Errorf("the Status dashboard says of CrowdSec: %q, want %q", got, prefix)
}

// crowdSecStopsAndComesBack: the status and the Status dashboard follow, and a Trusted
// address added meanwhile waits, then is applied. Part of TestStack, after a
// step-up.
func crowdSecStopsAndComesBack(t *testing.T, a *api) {
	t.Helper()
	expectCrowdSec(t, a, "")
	if got := dashboardOnCrowdSec(t, a); got != "" {
		t.Errorf("while CrowdSec runs, the Status dashboard says %q", got)
	}
	docker(t, "stop", "marineris-crowdsec")
	expectCrowdSec(t, a, "crowdsec_not_answering")
	expectOnDashboard(t, a, "critical: CrowdSec does not answer.")
	const address = "203.0.113.77"
	trusted := fmt.Sprintf("%s/%.0f", trustedPath, a.must("POST", trustedPath, map[string]any{"address": address})["id"])
	expectTrusted(t, a, "crowdsec_not_answering", address+" false")
	docker(t, "start", "marineris-crowdsec")
	expectCrowdSec(t, a, "")
	expectOnDashboard(t, a, "")
	expectTrusted(t, a, "", address+" true")
	a.must("DELETE", trusted, nil)
	expectTrusted(t, a, "")
}
