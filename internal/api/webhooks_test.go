package api

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const (
	webhooksPath = "/api/webhooks"
	// What only its receiver may read.
	webhookSecret  = "/in/s3cret-Pa1h?key=s3cret-Que2y"
	webhookToken   = "tk_s3cret-T0ken"
	webhookAddress = "https://" + receiverHost + webhookSecret
)

func webhookPath(id any, rest string) string { return fmt.Sprintf("%s/%v%s", webhooksPath, id, rest) }

// newWebhook is what the page sends to add a webhook.
func newWebhook(name, address, token string) map[string]any {
	b := map[string]any{"name": name, "format": "generic", "address": address}
	if token != "" {
		b["token"] = token
	}
	return b
}

func addWebhook(t *testing.T, c *client, name, address, token string) map[string]any {
	t.Helper()
	return mustDo(t, c, "POST", webhooksPath, newWebhook(name, address, token)).Body
}

// webhookList is what the page lists.
func webhookList(t *testing.T, c *client) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, w := range mustDo(t, c, "GET", webhooksPath, nil).Body["webhooks"].([]any) {
		out = append(out, w.(map[string]any))
	}
	return out
}

// auditOf returns the audit lines of an action, the last one first.
func auditOf(t *testing.T, e *env, action string) []*store.AuditEntry {
	t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 300)
	if err != nil {
		t.Fatal(err)
	}
	var out []*store.AuditEntry
	for _, a := range entries {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

func TestAWebhookIsTestedWithTheGenericFormat(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	if got := webhookList(t, bob); len(got) != 0 {
		t.Fatalf("a new server has webhooks: %v", got)
	}
	w := addWebhook(t, bob, "Home script", webhookAddress, webhookToken)
	if w["name"] != "Home script" || w["format"] != "generic" || w["scheme"] != "https" || w["host"] != receiverHost ||
		w["token_set"] != true || w["used"] != false || w["last_success_at"] != nil {
		t.Errorf("added: %v", w)
	}
	if got := e.receiver.messages(); len(got) != 0 {
		t.Errorf("adding one sent something: %v", got)
	}

	// The test needs no step-up: it goes to a saved address.
	e.stale(bob)
	before := time.Now().Add(-time.Second)
	r := mustDo(t, bob, "POST", webhookPath(w["id"], "/test"), nil)
	if r.Body["ok"] != true || r.Body["status"] != float64(http.StatusNoContent) {
		t.Errorf("test: %s", r.Raw)
	}
	got := e.receiver.messages()
	if len(got) != 1 {
		t.Fatalf("%d messages received", len(got))
	}
	want, err := os.ReadFile("testdata/webhook-generic-test.json")
	if err != nil {
		t.Fatal(err)
	}
	m := got[0]
	if m.Body != strings.TrimSuffix(string(want), "\n") {
		t.Errorf("the body is\n%s\nwant\n%s", m.Body, want)
	}
	if m.Method != "POST" || m.URI != webhookSecret || m.Host != receiverHost ||
		m.Header.Get("Authorization") != "Bearer "+webhookToken || m.Header.Get("Content-Type") != "application/json" || m.Header.Get("User-Agent") != "Marineris" {
		t.Errorf("received %+v", m)
	}
	list := webhookList(t, bob)
	at, err := time.Parse(time.RFC3339, fmt.Sprint(list[0]["last_success_at"]))
	if err != nil || at.Before(before) || time.Since(at) > time.Minute {
		t.Errorf("last success: %v %v", list[0]["last_success_at"], err)
	}
}

// Through the page: each app gets its test where it takes it, with its token.
func TestAWebhookIsTestedInTheFormatOfItsApp(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	offered := map[string]string{}
	for _, f := range mustDo(t, bob, "GET", webhooksPath, nil).Body["formats"].([]any) {
		f := f.(map[string]any)
		offered[f["id"].(string)] = f["token"].(string)
	}
	if want := (map[string]string{"ntfy": "optional", "gotify": "required", "discord": "none", "generic": "optional"}); !maps.Equal(offered, want) {
		t.Errorf("offered: %v", offered)
	}
	for format, tc := range map[string]struct{ path, token, uri, authorization, key string }{
		"ntfy":    {"/s3cret-topic", webhookToken, "/", "Bearer " + webhookToken, ""},
		"gotify":  {"", webhookToken, "/message", "", webhookToken},
		"discord": {"/api/webhooks/12/s3cret", "", "/api/webhooks/12/s3cret", "", ""},
	} {
		body := newWebhook(format, "https://"+receiverHost+tc.path, tc.token)
		body["format"] = format
		w := mustDo(t, bob, "POST", webhooksPath, body).Body
		if r := mustDo(t, bob, "POST", webhookPath(w["id"], "/test"), nil); r.Body["ok"] != true {
			t.Errorf("%s: %s", format, r.Raw)
		}
		got := e.receiver.messages()
		if len(got) != 1 {
			t.Fatalf("%s: %d messages", format, len(got))
		}
		want, err := os.ReadFile("testdata/webhook-" + format + "-test.json")
		if err != nil {
			t.Fatal(err)
		}
		want = bytes.ReplaceAll(want, []byte("my-topic"), []byte("s3cret-topic"))
		m := got[0]
		if m.Body != strings.TrimSuffix(string(want), "\n") || m.URI != tc.uri || m.Header.Get("Authorization") != tc.authorization || m.Header.Get("X-Gotify-Key") != tc.key {
			t.Errorf("%s: received %+v\nwant %s", format, m, want)
		}
	}
	if raw := string(mustDo(t, bob, "GET", webhooksPath, nil).Raw); strings.Contains(raw, "s3cret") {
		t.Errorf("listed: %s", raw)
	}
}

func TestAFormatAsksForTheTokenItNeeds(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	const server, topic, discord = "https://" + receiverHost, "https://" + receiverHost + "/topic", "https://" + receiverHost + "/api/webhooks/12/s3cret"
	body := func(format, address string, token any) map[string]any {
		b := map[string]any{"name": "App", "format": format}
		if address != "" {
			b["address"] = address
		}
		if token != nil {
			b["token"] = token
		}
		return b
	}
	refused := func(method, path string, b map[string]any, want string) {
		t.Helper()
		if r := bob.do(method, path, b); r.Status != 400 || r.Body["error"] != want {
			t.Errorf("%v: %d %s, want %q", b, r.Status, r.Raw, want)
		}
	}
	refused("POST", webhooksPath, body("gotify", server, nil), "token: is required")
	refused("POST", webhooksPath, body("gotify", server, " "), "token: is required")
	refused("POST", webhooksPath, body("discord", discord, webhookToken), "token: this format has none: its address is enough")
	refused("POST", webhooksPath, body("ntfy", server, nil), "address: must be that of a topic, like https://ntfy.sh/my-topic")

	path := webhookPath(mustDo(t, bob, "POST", webhooksPath, body("gotify", server, webhookToken)).Body["id"], "")
	refused("PUT", path, body("gotify", "", ""), "token: is required")
	refused("PUT", path, body("gotify", server+"/push", nil), "token: enter the token again: the address changed")
	// The address kept is not one of the new format.
	refused("PUT", path, body("ntfy", "", nil), "address: must be that of a topic, like https://ntfy.sh/my-topic")
	refused("PUT", path, body("ntfy", topic, nil), "token: enter the token again, or remove it: the address changed")

	// A format without a token forgets the one there was.
	if r := mustDo(t, bob, "PUT", path, body("discord", discord, nil)); r.Body["token_set"] != false {
		t.Errorf("changed to Discord: %s", r.Raw)
	}
	if a := auditOf(t, e, "webhook.change"); len(a) != 1 || a[0].Details != receiverHost+"; format: gotify → discord; address changed; token removed" {
		t.Errorf("audited: %+v", a)
	}
	if r := mustDo(t, bob, "PUT", path, body("generic", "", nil)); r.Body["token_set"] != false {
		t.Errorf("the token came back: %s", r.Raw)
	}
}

func TestAWebhookWithoutATokenSendsNone(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	w := addWebhook(t, bob, "Home script", webhookAddress, "")
	mustDo(t, bob, "POST", webhookPath(w["id"], "/test"), nil)
	if got := e.receiver.messages(); len(got) != 1 || got[0].Header.Values("Authorization") != nil || w["token_set"] != false {
		t.Errorf("%v %+v", w, got)
	}
}

func TestWhatAWebhookAnswersIsItsStatusOnly(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	path := webhookPath(addWebhook(t, bob, "Home script", webhookAddress, webhookToken)["id"], "/test")
	const said = "said-by-the-receiver"
	var sent atomic.Int64
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
		ok     bool
		status float64
	}{
		{"200", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, said) }, true, 200},
		{"299", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(299) }, true, 299},
		{"401", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, said, http.StatusUnauthorized) }, false, 401},
		{"500", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, said, http.StatusInternalServerError) }, false, 500},
		{"a redirect is not followed", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+receiverHost+"/"+said, http.StatusTemporaryRedirect)
		}, false, 307},
		{"an endless answer", func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				n, err := w.Write([]byte(strings.Repeat(said, 100)))
				sent.Add(int64(n))
				if err != nil {
					return
				}
			}
		}, true, 200},
		{"no answer", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, false, 0},
	} {
		e.receiver.answers(tc.answer)
		r := mustDo(t, bob, "POST", path, nil)
		if r.Body["ok"] != tc.ok || r.Body["status"] != tc.status || len(r.Body) != 2 {
			t.Errorf("%s: %s", tc.name, r.Raw)
		}
		if n := len(e.receiver.messages()); n != 1 {
			t.Errorf("%s: %d requests", tc.name, n)
		}
		want := fmt.Sprintf("HTTP %v", tc.status)
		if tc.status == 0 {
			want = "no answer"
		}
		if a := auditOf(t, e, "webhook.test")[0]; a.Success != tc.ok || a.Target != "Home script" || a.Details != receiverHost+": "+want {
			t.Errorf("%s: audited %+v", tc.name, a)
		}
	}
	if n := sent.Load(); n > 16<<20 {
		t.Errorf("%d bytes of an endless answer were taken", n)
	}
	if strings.Contains(e.log.String(), said) {
		t.Error("the log holds what the receiver said")
	}
}

