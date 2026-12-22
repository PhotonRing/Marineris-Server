//go:build integration

package integration

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

// searchFindsBans: the search finds the Ban of ip and one of a range around
// another address, with the bouncer key, and the Community list is counted.
func searchFindsBans(t *testing.T, a *api, ip string) {
	t.Helper()
	docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "add", "--range", "198.51.100.77/24", "--duration", "5m", "--reason", "a range")
	defer docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "delete", "--range", "198.51.100.0/24")
	asked := []string{ip, "198.51.100.7", "::ffff:198.51.100.7"}
	want := []string{`"by":"server","address":"` + ip + `"`, `"by":"server","address":"198.51.100.0/24"`, `"address":"198.51.100.0/24"`}
	if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() {
		asked, want = append(asked, "::ffff:"+ip), append(want, want[0])
	}
	for i, address := range asked {
		if c, body, raw := a.do("GET", "/api/crowdsec/bans/search?address="+address, nil); c != 200 || body["banned"] != true || !strings.Contains(string(raw), want[i]) {
			t.Errorf("search for %s: %d %s", address, c, raw)
		}
	}
	// 192.0.2.0/24 is for documentation: no list bans it.
	if c, body, raw := a.do("GET", "/api/crowdsec/bans/search?address=192.0.2.1", nil); c != 200 || body["banned"] != false {
		t.Errorf("search for an address without a Ban: %d %s", c, raw)
	}
	if st := a.must("GET", "/api/crowdsec/status", nil); st["community_count"] == nil {
		t.Error("the Community list is not counted")
	} else {
		t.Log("the Community list bans", fmt.Sprint(st["community_count"]), "addresses")
	}
}

// refusedByAnotherKind: a decision that is no Ban refuses the visitor all the
// same, and the search says so; the list of Bans leaves it out.
func refusedByAnotherKind(t *testing.T, a *api, ip string) {
	t.Helper()
	docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "add", "--ip", ip, "--duration", "20m", "--type", "captcha", "--reason", "a captcha")
	expectWeb(t, "a captcha decision is not enforced", 403)
	if c, body, raw := a.do("GET", "/api/crowdsec/bans/search?address="+ip, nil); c != 200 || body["banned"] != true || !strings.Contains(string(raw), `"by":"other","address":"`+ip+`"`) {
		t.Errorf("search under a captcha decision: %d %s", c, raw)
	}
	if _, _, raw := a.do("GET", "/api/crowdsec/bans", nil); strings.Contains(string(raw), `"`+ip+`"`) {
		t.Errorf("the list of Bans holds a captcha: %s", raw)
	}
	docker(t, "exec", "marineris-crowdsec", "cscli", "decisions", "delete", "--ip", ip)
	expectWeb(t, "the captcha decision is not lifted", 200)
}
