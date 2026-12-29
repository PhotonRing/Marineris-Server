package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const heartbeatPath = "/api/alerts/heartbeat"

func heartbeatAt(address string, local bool) map[string]any {
	return map[string]any{"address": address, "local": local}
}

// savedHeartbeat is what the API answers once an address is saved.
type savedHeartbeat struct {
	heartbeatView
	Call webhookTestView `json:"call"`
}

func saveHeartbeat(t *testing.T, c *client, address string, local bool) savedHeartbeat {
	t.Helper()
	var v savedHeartbeat
	if err := json.Unmarshal(mustDo(t, c, "PUT", heartbeatPath, heartbeatAt(address, local)).Raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func heartbeatOf(t *testing.T, c *client) heartbeatView {
	t.Helper()
	var v heartbeatView
	if err := json.Unmarshal(mustDo(t, c, "GET", heartbeatPath, nil).Raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// watchedEnv is a server whose watch has just made a round.
func watchedEnv(t *testing.T) *env {
	t.Helper()
	e := usersEnv(t)
	e.rounds()
	return e
}

// beats makes the call of the minute that comes this long after now, and tells
// how many calls the receiver got.
func (e *env) beats(after time.Duration) int {
	e.t.Helper()
	e.srv.beat(e.t.Context(), time.Now().Add(after))
	return len(e.receiver.messages())
}

func TestTheHeartbeatIsOffThenCallsItsAddress(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	bob := e.signedIn("bob")
	if v := heartbeatOf(t, bob); v.On || v.Host != "" || !v.Watching {
		t.Errorf("a new server: %+v", v)
	}
	if n := e.beats(0); n != 0 {
		t.Errorf("%d calls while it is off", n)
	}

	// The first call is made at once.
	v := saveHeartbeat(t, bob, webhookAddress, false)
	if !v.Call.OK || v.Call.Status != 204 || !v.On || v.Scheme != "https" || v.Host != receiverHost || v.Place != "internet" || v.LastSuccessAt == nil || v.LastFailure != nil {
		t.Errorf("saved: %+v", v)
	}
	got := e.receiver.messages()
	if len(got) != 1 || got[0].Method != http.MethodGet || got[0].URI != webhookSecret || got[0].Host != receiverHost || got[0].Body != "" {
		t.Fatalf("the first call: %+v", got)
	}
	if n := e.beats(time.Minute); n != 1 {
		t.Errorf("%d calls a minute later", n)
	}

	// Off: nothing more.
	mustDo(t, bob, "DELETE", heartbeatPath, nil)
	if n := e.beats(time.Minute); n != 0 || heartbeatOf(t, bob).On {
		t.Errorf("%d calls once it is off", n)
	}
	if r := bob.do("DELETE", heartbeatPath, nil); r.Status != http.StatusNotFound {
		t.Errorf("turned off twice: %d", r.Status)
	}
}

func TestAFailedHeartbeatIsShownAndOpensNoAlert(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	bob := e.signedIn("bob")
	saveHeartbeat(t, bob, webhookAddress, false)
	before := heartbeatOf(t, bob)
	for _, status := range []int{500, 404, 302} {
		e.receiver.answers(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://"+receiverHost+"/")
			w.WriteHeader(status)
		})
		e.receiver.messages()
		if n := e.beats(0); n != 1 {
			t.Errorf("%d: %d calls: a redirect is not followed, nor a failure tried again", status, n)
		}
		v := heartbeatOf(t, bob)
		if v.LastFailure == nil || v.LastFailure.Status != status || v.LastFailure.Why != "" || !v.LastSuccessAt.Equal(*before.LastSuccessAt) {
			t.Errorf("%d: %+v", status, v)
		}
	}
	e.rounds(time.Minute, time.Minute, time.Minute)
	if a := mustDo(t, bob, "GET", "/api/alerts", nil); strings.Contains(strings.ToLower(string(a.Raw)), "heartbeat") {
		t.Errorf("an Alert: %s", a.Raw)
	}
	// The last failure stays once it works again. Another address forgets both.
	e.receiver.answers(nil)
	e.beats(0)
	if v := heartbeatOf(t, bob); v.LastFailure == nil || !v.LastSuccessAt.After(v.LastFailure.At) {
		t.Errorf("it works again: %+v", v)
	}
	v := saveHeartbeat(t, bob, "https://nobody.example.com/x", false)
	if !v.On || v.Call.OK || v.Call.Status != 0 || v.Call.Why != "" || v.LastSuccessAt != nil || v.LastFailure == nil || v.LastFailure.Status != 0 {
		t.Errorf("an address that does not answer stays saved: %+v", v)
	}
}

func TestAStuckWatchSilencesTheHeartbeat(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	// No round yet: the address is saved, and not called.
	v := saveHeartbeat(t, bob, webhookAddress, false)
	if v.Call.OK || v.Call.Why != "Marineris has not finished checking the server in the last two minutes" || v.Watching || v.LastFailure != nil || len(e.receiver.messages()) != 0 {
		t.Errorf("before any round: %+v", v)
	}
	if n := e.beats(0); n != 0 {
		t.Errorf("%d calls before any round", n)
	}
	e.rounds()
	if n := e.beats(time.Minute); n != 1 {
		t.Errorf("%d calls a minute after a round", n)
	}
	if n := e.beats(watchStuck + time.Second); n != 0 {
		t.Errorf("%d calls over two minutes after the last round", n)
	}
	// Docker down is an Alert of Marineris, not a stuck watch.
	past := time.Now().Add(-time.Hour)
	e.srv.watchEnded.Store(&past)
	e.docker.listErr = errors.New("no Docker")
	if n := e.beats(0); n != 0 {
		t.Errorf("%d calls an hour after the last round", n)
	}
	e.rounds()
	if n := e.beats(0); n != 1 {
		t.Errorf("%d calls while Docker is down", n)
	}
}

func TestTheHeartbeatIsNeverOnThisServer(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	owner := e.signedIn(testUser)
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	serve(t, e, store.Route{Host: "kuma.example.com", Auth: store.AuthNone, Enabled: true})
	serve(t, e, store.Route{Host: "off.example.com", Auth: store.AuthNone})
	const portal, route = "address: must not be on the host of the web interface or of a sign-in portal", "address: must not be on a route of this server, which stops with it"
	for _, c := range []struct {
		address, want string
		local         bool
	}{
		{"https://" + uiHost + "/", portal, false},
		{"https://auth.example.com/", portal, false},
		{"https://kuma.example.com/api/push/x", route, false},
		{"https://KUMA.example.com:8443/x", route, false},
		{"http://kuma.example.com/x", route, true},
		{"https://off.example.com/x", route, false},
		{"http://hc.example.org/x", "address: must start with https://", false},
		{"https://192.168.1.10/x", "address: must be on the internet: not this server nor a local network", false},
		{"http://127.0.0.1/x", "address: must be on the local network: not this server nor the internet", true},
		{"", "address: is required", false},
	} {
		r := owner.do("PUT", heartbeatPath, heartbeatAt(c.address, c.local))
		if r.Status != http.StatusBadRequest || r.Body["error"] != c.want {
			t.Errorf("%s: %d %s", c.address, r.Status, r.Raw)
		}
	}
	if heartbeatOf(t, owner).On || len(e.receiver.messages()) != 0 {
		t.Error("a refused address was saved or called")
	}
	// A route made later with its host refuses it at the next call.
	if v := saveHeartbeat(t, owner, webhookAddress, false); !v.Call.OK {
		t.Fatalf("%+v", v)
	}
	e.receiver.messages()
	serve(t, e, store.Route{Host: receiverHost, Auth: store.AuthNone, Enabled: true})
	if n := e.beats(0); n != 0 {
		t.Errorf("%d calls to a route", n)
	}
	if f := heartbeatOf(t, owner).LastFailure; f == nil || f.Why != "this host is the one of a route of this server, which stops with it" {
		t.Errorf("%+v", f)
	}
}

func TestOnlyTheOwnerPutsTheHeartbeatOnTheLocalNetwork(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	owner, bob := e.signedIn(testUser), e.signedIn("bob")
	const nas = "https://nas.example.com/s3cret"
	refused := func(what string, body map[string]any) {
		t.Helper()
		r := bob.do("PUT", heartbeatPath, body)
		if r.Status != http.StatusForbidden || r.code() != "not_allowed" || r.Body["error"] != "only the Owner adds or changes a Heartbeat on the local network" {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	refused("set by an Administrator", heartbeatAt(nas, true))
	e.receiver.leads("nas.example.com:443", strings.TrimPrefix(e.receiver.URL, "https://"))
	if v := saveHeartbeat(t, owner, nas, true); !v.Call.OK || v.Place != "local" || v.Host != "nas.example.com" {
		t.Errorf("set by the Owner: %+v", v)
	}
	refused("changed by an Administrator", heartbeatAt("https://nas.example.com/other", true))
	refused("led to the internet", heartbeatAt(webhookAddress, false))
	if a := auditOf(t, e, "not_allowed"); len(a) != 3 || a[0].Actor != "bob" || a[0].Target != "heartbeat" || a[0].Success {
		t.Errorf("refusals audited: %+v", a)
	}
	// Where the name leads is judged at each call.
	e.receiver.messages()
	for _, to := range []string{"127.0.0.1:1", "172.18.0.2:443", "1.1.1.1:443", "169.254.169.254:80"} {
		e.receiver.leads("nas.example.com:443", to)
		e.beats(0)
		if f := heartbeatOf(t, owner).LastFailure; f == nil || f.Why != "this host does not lead to the local network, or leads to a network of Docker" {
			t.Errorf("%s: %+v", to, f)
		}
	}
	mustDo(t, bob, "DELETE", heartbeatPath, nil)
}

func TestTheHeartbeatIsAuditedAndItsAddressNeverShown(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	owner := e.signedIn(testUser)
	var said []string
	put := func(address string, local bool) {
		t.Helper()
		said = append(said, string(mustDo(t, owner, "PUT", heartbeatPath, heartbeatAt(address, local)).Raw))
	}
	put(webhookAddress, false)
	put(webhookAddress, false)
	put(webhookAddress+"2", false)
	put("http://nas/s3cret", true)
	for _, path := range []string{heartbeatPath, alertSettingsPath, "/api/settings"} {
		said = append(said, string(mustDo(t, owner, "GET", path, nil).Raw))
	}
	saved, err := e.store.GetHeartbeat(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mustDo(t, owner, "DELETE", heartbeatPath, nil)
	var got []string
	for _, a := range auditOf(t, e, "alert.heartbeat") {
		got = append(got, a.Details)
	}
	if want := []string{"off: nas", "hooks.example.com → nas; address changed; now on the local network", "hooks.example.com; address changed", "hooks.example.com", "on: hooks.example.com"}; !slices.Equal(got, want) {
		t.Errorf("audited: %q", got)
	}
	said = append(said, string(mustDo(t, owner, "GET", "/api/audit", nil).Raw), e.log.String(), saved.Target)
	for _, text := range said {
		if strings.Contains(text, "s3cret") {
			t.Errorf("the address is told: %s", text)
		}
	}
	// It is sealed as the Heartbeat's: it opens as nothing else.
	if e.srv.webhookTarget(&store.Webhook{ID: 1, Target: saved.Target}).Address != "" {
		t.Error("the sealed address opens as that of a webhook")
	}
}

// A call under way when the address changes says nothing of the new one.
func TestAHeartbeatIsNotedForItsOwnAddress(t *testing.T) {
	t.Parallel()
	e := watchedEnv(t)
	bob := e.signedIn("bob")
	saveHeartbeat(t, bob, webhookAddress, false)
	former, err := e.store.GetHeartbeat(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saveHeartbeat(t, bob, "https://nobody.example.com/x", false)
	if _, err := e.srv.callHeartbeat(t.Context(), former); err != nil {
		t.Fatal(err)
	}
	if v := heartbeatOf(t, bob); v.LastSuccessAt != nil {
		t.Errorf("%+v", v)
	}
}

func TestTheHeartbeatAsksForAStepUp(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.autheliaClient("bob")
	mustDo(t, bob, "GET", "/api/auth/session", nil)
	mustDo(t, bob, "GET", heartbeatPath, nil)
	for method, body := range map[string]any{"PUT": heartbeatAt(webhookAddress, false), "DELETE": nil} {
		if r := bob.do(method, heartbeatPath, body); r.Status != http.StatusForbidden || r.code() != "reauth_required" {
			t.Errorf("%s: %d %s", method, r.Status, r.Raw)
		}
	}
	carol := e.signedIn("carol")
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if r := carol.do(method, heartbeatPath, nil); r.Status != http.StatusForbidden {
			t.Errorf("%s by another User: %d", method, r.Status)
		}
	}
}
