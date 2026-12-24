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
	if got := dashboardOnCrowdSec(t, a); !strings.HasPrefix(got, "critical: CrowdSec does not answer.") {
		t.Errorf("while CrowdSec is stopped, the Status dashboard says %q", got)
	}
	const address = "203.0.113.77"
	trusted := fmt.Sprintf("%s/%.0f", trustedPath, a.must("POST", trustedPath, map[string]any{"address": address})["id"])
	expectTrusted(t, a, "crowdsec_not_answering", address+" false")
	docker(t, "start", "marineris-crowdsec")
	expectCrowdSec(t, a, "")
	if got := dashboardOnCrowdSec(t, a); got != "" {
		t.Errorf("once CrowdSec is back, the Status dashboard says %q", got)
	}
	expectTrusted(t, a, "", address+" true")
	a.must("DELETE", trusted, nil)
	expectTrusted(t, a, "")
}