// Only a success moves the last success, and it is that of the address the
// webhook has now.
func TestTheLastSuccessOfAWebhook(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	id := addWebhook(t, bob, "Home script", webhookAddress, webhookToken)["id"]
	last := func() any { return webhookList(t, bob)[0]["last_success_at"] }
	refuses := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }

	e.receiver.answers(refuses)
	mustDo(t, bob, "POST", webhookPath(id, "/test"), nil)
	if last() != nil {
		t.Error("a refusal counts as a success")
	}
	e.receiver.answers(nil)
	mustDo(t, bob, "POST", webhookPath(id, "/test"), nil)
	worked := last()
	e.receiver.answers(refuses)
	mustDo(t, bob, "POST", webhookPath(id, "/test"), nil)
	if worked == nil || last() != worked {
		t.Errorf("a later refusal changed the last success: %v, then %v", worked, last())
	}
	mustDo(t, bob, "PUT", webhookPath(id, ""), map[string]any{"name": "Renamed", "format": "generic"})
	if last() != worked {
		t.Error("another name forgets the last success")
	}
	mustDo(t, bob, "PUT", webhookPath(id, ""), newWebhook("Renamed", webhookAddress+"2", webhookToken))
	if last() != nil {
		t.Error("another address keeps the last success")
	}

	// The address changes while a test is under way.
	again := e.signedIn("bob")
	e.receiver.answers(func(http.ResponseWriter, *http.Request) {
		if r := again.do("PUT", webhookPath(id, ""), newWebhook("Renamed", webhookAddress+"3", webhookToken)); r.Status != 200 {
			t.Errorf("change: %d %s", r.Status, r.Raw)
		}
	})
	mustDo(t, bob, "POST", webhookPath(id, "/test"), nil)
	if last() != nil {
		t.Error("the success of the former address is that of the new one")
	}
}

