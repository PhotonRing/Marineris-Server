package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// openDetection opens the only Detection of the list.
func openDetection(t *testing.T, c *client) (d map[string]any, requests []map[string]any) {
	t.Helper()
	lines, _ := detections(t, c, "")
	if len(lines) != 1 {
		t.Fatalf("%d Detections", len(lines))
	}
	d = mustDo(t, c, "GET", fmt.Sprintf("%s/%v", detectionsPath, lines[0]["id"]), nil).Body
	for _, r := range d["requests_kept"].([]any) {
		requests = append(requests, r.(map[string]any))
	}
	delete(d, "requests_kept")
	if got, want := fmt.Sprint(d), fmt.Sprint(lines[0]); got != want {
		t.Errorf("opened: %s\nin the list: %s", got, want)
	}
	return d, requests
}

func TestAnOpenedDetectionShowsItsRequests(t *testing.T) {
	t.Parallel()
	e, bob := detectionsEnv(t)
	cs := e.crowdsec
	cs.detect(fakeDetection{ago: time.Hour, ban: true, left: time.Hour, country: "FR", of: 41, noted: []map[string]string{
		{"timestamp": "2026-12-22T22:14:49Z", "http_verb": "GET", "target_fqdn": "app.example.com", "http_path": "/a?x=%2e&y=1", "http_status": "404", "http_user_agent": "curl/8"},
		{"timestamp": "yesterday", "http_verb": "POST", "target_fqdn": "app.example.com"},
		{"log_type": "not a request"},
	}})
	if n := cs.called("GET /v1/alerts/"); n != 0 {
		t.Fatalf("%d alerts read before one is opened", n)
	}
	if lines, _ := detections(t, bob, ""); strings.Contains(fmt.Sprint(lines), "curl/8") {
		t.Errorf("the list holds the requests: %v", lines)
	}
	d, requests := openDetection(t, bob)
	if d["requests"] != 41.0 || d["ban_followed"] != true {
		t.Errorf("opened: %v", d)
	}
	got, _ := json.Marshal(requests)
	want := `[{"at":"2026-12-22T22:14:49Z","host":"app.example.com","method":"GET","path":"/a?x=%2e\u0026y=1","status":"404","user_agent":"curl/8"},` +
		`{"at":null,"host":"app.example.com","method":"POST","path":"","status":"","user_agent":""}]`
	if string(got) != want {
		t.Errorf("requests:\n%s\nwant\n%s", got, want)
	}
}

func TestADetectionThatCannotBeOpenedSaysWhy(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	cs.detect(fakeDetection{})
	lines, _ := detections(t, bob, "")
	path := fmt.Sprintf("%s/%v", detectionsPath, lines[0]["id"])

	cs.set(func(f *fakeCrowdSec) { f.down = true })
	if r := bob.do("GET", path, nil); r.Status != 503 || r.code() != "crowdsec_not_answering" {
		t.Errorf("CrowdSec stopped: %d %s", r.Status, r.Raw)
	}
	cs.set(func(f *fakeCrowdSec) { f.down, f.alerts = false, nil })
	gone := func(what, path string) {
		t.Helper()
		if r := bob.do("GET", path, nil); r.Status != 404 || r.code() != "not_found" || !strings.Contains(string(r.Raw), "no longer") {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	gone("gone since", path)
	if r := bob.do("GET", detectionsPath+"/x", nil); r.Status/100 != 4 {
		t.Errorf("not a number: %d %s", r.Status, r.Raw)
	}
	// Neither a manual Ban nor a downloaded list is a Detection.
	for _, origin := range []string{"cscli", "CAPI", "lists"} {
		cs.add(0, fakeBan{value: "192.0.2.1", origin: origin, left: time.Hour})
		cs.set(func(f *fakeCrowdSec) { path = fmt.Sprintf("%s/%d", detectionsPath, f.alerts[len(f.alerts)-1].id) })
		gone(origin, path)
	}
}

func TestWhatAnAttackerWritesInARequestIsPlainText(t *testing.T) {
	t.Parallel()
	e, bob := detectionsEnv(t)
	limits := map[string]int{"method": 20, "host": 100, "path": 300, "status": 20, "user_agent": 300}
	for text, shown := range map[string]string{
		"a\u202eb\x00\x1b[31m\n\u200b\u0301": `a\u202eb\x00\x1b[31m\n\u200b\u0301`,
		`<img src=x onerror=alert(1)>`:       `<img src=x onerror=alert(1)>`,
		"https://evil.example/":              "https://evil.example/",
		strings.Repeat("\u202e", 5000):       strings.Repeat(`\u202e`, 50) + "…",
	} {
		e.crowdsec.set(func(f *fakeCrowdSec) { f.alerts = nil })
		e.srv.detections = newDetectionCache()
		e.crowdsec.detect(fakeDetection{noted: []map[string]string{{
			"timestamp": text, "http_verb": text, "target_fqdn": text, "http_path": text, "http_status": text, "http_user_agent": text}}})
		_, requests := openDetection(t, bob)
		for field, limit := range limits {
			got := requests[0][field].(string)
			if len([]rune(got)) > limit+1 || strings.ContainsFunc(got, hidden) {
				t.Errorf("%s of %.40q shown as %q", field, text, got)
			}
		}
		if got := requests[0]["path"]; got != shown {
			t.Errorf("path %.40q shown as %q, want %q", text, got, shown)
		}
		if requests[0]["at"] != nil {
			t.Errorf("time of %.40q: %v", text, requests[0]["at"])
		}
	}
}

func TestOnlyAdministratorsOpenADetection(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	e.crowdsec.detect(fakeDetection{})
	if r := e.signedIn("carol").do("GET", detectionsPath+"/1", nil); r.Status != 403 || e.crowdsec.called("") != 0 {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
	openDetection(t, e.autheliaClient(testUser))
}
