package api

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const detectionsPath = "/api/crowdsec/detections"

// fakeDetection is an alert CrowdSec raised itself: of http-probing, from
// 198.51.100.7, unless said otherwise.
type fakeDetection struct {
	ago                               time.Duration
	scenario, value, country, network string
	// requests are "host path".
	requests []string
	// ban adds a ban, which ends in left (or did).
	ban  bool
	left time.Duration
	kind string
	// noted are the requests, with all that CrowdSec notes of each, instead of
	// requests; of is how many there were.
	noted []map[string]string
	of    int
}

func (f *fakeCrowdSec) detect(ds ...fakeDetection) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range ds {
		f.lastID++
		a := &fakeAlert{id: f.lastID, machine: "localhost", created: time.Now().Add(-d.ago), scenario: or(d.scenario, "crowdsecurity/http-probing"),
			kind: or(d.kind, "crowdsec"), count: len(d.requests),
			source: map[string]any{"scope": "Ip", "value": or(d.value, "198.51.100.7"), "cn": d.country, "as_name": d.network}}
		for _, r := range d.requests {
			host, path, _ := strings.Cut(r, " ")
			a.events = append(a.events, map[string]any{"timestamp": "2026-12-22 22:14:49 +0000 UTC", "meta": []any{
				map[string]string{"key": "http_path", "value": path}, map[string]string{"key": "target_fqdn", "value": host}}})
		}
		for _, noted := range d.noted {
			meta := []any{}
			for key, value := range noted {
				meta = append(meta, map[string]string{"key": key, "value": value})
			}
			a.events = append(a.events, map[string]any{"timestamp": "2026-12-22 22:14:49 +0000 UTC", "meta": meta})
		}
		a.count = max(a.count, d.of, len(d.noted))
		if d.ban {
			f.lastID++
			a.decisions = []*fakeDecision{{id: f.lastID, origin: "crowdsec", kind: "ban", scope: "Ip", value: a.source["value"].(string),
				scenario: a.scenario, until: time.Now().Add(d.left)}}
		}
		f.alerts = append(f.alerts, a)
	}
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

// detections returns a page of the list; query is "address=…&route=…&page=…".
func detections(t *testing.T, c *client, query string) (lines []map[string]any, body map[string]any) {
	t.Helper()
	body = mustDo(t, c, "GET", detectionsPath+"?"+query, nil).Body
	for _, d := range body["detections"].([]any) {
		lines = append(lines, d.(map[string]any))
	}
	return lines, body
}

// aimed writes the targets of a line: "name@address" for a route.
func aimed(d map[string]any) string {
	var out []string
	for _, v := range d["targets"].([]any) {
		to := v.(map[string]any)
		if to["route_id"] == nil {
			out = append(out, to["host"].(string))
			continue
		}
		out = append(out, fmt.Sprintf("%s@%s", to["name"], to["host"]))
	}
	return strings.Join(out, " ")
}

// detectionsEnv is crowdsecEnv with the domain example.com.
func detectionsEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e, bob := crowdsecEnv(t)
	if err := e.store.CreateDomain(context.Background(), &store.Domain{Name: "example.com"}); err != nil {
		t.Fatal(err)
	}
	return e, bob
}

// asksAgain makes the next list ask CrowdSec, however soon it comes.
func (e *env) asksAgain() { e.srv.detections.fresh = 0 }