func TestAWebhookReachesPublicAddressesOnly(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	inside := strings.TrimPrefix(e.receiver.URL, "https://")
	_, port, _ := strings.Cut(inside, ":")
	id := addWebhook(t, bob, "Inside", "https://inside.example.com/in", webhookToken)["id"]
	// The name is judged at each connection, by where it leads then.
	for _, to := range []string{"127.0.0.1:1", "10.0.0.5:443", "172.18.0.2:443", "192.168.1.10:443", "169.254.169.254:443", "100.64.0.1:443", "[::1]:" + port, "[fd00::1]:443", "[fe80::1]:443", "[::ffff:10.0.0.5]:443"} {
		e.receiver.leads("inside.example.com:443", to)
		if r := mustDo(t, bob, "POST", webhookPath(id, "/test"), nil); r.Body["ok"] != false || r.Body["status"] != float64(0) || strings.Contains(string(r.Raw), "public") {
			t.Errorf("%s: %s", to, r.Raw)
		}
	}
	if got := e.receiver.messages(); len(got) != 0 {
		t.Errorf("reached: %+v", got)
	}
	// And refused as soon as they are typed.
	for _, a := range []string{"http://" + receiverHost + "/in", "https://10.0.0.5/in", "https://127.0.0.1/in", "https://localhost/in", "https://[::1]/in", "https://marineris/in", "https://u:p@" + receiverHost + "/"} {
		if r := bob.do("POST", webhooksPath, newWebhook("Refused", a, "")); r.Status != 400 || !strings.HasPrefix(fmt.Sprint(r.Body["error"]), "address: ") {
			t.Errorf("%s: %d %s", a, r.Status, r.Raw)
		}
		if r := bob.do("PUT", webhookPath(id, ""), newWebhook("Refused", a, webhookToken)); r.Status != 400 || !strings.HasPrefix(fmt.Sprint(r.Body["error"]), "address: ") {
			t.Errorf("changed to %s: %d %s", a, r.Status, r.Raw)
		}
	}
	if got := webhookList(t, bob); len(got) != 1 || got[0]["name"] != "Inside" || got[0]["host"] != "inside.example.com" {
		t.Errorf("a refusal changed something: %v", got)
	}
}

