//go:build integration

package integration

import (
	"testing"
)

// crowdSecIsTurnedOffAndOn: off, a banned visitor passes and the Ban stays
// listed; on again, they are refused. Part of TestStack, with CrowdSec on and
// the route "web" served.
func crowdSecIsTurnedOffAndOn(t *testing.T, a *api) {
	t.Helper()
	ip := clientIPSeenByCaddy(t)
	docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "add", "--ip", ip, "--duration", "10m", "--reason", "switch-test")
	expectWeb(t, "the Ban is not enforced", 403)

	a.must("POST", "/api/crowdsec/disable", nil)
	expectWeb(t, "the Ban is enforced while CrowdSec is off", 200)
	if st := a.must("GET", "/api/crowdsec/status", nil); st["enabled"] != false || st["answering"] != true {
		t.Errorf("status while CrowdSec is off: %v", st)
	}
	a.must("POST", "/api/crowdsec/enable", nil)
	expectWeb(t, "the Ban is not enforced again", 403)

	// Lifted through the API: this fails when the Ban is no longer listed.
	a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": ip})
	expectWeb(t, "the Ban is not lifted", 200)
}