func TestDetectionsSayWhatHappenedAndWhere(t *testing.T) {
	t.Parallel()
	e, bob := detectionsEnv(t)
	e.asksAgain()
	if r := mustDo(t, bob, "GET", detectionsPath, nil); !strings.Contains(string(r.Raw), `"detections":[]`) || r.Body["total"] != 0.0 {
		t.Fatalf("without a Detection: %s", r.Raw)
	}
	app := mustDo(t, bob, "POST", "/api/routes", routeTo("app", "spa", map[string]any{"folder": "app"})).Body["id"]
	docs := routeTo("docs", "spa", map[string]any{"folder": "docs"})
	docs["host"], docs["path_prefix"], docs["enabled"] = "app.example.com", "/docs", false
	mustDo(t, bob, "POST", "/api/routes", docs)

	cs := e.crowdsec
	cs.detect(
		fakeDetection{ago: 8 * time.Hour, requests: []string{"app.example.com /a?x=/docs", "APP.example.com.:443 /b"}, ban: true, left: -4 * time.Hour,
			country: "FR", network: "Example Telecom"},
		fakeDetection{ago: 7 * time.Hour, value: "::ffff:198.51.100.8", scenario: "someone/their-own", requests: []string{"app.example.com /DOCS/%2e./docs/x", "app.example.com /docsother"}},
		fakeDetection{ago: 6 * time.Hour, value: "2001:DB8::7", scenario: "crowdsecurity/http-sensitive-files", ban: true, left: time.Hour,
			requests: []string{"192.0.2.10 /.env", "old.example.com /.env", "a.example.com /", "b.example.com /"}},
		fakeDetection{ago: 5 * time.Hour, scenario: "crowdsecurity/ssh-bf"},
	)
	// None of these is a Detection.
	cs.add(time.Hour, fakeBan{value: "192.0.2.1", reason: "by hand", origin: "cscli", left: time.Hour})
	cs.add(time.Hour, fakeBan{value: "192.0.2.2", reason: "by hand", origin: "cscli", machine: "marineris", left: time.Hour})
	cs.add(time.Hour, fakeBan{value: "192.0.2.3", reason: "community", origin: "CAPI", left: time.Hour})
	cs.add(time.Hour, fakeBan{value: "192.0.2.4", reason: "list", origin: "lists", left: time.Hour})
	cs.detect(fakeDetection{value: "192.0.2.5", kind: "cscli"})

	var got []string
	lines, body := detections(t, bob, "")
	for _, d := range lines {
		at, err := time.Parse(time.RFC3339, d["at"].(string))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%dh %s [%s %s] %s | %s (%v) | ban=%v requests=%v", int(time.Since(at).Round(time.Hour).Hours()), d["address"], d["country"], d["network"],
			d["behaviour"], aimed(d), d["target_count"], d["ban_followed"], d["requests"]))
	}
	want := `5h 198.51.100.7 [ ] Tried many passwords (SSH) |  (0) | ban=false requests=0
6h 2001:db8::7 [ ] Looked for files that should stay private | 192.0.2.10 old.example.com a.example.com (4) | ban=true requests=4
7h 198.51.100.8 [ ] someone/their-own | docs@app.example.com/docs app@app.example.com (2) | ban=false requests=2
8h 198.51.100.7 [FR Example Telecom] Tried many addresses that do not exist | app@app.example.com (1) | ban=true requests=2`
	if g := strings.Join(got, "\n"); g != want {
		t.Errorf("got\n%s\nwant\n%s", g, want)
	}
	if body["total"] != 4.0 || body["page"] != 1.0 || body["pages"] != 1.0 {
		t.Errorf("count: %v", body)
	}

	for query, want := range map[string]int{
		"address=198.51.100.7":                            2,
		"address=+198.51.100.0/24+":                       3,
		"address=::ffff:198.51.100.8":                     1,
		"address=2001:db8::/32":                           1,
		"address=203.0.113.1":                             0,
		fmt.Sprintf("route=%v", app):                      2,
		fmt.Sprintf("route=%v&address=198.51.100.8", app): 1,
	} {
		if lines, body := detections(t, bob, query); len(lines) != want || body["total"] != float64(want) {
			t.Errorf("%s: %d Detections, total %v, want %d", query, len(lines), body["total"], want)
		}
	}
	for query, field := range map[string]string{"address=198.51": "address", "route=999": "route", "route=x": "route", "page=0": "page", "page=x": "page"} {
		if r := bob.do("GET", detectionsPath+"?"+query, nil); r.Status != 400 || !strings.HasPrefix(fmt.Sprint(r.Body["error"]), field+": ") {
			t.Errorf("%s: %d %s", query, r.Status, r.Raw)
		}
	}

	// Lifted since: a Ban did follow. Off: Detections stay visible.
	if r := lift(bob, "2001:db8::7"); r.Status != 200 {
		t.Fatalf("lift: %s", r.Raw)
	}
	e.setCrowdSec(false)
	if lines, _ := detections(t, bob, "address=2001:db8::7"); len(lines) != 1 || lines[0]["ban_followed"] != true {
		t.Errorf("after the lift, CrowdSec off: %v", lines)
	}
}