func TestASavedTokenGoesOnlyWithItsAddress(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	w := addWebhook(t, bob, "Home script", webhookAddress, webhookToken)
	path := webhookPath(w["id"], "")
	const elsewhere = "https://" + receiverHost + "/elsewhere"

	r := bob.do("PUT", path, map[string]any{"name": "Home script", "format": "generic", "address": elsewhere})
	if r.Status != 400 || r.Body["error"] != "token: enter the token again, or remove it: the address changed" {
		t.Errorf("another address without the token: %d %s", r.Status, r.Raw)
	}
	sent := func() (uri, authorization string) {
		t.Helper()
		mustDo(t, bob, "POST", path+"/test", nil)
		got := e.receiver.messages()
		if len(got) != 1 {
			t.Fatalf("%d messages", len(got))
		}
		return got[0].URI, got[0].Header.Get("Authorization")
	}
	for _, tc := range []struct {
		what               string
		change             map[string]any
		uri, authorization string
	}{
		{"nothing", map[string]any{}, webhookSecret, "Bearer " + webhookToken},
		{"the same address typed again", map[string]any{"address": webhookAddress}, webhookSecret, "Bearer " + webhookToken},
		{"the token", map[string]any{"token": "other"}, webhookSecret, "Bearer other"},
		{"both", map[string]any{"address": elsewhere, "token": "third"}, "/elsewhere", "Bearer third"},
		{"the address, and no token", map[string]any{"address": webhookAddress, "token": ""}, webhookSecret, ""},
		{"the address of one without a token", map[string]any{"address": elsewhere}, "/elsewhere", ""},
		{"a token added", map[string]any{"token": "fourth"}, "/elsewhere", "Bearer fourth"},
		{"the token removed", map[string]any{"token": ""}, "/elsewhere", ""},
	} {
		tc.change["name"], tc.change["format"] = "Home script", "generic"
		r := mustDo(t, bob, "PUT", path, tc.change)
		if r.Body["token_set"] != (tc.authorization != "") {
			t.Errorf("%s: %s", tc.what, r.Raw)
		}
		if uri, authorization := sent(); uri != tc.uri || authorization != tc.authorization {
			t.Errorf("%s: sent to %s with %q", tc.what, uri, authorization)
		}
	}
}

