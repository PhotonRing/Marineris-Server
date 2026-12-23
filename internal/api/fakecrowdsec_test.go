package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

// fakeCrowdSec speaks CrowdSec's local API as version 1.8.3 was seen to:
//
//   - deleting by address also deletes the ranges that cover it;
//   - a posted decision ignores the allowlists, and its duration counts from
//     the start_at of its alert;
//   - decisions are refused to a machine account, and read with the bouncer key;
//   - an address read with the bouncer key finds the ranges around it, but not
//     an IPv4 range typed as IPv6; nothing says that a decision is simulated,
//     and those are left out;
//   - an alert comes back with all its decisions, ended ones too, whatever the
//     filter found it by, so the Community list comes in full;
//   - values stay as they were written (host bits, IPv4 as IPv6);
//   - without a limit, a list stops at 100 alerts;
//   - one alert read by its ID comes with the same fields as in the list, and an
//     unknown ID answers 404;
//   - alerts come newest first, with all their events, the date of creation
//     without its fraction; created_before is a duration, compared with the
//     whole date;
//   - a sign-in with a User-Agent that is not "name/version" is refused;
//   - deleting an unknown decision answers 500;
//   - a restart forgets every token.
type fakeCrowdSec struct {
	*httptest.Server
	mu         sync.Mutex
	password   string
	bouncerKey string
	tokens     map[string]time.Time
	tokenLife  time.Duration
	alerts     []*fakeAlert // oldest first
	allowlists []fakeAllowlist
	lastID     int64
	calls      []string // "METHOD path", sign-ins included

	down        bool          // closes connections without an answer
	slow        time.Duration // waits before each answer
	failDeletes map[int64]bool
	fails       string // "METHOD path" answered with an error
	silent      string // "METHOD path" done, but never answered
}

type fakeAlert struct {
	id        int64
	machine   string
	scenario  string
	created   time.Time
	decisions []*fakeDecision
	// kind is "crowdsec" or "cscli", empty for an alert posted without one.
	kind   string
	source map[string]any
	events []any
	count  int
}

type fakeDecision struct {
	id                                   int64
	origin, kind, scope, value, scenario string
	until                                time.Time
	simulated                            bool
}

type fakeAllowlist struct {
	name  string
	items []string
}

func newFakeCrowdSec(t *testing.T) *fakeCrowdSec {
	f := &fakeCrowdSec{password: "machine-password", bouncerKey: "bouncer-key", tokens: map[string]time.Time{},
		tokenLife: time.Hour, failDeletes: map[int64]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/watchers/login", f.login)
	mux.HandleFunc("GET /v1/heartbeat", f.machine(func(http.ResponseWriter, *http.Request) {}))
	mux.HandleFunc("GET /v1/alerts", f.machine(f.listAlerts))
	mux.HandleFunc("GET /v1/alerts/{id}", f.machine(f.readAlert))
	mux.HandleFunc("POST /v1/alerts", f.machine(f.postAlerts))
	mux.HandleFunc("GET /v1/allowlists", f.machine(f.listAllowlists))
	mux.HandleFunc("DELETE /v1/decisions/{id}", f.machine(f.deleteByID))
	mux.HandleFunc("DELETE /v1/decisions", f.machine(f.deleteByAddress))
	mux.HandleFunc("GET /v1/decisions", f.readDecisions)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body) // or a caller that gives up is not noticed
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		down, slow := f.down, f.slow
		call := r.Method + " " + r.URL.Path
		fails, silent := f.fails == call, f.silent == call
		f.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		select {
		case <-time.After(slow):
		case <-r.Context().Done():
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case fails:
			lapiMessage(w, http.StatusInternalServerError, "database is locked")
		case silent:
			mux.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// set changes the fake while the server may be using it.
func (f *fakeCrowdSec) set(change func(*fakeCrowdSec)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// restart makes every token invalid.
func (f *fakeCrowdSec) restart() { f.set(func(f *fakeCrowdSec) { clear(f.tokens) }) }

// called counts the calls so far whose "METHOD path" starts with prefix.
func (f *fakeCrowdSec) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// fakeBan is a decision to add to the fake: a ban by CrowdSec of an address or a
// range, unless said otherwise.
type fakeBan struct {
	value, reason, origin, kind, scope string
	machine                            string // the account that posted it, CrowdSec's own by default
	left                               time.Duration
	simulated                          bool
}

// add stores one alert with these decisions, made ago; it returns their IDs.
func (f *fakeCrowdSec) add(ago time.Duration, bans ...fakeBan) []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastID++
	a := &fakeAlert{id: f.lastID, machine: or(bans[0].machine, "localhost"), created: time.Now().Add(-ago), scenario: bans[0].reason, kind: "crowdsec", count: 1,
		source: map[string]any{"scope": "Ip", "value": bans[0].value}}
	if bans[0].origin != "" && bans[0].origin != crowdsec.OriginDetection {
		a.kind = "cscli"
	}
	var ids []int64
	for _, b := range bans {
		d := &fakeDecision{origin: b.origin, kind: b.kind, scope: b.scope, value: b.value, scenario: b.reason, until: time.Now().Add(b.left), simulated: b.simulated}
		if d.origin == "" {
			d.origin = crowdsec.OriginDetection
		}
		if d.kind == "" {
			d.kind = "ban"
		}
		if d.scope == "" {
			d.scope = "Ip"
			if strings.Contains(b.value, "/") {
				d.scope = "Range"
			}
		}
		f.lastID++
		d.id = f.lastID
		ids = append(ids, d.id)
		a.decisions = append(a.decisions, d)
	}
	f.alerts = append(f.alerts, a)
	return ids
}

// active lists the values of the decisions that still hold.
func (f *fakeCrowdSec) active() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.alerts {
		for _, d := range a.decisions {
			if d.until.After(time.Now()) {
				out = append(out, d.value)
			}
		}
	}
	return strings.Join(out, " ")
}

func (f *fakeCrowdSec) alertCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.alerts)
}