func TestEveryScenarioInstalledHasPlainWords(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	raw, err := os.ReadFile("testdata/crowdsec_scenarios.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(raw))
	for _, name := range names {
		e.crowdsec.detect(fakeDetection{scenario: name})
	}
	lines, _ := detections(t, bob, "")
	second, _ := detections(t, bob, "page=2")
	lines = append(lines, second...)
	if len(lines) != len(names) {
		t.Fatalf("%d Detections of %d", len(lines), len(names))
	}
	for _, d := range lines {
		if words := d["behaviour"].(string); strings.Contains(words, "/") || !strings.Contains(words, " ") {
			t.Errorf("no plain words for %s", words)
		}
	}
}

func TestDetectionsArePagedWithoutAskingForAllAgain(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	cs := e.crowdsec
	const asked = "GET /v1/alerts"
	var all []fakeDetection
	for i := range 5000 {
		// Oldest first, 700 of them within one second.
		ago := time.Duration(5000-i) * time.Minute
		if i >= 2000 && i < 2700 {
			ago = 3000 * time.Minute
		}
		all = append(all, fakeDetection{ago: ago, value: fmt.Sprintf("10.0.%d.%d", i/256, i%256), requests: []string{"app.example.com /"}})
	}
	cs.detect(all...)

	seen := map[any]bool{}
	pages := func() {
		t.Helper()
		clear(seen)
		for page := 1; page <= 100; page++ {
			lines, body := detections(t, bob, fmt.Sprintf("page=%d", page))
			if len(lines) != 50 || body["total"] != 5000.0 || body["pages"] != 100.0 {
				t.Fatalf("page %d: %d lines, total %v, pages %v", page, len(lines), body["total"], body["pages"])
			}
			for _, d := range lines {
				seen[d["address"]] = true
			}
		}
		if len(seen) != 5000 {
			t.Errorf("%d different Detections of 5000", len(seen))
		}
	}
	e.srv.detections.fresh = time.Hour
	pages()
	whole := cs.called(asked)
	if whole > 40 {
		t.Errorf("%d calls to read 5000 alerts", whole)
	}
	if lines, body := detections(t, bob, "page=101"); len(lines) != 50 || body["page"] != 100.0 {
		t.Errorf("after the last page: %d lines, page %v", len(lines), body["page"])
	}
	if n := cs.called(asked); n != whole {
		t.Errorf("%d more calls for the pages that follow", n-whole)
	}

	// Later, only what is new is asked for, and what is over 5000 is gone.
	e.asksAgain()
	cs.detect(fakeDetection{value: "192.0.2.9"})
	lines, body := detections(t, bob, "")
	if lines[0]["address"] != "192.0.2.9" || lines[1]["address"] != "10.0.19.135" || body["total"] != 5000.0 {
		t.Errorf("a new Detection: first %v, then %v, total %v", lines[0]["address"], lines[1]["address"], body["total"])
	}
	if n := cs.called(asked) - whole; n != 1 {
		t.Errorf("%d calls for one new Detection", n)
	}
}

func TestDetectionsOfTheLastDayAreCountedOverAllPages(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	if _, body := detections(t, bob, ""); body["last_day"] != 0.0 {
		t.Errorf("without any: last_day %v", body["last_day"])
	}
	e.asksAgain()
	// Oldest first.
	all := []fakeDetection{{ago: 25 * time.Hour}, {ago: 24*time.Hour + time.Minute}, {ago: 24*time.Hour - time.Minute, value: "192.0.2.9"}}
	for range 60 {
		all = append(all, fakeDetection{ago: time.Hour})
	}
	e.crowdsec.detect(all...)
	for query, want := range map[string]float64{"": 61, "page=2": 61, "address=192.0.2.9": 1} {
		if _, body := detections(t, bob, query); body["last_day"] != want {
			t.Errorf("%q: last_day %v, want %v", query, body["last_day"], want)
		}
	}
}

// What CrowdSec deleted, or a new database of it, is noticed.
func TestDetectionsFollowWhatCrowdSecForgets(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.asksAgain()
	e.crowdsecClient.Batch = 3
	cs := e.crowdsec
	list := func() string {
		t.Helper()
		var out []string
		lines, _ := detections(t, bob, "")
		for _, d := range lines {
			out = append(out, strings.TrimPrefix(d["address"].(string), "192.0.2."))
		}
		return strings.Join(out, " ")
	}
	for i := range 8 {
		cs.detect(fakeDetection{ago: time.Duration(20-i) * time.Hour, value: fmt.Sprintf("192.0.2.%d", i)})
	}
	cs.detect(fakeDetection{ago: 8 * 24 * time.Hour, value: "192.0.2.99"}) // too old
	if got := list(); got != "7 6 5 4 3 2 1 0" {
		t.Fatal(got)
	}
	drop := func(address string) {
		cs.set(func(f *fakeCrowdSec) {
			for i, a := range f.alerts {
				if a.source["value"] == address {
					f.alerts = append(f.alerts[:i:i], f.alerts[i+1:]...)
					return
				}
			}
		})
	}
	drop("192.0.2.6")
	if got := list(); got != "7 5 4 3 2 1 0" {
		t.Errorf("a recent one deleted: %s", got)
	}
	drop("192.0.2.1")
	e.srv.detections.whole = 0
	if got := list(); got != "7 5 4 3 2 0" {
		t.Errorf("an old one deleted: %s", got)
	}
	e.srv.detections.whole = time.Hour
	list()
	// The same IDs, for others.
	cs.set(func(f *fakeCrowdSec) { f.alerts, f.lastID = nil, 0 })
	for i := range 5 {
		cs.detect(fakeDetection{ago: time.Duration(9-i) * time.Minute, value: fmt.Sprintf("192.0.2.%d", 50+i)})
	}
	if got := list(); got != "54 53 52 51 50" {
		t.Errorf("a new database: %s", got)
	}
	cs.set(func(f *fakeCrowdSec) { f.down = true })
	if r := bob.do("GET", detectionsPath, nil); r.Status != 503 || r.code() != "crowdsec_not_answering" {
		t.Errorf("CrowdSec stopped: %d %s", r.Status, r.Raw)
	}
	cs.set(func(f *fakeCrowdSec) { f.down = false })
	if got := list(); got != "54 53 52 51 50" {
		t.Errorf("CrowdSec back: %s", got)
	}
}

func TestWhatAnAttackerWritesIsShownAsPlainText(t *testing.T) {
	t.Parallel()
	e, bob := detectionsEnv(t)
	for _, tc := range []struct{ host, shown string }{
		{"evil\u202egnp.example", `evil\u202egnp.example`},
		{"a\x00b\tc\nd\x1b[31m\x7f\u0085", `a\x00b\tc\nd\x1b[31m\x7f\u0085`},
		{"zero\u200bwidth\ufeff\u2066\u061c", `zero\u200bwidth\ufeff\u2066\u061c`},
		{"line\u2028\u2029\u00a0\u3000\u3164\u2800", `line\u2028\u2029\u00a0\u3000\u3164\u2800`},
		{"tag\U000e0041", `tag\U000e0041`},
		{"piled\u0301\u0302\u20dd", `piled\u0301\u0302\u20dd`},
		{`<script>alert(1)</script>`, `<script>alert(1)</script>`},
		{"https://evil.example/?a=\"'&", "https://evil.example/?a=\"'&"},
		{"bücher.example", "bücher.example"},
		{strings.Repeat("x", 5000), strings.Repeat("x", 100) + "…"},
		{strings.Repeat("é", 101), strings.Repeat("é", 100) + "…"},
		{strings.Repeat("x", 97) + "\u202e", strings.Repeat("x", 97) + "…"},
	} {
		// A host cannot hold a space here: it separates it from the path.
		e.crowdsec.set(func(f *fakeCrowdSec) { f.alerts = nil })
		e.srv.detections = newDetectionCache()
		e.crowdsec.detect(fakeDetection{requests: []string{tc.host + " /"}, network: tc.host, scenario: tc.host, value: tc.host, country: "<b"})
		lines, _ := detections(t, bob, "")
		d := lines[0]
		if got := aimed(d); got != tc.shown {
			t.Errorf("host %.30q shown as %q, want %q", tc.host, got, tc.shown)
		}
		for _, field := range []string{"behaviour", "address", "network", "country"} {
			got := d[field].(string)
			if field == "country" && got != "" || len([]rune(got)) > 101 || strings.ContainsFunc(got, hidden) {
				t.Errorf("%s of %.30q shown as %q", field, tc.host, got)
			}
		}
	}
	// A long one is not cut into the address of a route.
	mustDo(t, bob, "POST", "/api/routes", routeTo("app", "spa", map[string]any{"folder": "app"}))
	e.srv.detections = newDetectionCache()
	e.crowdsec.detect(fakeDetection{requests: []string{"app.example.com" + strings.Repeat(".", 400) + " /", "app.example.com@evil.example /", "app.example.com:80:80 /"}})
	if lines, _ := detections(t, bob, ""); strings.Contains(aimed(lines[0]), "app@") {
		t.Errorf("taken for the route: %s", aimed(lines[0]))
	}
}

func TestOnlyAdministratorsSeeDetections(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	e.crowdsec.detect(fakeDetection{})
	carol := e.signedIn("carol")
	if r := carol.do("GET", detectionsPath+"?address="+url.QueryEscape("198.51.100.7"), nil); r.Status != 403 || strings.Contains(string(r.Raw), "198.51") {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
	if e.crowdsec.called("") != 0 {
		t.Error("CrowdSec was asked")
	}
	if lines, _ := detections(t, e.autheliaClient(testUser), ""); len(lines) != 1 {
		t.Errorf("the Owner sees %d Detections", len(lines))
	}
}