func TestAWebhookIsRefusedWithTheFieldThatIsWrong(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	addWebhook(t, bob, "Taken", webhookAddress, "")
	for want, change := range map[string]map[string]any{
		"name: must be":        {"name": "<b>"},
		"name: ":               {"name": ""},
		"format: must be one":  {"format": "smoke"},
		"address: is required": {"address": ""},
		"token: must be":       {"token": "a b"},
	} {
		body := newWebhook("New", webhookAddress, "")
		for k, v := range change {
			body[k] = v
		}
		if r := bob.do("POST", webhooksPath, body); r.Status != 400 || !strings.HasPrefix(fmt.Sprint(r.Body["error"]), want) {
			t.Errorf("%v: %d %s", change, r.Status, r.Raw)
		}
	}
	if r := bob.do("POST", webhooksPath, newWebhook("taken", webhookAddress, "")); r.Status != 409 {
		t.Errorf("a name taken: %d %s", r.Status, r.Raw)
	}
	other := addWebhook(t, bob, " Other ", webhookAddress, "")
	if other["name"] != "Other" {
		t.Errorf("the name is %q", other["name"])
	}
	if r := bob.do("PUT", webhookPath(other["id"], ""), map[string]any{"name": "TAKEN", "format": "generic"}); r.Status != 409 {
		t.Errorf("changed to a name taken: %d %s", r.Status, r.Raw)
	}
}

func TestADeletedWebhookIsGone(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	id := addWebhook(t, bob, "Home script", webhookAddress, webhookToken)["id"]
	mustDo(t, bob, "DELETE", webhookPath(id, ""), nil)
	if got := webhookList(t, bob); len(got) != 0 {
		t.Errorf("still there: %v", got)
	}
	for _, r := range []resp{
		bob.do("DELETE", webhookPath(id, ""), nil),
		bob.do("POST", webhookPath(id, "/test"), nil),
		bob.do("PUT", webhookPath(id, ""), newWebhook("Back", webhookAddress, "")),
	} {
		if r.Status != 404 {
			t.Errorf("%d %s", r.Status, r.Raw)
		}
	}
	if got := e.receiver.messages(); len(got) != 0 {
		t.Errorf("sent: %v", got)
	}
}

// Changing where messages go needs a fresh proof of identity.
func TestAWebhookChangesAfterAStepUp(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	id := addWebhook(t, bob, "Home script", webhookAddress, webhookToken)["id"]
	e.stale(bob)
	for _, r := range []resp{
		bob.do("POST", webhooksPath, newWebhook("Another", webhookAddress, "")),
		bob.do("PUT", webhookPath(id, ""), newWebhook("Changed", webhookAddress, "")),
		bob.do("DELETE", webhookPath(id, ""), nil),
	} {
		if r.Status != 403 || r.code() != "reauth_required" {
			t.Errorf("%d %s", r.Status, r.Raw)
		}
	}
	if got := webhookList(t, bob); len(got) != 1 || got[0]["name"] != "Home script" {
		t.Errorf("changed: %v", got)
	}
}

func TestTheWebhooksAreForAdministrators(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	id := addWebhook(t, e.signedIn("bob"), "Home script", webhookAddress, webhookToken)["id"]
	carol := e.signedIn("carol")
	for _, r := range []resp{
		carol.do("GET", webhooksPath, nil),
		carol.do("POST", webhooksPath, newWebhook("Mine", webhookAddress, "")),
		carol.do("PUT", webhookPath(id, ""), newWebhook("Mine", webhookAddress, "")),
		carol.do("DELETE", webhookPath(id, ""), nil),
		carol.do("POST", webhookPath(id, "/test"), nil),
	} {
		if r.Status != 403 || r.code() != "not_allowed" {
			t.Errorf("%d %s", r.Status, r.Raw)
		}
	}
	if got := e.receiver.messages(); len(got) != 0 {
		t.Errorf("sent: %v", got)
	}
}