func lapiAnswer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func lapiMessage(w http.ResponseWriter, status int, msg string) {
	lapiAnswer(w, status, map[string]any{"message": msg})
}

func (f *fakeCrowdSec) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MachineID string `json:"machine_id"`
		Password  string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if strings.Count(r.UserAgent(), "/") != 1 || req.MachineID != "marineris" || req.Password != f.password {
		lapiAnswer(w, http.StatusUnauthorized, map[string]any{"code": 401, "message": "incorrect Username or Password"})
		return
	}
	token := fmt.Sprintf("token-%d", len(f.calls))
	expire := time.Now().Add(f.tokenLife)
	f.tokens[token] = expire
	lapiAnswer(w, http.StatusOK, map[string]any{"code": 200, "expire": expire.Format(time.RFC3339), "token": token})
}

func (f *fakeCrowdSec) machine(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !f.tokens[token].After(time.Now()) {
			lapiAnswer(w, http.StatusUnauthorized, map[string]any{"code": 401, "message": "signature is invalid"})
			return
		}
		next(w, r)
	}
}

func fakePrefix(value string) netip.Prefix {
	if p, err := netip.ParsePrefix(value); err == nil {
		return p.Masked()
	}
	a, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Prefix{}
	}
	return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
}

func (d *fakeDecision) view() map[string]any {
	return map[string]any{"id": d.id, "origin": d.origin, "type": d.kind, "scope": d.scope, "value": d.value, "scenario": d.scenario,
		"duration": time.Until(d.until).Round(time.Second).String(), "simulated": d.simulated}
}

func (a *fakeAlert) view() map[string]any {
	decisions := []any{}
	for _, d := range a.decisions {
		decisions = append(decisions, d.view())
	}
	return map[string]any{"id": a.id, "machine_id": a.machine, "scenario": a.scenario, "created_at": a.created.UTC().Format(time.RFC3339),
		"kind": a.kind, "source": a.source, "events": a.events, "events_count": a.count, "decisions": decisions}
}

func (f *fakeCrowdSec) readAlert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		lapiMessage(w, http.StatusBadRequest, "alert_id must be valid integer")
		return
	}
	for _, a := range f.alerts {
		if a.id == id {
			lapiAnswer(w, http.StatusOK, a.view())
			return
		}
	}
	lapiMessage(w, http.StatusNotFound, "object not found")
}

func (f *fakeCrowdSec) listAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if v := q.Get("limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	latest := time.Now()
	if v := q.Get("created_before"); v != "" {
		ago, err := time.ParseDuration(v)
		if err != nil {
			lapiMessage(w, http.StatusInternalServerError, "while parsing duration: "+err.Error())
			return
		}
		latest = latest.Add(-ago)
	}
	newestFirst := slices.Clone(f.alerts)
	slices.SortStableFunc(newestFirst, func(a, b *fakeAlert) int { return cmp.Or(b.created.Compare(a.created), cmp.Compare(b.id, a.id)) })
	out := []any{}
	for _, a := range newestFirst {
		if a.created.After(latest) {
			continue
		}
		active, downloaded, at := false, false, q.Get("ip") == ""
		for _, d := range a.decisions {
			active = active || d.until.After(time.Now())
			downloaded = downloaded || d.origin == crowdsec.OriginCommunity || d.origin == crowdsec.OriginLists
			at = at || fakePrefix(d.value).Overlaps(fakePrefix(q.Get("ip")))
		}
		if q.Get("has_active_decision") == "true" && !active || q.Get("include_capi") == "false" && downloaded || !at {
			continue
		}
		out = append(out, a.view())
		if limit > 0 && len(out) == limit {
			break
		}
	}
	lapiAnswer(w, http.StatusOK, out)
}