func TestTheAddressAndTheTokenOfAWebhookAreNeverShown(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	var answers []string
	keep := func(r resp) resp {
		answers = append(answers, string(r.Raw))
		return r
	}
	id := keep(bob.do("POST", webhooksPath, newWebhook("Home script", webhookAddress, webhookToken))).Body["id"]
	path := webhookPath(id, "")
	keep(bob.do("POST", path+"/test", nil))
	e.receiver.answers(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, r.RequestURI+r.Header.Get("Authorization"), http.StatusInternalServerError)
	})
	keep(bob.do("POST", path+"/test", nil))
	e.receiver.answers(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	keep(bob.do("POST", path+"/test", nil))
	keep(bob.do("PUT", path, newWebhook("Home script", "https://nowhere.example.com"+webhookSecret, webhookToken)))
	keep(bob.do("POST", path+"/test", nil)) // a name that leads nowhere
	keep(bob.do("PUT", path, map[string]any{"name": "Home script", "format": "generic", "address": "https://nowhere.example.com/other-s3cret", "token": ""}))
	keep(bob.do("PUT", path, map[string]any{"name": "Home script", "format": "generic", "token": webhookToken}))
	for _, bad := range []string{"https://s3cret", "https://u:s3cret@a.b/", "https://a.b:s3cret/", "http://a.b/s3cret", "https://a.b/s3cret%zz"} {
		keep(bob.do("POST", webhooksPath, newWebhook("Bad", bad, "")))
	}
	keep(bob.do("POST", webhooksPath, newWebhook("Bad", webhookAddress, "s3cret with a space")))
	keep(bob.do("GET", webhooksPath, nil))
	keep(bob.do("DELETE", path, nil))
	keep(bob.do("GET", "/api/audit", nil))
	keep(bob.do("GET", "/api/overview", nil))

	for what, text := range map[string]string{"an answer": strings.Join(answers, "\n"), "the log": e.log.String()} {
		for _, secret := range []string{"s3cret", "Bearer", "nowhere.example.com/", "no such host", "EOF"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %q", what, secret)
			}
		}
	}

	// The audit log says who changed what, with the name and the host.
	var got []string
	for _, action := range []string{"webhook.add", "webhook.change", "webhook.delete"} {
		for _, a := range auditOf(t, e, action) {
			got = append(got, fmt.Sprintf("%s %s %s %v: %s", a.Actor, a.Action, a.Target, a.Success, a.Details))
		}
	}
	want := []string{
		"bob webhook.add Home script true: hooks.example.com",
		"bob webhook.change Home script true: nowhere.example.com; token changed",
		"bob webhook.change Home script true: nowhere.example.com; address changed; token removed",
		"bob webhook.change Home script true: hooks.example.com → nowhere.example.com; address changed",
		"bob webhook.delete Home script true: nowhere.example.com",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("audited:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// What the database holds of a webhook says neither its address nor its token,
// and opens in its own row only.
func TestAWebhookIsSealedInItsRow(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	one := addWebhook(t, bob, "One", webhookAddress, webhookToken)["id"]
	two := addWebhook(t, bob, "Two", "https://two.example.com/", "")["id"]
	db := e.openDB()
	var stored string
	if err := db.QueryRow(`SELECT group_concat(name || format || target) FROM webhooks`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "s3cret") || strings.Contains(stored, receiverHost) {
		t.Errorf("stored in clear: %s", stored)
	}
	if _, err := db.Exec(`UPDATE webhooks SET target = (SELECT target FROM webhooks WHERE id = ?) WHERE id = ?`, one, two); err != nil {
		t.Fatal(err)
	}
	// One that cannot be read is listed without a host, sends nothing, and can
	// be given its address again.
	for _, w := range webhookList(t, bob) {
		if w["id"] == two && (w["host"] != "" || w["token_set"] != false) {
			t.Errorf("opened in another row: %v", w)
		}
	}
	if r := bob.do("POST", webhookPath(two, "/test"), nil); r.Status != 409 || r.code() != "unreadable" {
		t.Errorf("test: %d %s", r.Status, r.Raw)
	}
	if got := e.receiver.messages(); len(got) != 0 {
		t.Errorf("sent: %v", got)
	}
	if r := bob.do("PUT", webhookPath(two, ""), map[string]any{"name": "Two", "format": "generic"}); r.Status != 400 || r.Body["error"] != "address: is required" {
		t.Errorf("changed without its address: %d %s", r.Status, r.Raw)
	}
	mustDo(t, bob, "PUT", webhookPath(two, ""), newWebhook("Two", webhookAddress, ""))
	if r := mustDo(t, bob, "POST", webhookPath(two, "/test"), nil); r.Body["ok"] != true {
		t.Errorf("test after the repair: %s", r.Raw)
	}
}