func (f *fakeCrowdSec) postAlerts(w http.ResponseWriter, r *http.Request) {
	var req []struct {
		Scenario  string         `json:"scenario"`
		StartAt   time.Time      `json:"start_at"`
		Kind      string         `json:"kind"`
		Source    map[string]any `json:"source"`
		Decisions []struct {
			Origin   string `json:"origin"`
			Type     string `json:"type"`
			Scope    string `json:"scope"`
			Value    string `json:"value"`
			Scenario string `json:"scenario"`
			Duration string `json:"duration"`
		} `json:"decisions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		lapiMessage(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := []string{}
	for _, in := range req {
		f.lastID++
		a := &fakeAlert{id: f.lastID, machine: "marineris", created: time.Now(), scenario: in.Scenario, kind: in.Kind, source: in.Source}
		for _, d := range in.Decisions {
			length, err := time.ParseDuration(d.Duration)
			if err != nil {
				lapiMessage(w, http.StatusBadRequest, err.Error())
				return
			}
			f.lastID++
			a.decisions = append(a.decisions, &fakeDecision{id: f.lastID, origin: d.Origin, kind: d.Type, scope: d.Scope, value: d.Value,
				scenario: d.Scenario, until: in.StartAt.Add(length)})
		}
		f.alerts = append(f.alerts, a)
		ids = append(ids, strconv.FormatInt(a.id, 10))
	}
	lapiAnswer(w, http.StatusCreated, ids)
}

func (f *fakeCrowdSec) listAllowlists(w http.ResponseWriter, r *http.Request) {
	out := []any{}
	for _, l := range f.allowlists {
		items := []any{}
		if r.URL.Query().Get("with_content") == "true" {
			for _, v := range l.items {
				items = append(items, map[string]any{"value": v, "expiration": "0001-01-01T00:00:00.000Z"})
			}
		}
		out = append(out, map[string]any{"name": l.name, "items": items})
	}
	lapiAnswer(w, http.StatusOK, out)
}

// end deletes the decisions that match, and returns how many.
func (f *fakeCrowdSec) end(match func(*fakeDecision) bool) int {
	n := 0
	for _, a := range f.alerts {
		for _, d := range a.decisions {
			if match(d) {
				n++
				d.until = time.Now()
			}
		}
	}
	return n
}

func (f *fakeCrowdSec) deleteByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		lapiMessage(w, http.StatusBadRequest, "decision_id must be valid integer")
		return
	}
	if f.failDeletes[id] {
		lapiMessage(w, http.StatusInternalServerError, "database is locked")
		return
	}
	n := f.end(func(d *fakeDecision) bool { return d.id == id })
	if n == 0 {
		lapiMessage(w, http.StatusInternalServerError, fmt.Sprintf("decision with id '%d' doesn't exist: unable to delete", id))
		return
	}
	lapiAnswer(w, http.StatusOK, map[string]string{"nbDeleted": strconv.Itoa(n)})
}

func (f *fakeCrowdSec) deleteByAddress(w http.ResponseWriter, r *http.Request) {
	at := fakePrefix(r.URL.Query().Get("ip"))
	n := f.end(func(d *fakeDecision) bool {
		p := fakePrefix(d.value)
		return d.until.After(time.Now()) && at.IsValid() && p.Overlaps(at) && p.Bits() <= at.Bits()
	})
	lapiAnswer(w, http.StatusOK, map[string]string{"nbDeleted": strconv.Itoa(n)})
}

func (f *fakeCrowdSec) readDecisions(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != f.bouncerKey {
		lapiMessage(w, http.StatusForbidden, "access forbidden")
		return
	}
	var out []any
	for _, a := range f.alerts {
		for _, d := range a.decisions {
			ip, origins := r.URL.Query().Get("ip"), r.URL.Query().Get("origins")
			if origins != "" && !slices.Contains(strings.Split(origins, ","), d.origin) {
				continue
			}
			if d.until.After(time.Now()) && !d.simulated && (ip == "" || fakePrefix(d.value).Overlaps(fakePrefix(ip))) {
				v := d.view()
				delete(v, "simulated")
				out = append(out, v)
			}
		}
	}
	lapiAnswer(w, http.StatusOK, out) // null when there is none
}

// What the fake does is what CrowdSec 1.8.3 was seen to do: the tests that
// rely on it are worth no more than this.
func TestTheFakeCrowdSecBehavesAsObserved(t *testing.T) {
	t.Parallel()
	f := newFakeCrowdSec(t)
	call := func(method, path, header, value, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, f.URL+path, strings.NewReader(body))
		req.Header.Set(header, value)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	_, answer := call("POST", "/v1/watchers/login", "X", "", `{"machine_id":"marineris","password":"machine-password"}`)
	var signedIn struct{ Token string }
	_ = json.Unmarshal([]byte(answer), &signedIn)
	machine := func(method, path, body string) (int, string) {
		return call(method, path, "Authorization", "Bearer "+signedIn.Token, body)
	}

	f.set(func(f *fakeCrowdSec) { f.allowlists = []fakeAllowlist{{"mine", []string{"192.0.2.7"}}} })
	post := fmt.Sprintf(`[{"scenario":"s","start_at":%q,"decisions":[{"origin":"cscli","type":"ban","scope":"Ip","value":"192.0.2.7","scenario":"s","duration":"1h"}]}]`,
		time.Now().Add(-30*time.Minute).Format(time.RFC3339))
	if code, _ := machine("POST", "/v1/alerts", post); code != 201 || f.active() != "192.0.2.7" {
		t.Errorf("a posted decision on an allowlisted address: %d, active: %s", code, f.active())
	}
	if _, got := machine("GET", "/v1/alerts", ""); !strings.Contains(got, `"duration":"30m0s"`) && !strings.Contains(got, `"duration":"29m59s"`) {
		t.Errorf("a duration counts from start_at: %s", got)
	}
	if _, got := machine("GET", "/v1/allowlists?with_content=true", ""); !strings.Contains(got, `"192.0.2.7"`) {
		t.Errorf("allowlists: %s", got)
	}
	f.add(0, fakeBan{value: "192.0.2.0/24", reason: "range", left: time.Hour})
	f.add(0, fakeBan{value: "192.0.2.8", reason: "neighbour", left: time.Hour})
	if code, got := machine("DELETE", "/v1/decisions?ip=192.0.2.7", ""); code != 200 || !strings.Contains(got, `"2"`) || f.active() != "192.0.2.8" {
		t.Errorf("deletion by address: %d %s, active: %s", code, got, f.active())
	}
	f.add(0, fakeBan{value: "192.0.2.50", origin: crowdsec.OriginCommunity, left: time.Hour}, fakeBan{value: "192.0.2.51", origin: crowdsec.OriginCommunity, left: time.Hour})
	if _, got := machine("GET", "/v1/alerts?ip=192.0.2.50", ""); !strings.Contains(got, "192.0.2.51") {
		t.Errorf("the Community list does not come in full: %s", got)
	}
	if code, _ := machine("GET", "/v1/decisions", ""); code != 403 {
		t.Errorf("decisions read by the machine account: %d", code)
	}
	if code, got := call("GET", "/v1/decisions?ip=192.0.2.50", "X-Api-Key", "bouncer-key", ""); code != 200 || !strings.Contains(got, "192.0.2.50") || strings.Contains(got, "192.0.2.51") {
		t.Errorf("decisions read with the bouncer key: %d %s", code, got)
	}
	if _, got := call("GET", "/v1/decisions?origins=CAPI", "X-Api-Key", "bouncer-key", ""); !strings.Contains(got, "192.0.2.51") || strings.Contains(got, "192.0.2.8") {
		t.Errorf("decisions of one origin: %s", got)
	}
	f.add(0, fakeBan{value: "::ffff:203.0.113.0/120", origin: "cscli", left: time.Hour})
	if _, got := call("GET", "/v1/decisions?ip=203.0.113.5", "X-Api-Key", "bouncer-key", ""); strings.TrimSpace(got) != "null" {
		t.Errorf("an IPv4 range typed as IPv6: %s", got)
	}
	if code, got := machine("GET", "/v1/alerts/1", ""); code != 200 || !strings.Contains(got, `"id":1,`) || strings.HasPrefix(got, "[") {
		t.Errorf("an alert: %d %s", code, got)
	}
	if code, _ := machine("GET", "/v1/alerts/9999", ""); code != 404 {
		t.Errorf("an unknown alert: %d", code)
	}
	if code, _ := machine("DELETE", "/v1/decisions/9999", ""); code != 500 {
		t.Errorf("an unknown decision: %d", code)
	}
	f.restart()
	if code, _ := machine("GET", "/v1/heartbeat", ""); code != 401 {
		t.Errorf("a token from before a restart: %d", code)
	}
}
