package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// localWebhook is what the Owner's page sends for one of the local network.
func localWebhook(name, address string) map[string]any {
	b := newWebhook(name, address, "")
	b["local"] = true
	return b
}

// tested sends a test and returns why it was not sent, "" when it was received.
func tested(t *testing.T, e *env, c *client, id any) string {
	t.Helper()
	r := mustDo(t, c, "POST", webhookPath(id, "/test"), nil)
	n := len(e.receiver.messages())
	if r.Body["ok"] == true {
		if n != 1 || r.Body["why"] != nil {
			t.Errorf("a success, with %d messages: %s", n, r.Raw)
		}
		return ""
	}
	if n != 0 || r.Body["status"] != float64(0) {
		t.Errorf("a refusal, with %d messages: %s", n, r.Raw)
	}
	why, _ := r.Body["why"].(string)
	if why == "" {
		return "no answer"
	}
	return why
}

// serve puts a route on the server, whose requests the receiver gets as Caddy.
func serve(t *testing.T, e *env, r store.Route) *store.Route {
	t.Helper()
	r.Name, r.Kind = strings.ReplaceAll(r.Host+r.PathPrefix, "/", " "), store.RouteStatic
	r.Hub.Visibility = store.HubHidden
	if err := e.store.CreateRoute(t.Context(), &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func TestAWebhookOnARouteOfThisServer(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	route := serve(t, e, store.Route{Host: "ntfy.example.com", Auth: store.AuthNone, Enabled: true})
	change := func(do func(*store.Route)) {
		t.Helper()
		do(route)
		if err := e.store.UpdateRoute(t.Context(), route); err != nil {
			t.Fatal(err)
		}
	}
	// No name leads there: it goes straight to Caddy.
	w := addWebhook(t, bob, "Phone", "https://ntfy.example.com/s3cret", webhookToken)
	if w["place"] != "route" {
		t.Errorf("added: %v", w)
	}
	if why := tested(t, e, bob, w["id"]); why != "" {
		t.Errorf("a Public route: %s", why)
	}
	// Judged again at each send.
	for _, auth := range []string{store.AuthAuthelia, store.AuthRestricted} {
		change(func(r *store.Route) { r.Auth = auth })
		if why := tested(t, e, bob, w["id"]); why != "its route is not Public" {
			t.Errorf("%s: %s", auth, why)
		}
	}
	if a := auditOf(t, e, "webhook.test")[0]; a.Success || a.Details != "ntfy.example.com: not sent, its route is not Public" {
		t.Errorf("audited: %+v", a)
	}
	change(func(r *store.Route) { r.Auth, r.Enabled = store.AuthNone, false })
	if why := tested(t, e, bob, w["id"]); why != "its route is turned off" {
		t.Errorf("turned off: %s", why)
	}
	// Another name leaves it the webhook of a route.
	mustDo(t, bob, "PUT", webhookPath(w["id"], ""), map[string]any{"name": "Renamed", "format": "generic", "local": false})
	if got := webhookList(t, bob)[0]; got["place"] != "route" {
		t.Errorf("renamed: %v", got)
	}
	change(func(r *store.Route) { r.Enabled = true })
	if why := tested(t, e, bob, w["id"]); why != "" {
		t.Errorf("turned on again: %s", why)
	}
	change(func(r *store.Route) { r.Host = "moved.example.com" })
	if why := tested(t, e, bob, w["id"]); why != "no route of this server has this host any more" {
		t.Errorf("another host: %s", why)
	}
	// The address typed again is judged as a new one.
	r := mustDo(t, bob, "PUT", webhookPath(w["id"], ""), map[string]any{"name": "Renamed", "format": "generic", "address": "https://ntfy.example.com/s3cret"})
	if r.Body["place"] != "internet" {
		t.Errorf("typed again: %s", r.Raw)
	}
}

// The longest path that matches decides, as in Caddy.
func TestAWebhookOnAPartOfAHost(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	bob := e.signedIn("bob")
	serve(t, e, store.Route{Host: "app.example.com", PathPrefix: "/hooks", Auth: store.AuthNone, Enabled: true})
	serve(t, e, store.Route{Host: "app.example.com", PathPrefix: "/hooks/private", Auth: store.AuthAuthelia, Enabled: true})
	for path, want := range map[string]string{
		"/hooks/a":         "",
		"/hooks/private/a": "its route is not Public",
		"/other":           "no route of this host serves this path",
	} {
		id := addWebhook(t, bob, "At"+strings.ReplaceAll(path, "/", " "), "https://app.example.com"+path, "")["id"]
		if why := tested(t, e, bob, id); why != want {
			t.Errorf("%s: %s", path, why)
		}
	}
	// ntfy is written to at the root, whatever the topic.
	body := newWebhook("Topic", "https://app.example.com/hooks", "")
	body["format"] = "ntfy"
	if why := tested(t, e, bob, mustDo(t, bob, "POST", webhooksPath, body).Body["id"]); why != "no route of this host serves this path" {
		t.Errorf("a topic: %s", why)
	}
}

func TestNoWebhookOnTheWebInterfaceNorAPortal(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	id := addWebhook(t, owner, "Later", "https://later.example.com/in", "")["id"]
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	for _, host := range []string{uiHost, "auth.example.com", "AUTH.example.com:443"} {
		for _, body := range []map[string]any{newWebhook("Refused", "https://"+host+"/in", ""), localWebhook("Refused", "http://"+host+"/in")} {
			if r := owner.do("POST", webhooksPath, body); r.Status != 400 || r.Body["error"] != "address: must not be on the host of the web interface or of a sign-in portal" {
				t.Errorf("%v: %d %s", body, r.Status, r.Raw)
			}
		}
	}
	// A host that becomes the portal's is refused at the next send.
	setPortalSubdomain(t, owner, "later")
	if why := tested(t, e, owner, id); why != "this host is the one of the web interface or of a sign-in portal" {
		t.Errorf("a portal: %s", why)
	}
}

func TestOnlyTheOwnerAddsOrChangesALocalWebhook(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner, bob := e.signedIn(testUser), e.signedIn("bob")
	const nas = "http://nas/s3cret"
	refused := func(what string, r resp) {
		t.Helper()
		if r.Status != 403 || r.code() != "not_allowed" || r.Body["error"] != "only the Owner adds or changes a webhook on the local network" {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	refused("added by an Administrator", bob.do("POST", webhooksPath, localWebhook("Mine", nas)))
	public := addWebhook(t, bob, "Public", webhookAddress, "")["id"]
	refused("made local", bob.do("PUT", webhookPath(public, ""), localWebhook("Public", nas)))

	w := mustDo(t, owner, "POST", webhooksPath, localWebhook("Home", nas)).Body
	if w["place"] != "local" || w["scheme"] != "http" || w["host"] != "nas" {
		t.Errorf("added: %v", w)
	}
	path := webhookPath(w["id"], "")
	refused("renamed", bob.do("PUT", path, map[string]any{"name": "Other", "format": "generic"}))
	refused("led elsewhere", bob.do("PUT", path, map[string]any{"name": "Home", "format": "generic", "address": webhookAddress, "local": false}))
	if a := auditOf(t, e, "not_allowed"); len(a) != 4 || a[0].Actor != "bob" || a[0].Target != "Home" || a[0].Success {
		t.Errorf("refusals audited: %+v", a)
	}
	for _, got := range webhookList(t, bob) {
		if got["name"] == "Home" && got["place"] != "local" || got["name"] == "Public" && got["place"] != "internet" || got["name"] == "Mine" {
			t.Errorf("a refusal changed something: %v", got)
		}
	}

	// Any Administrator tests and deletes it.
	e.receiver.leads("nas:80", strings.TrimPrefix(e.receiver.URL, "https://"))
	mustDo(t, bob, "POST", path+"/test", nil)
	mustDo(t, owner, "PUT", path, map[string]any{"name": "Home", "format": "generic", "address": webhookAddress, "local": false})
	mustDo(t, owner, "PUT", path, localWebhook("Home", nas))
	mustDo(t, bob, "DELETE", path, nil)
	if a := auditOf(t, e, "webhook.add"); a[0].Details != "nas; on the local network" {
		t.Errorf("audited: %+v", a[0])
	}
	a := auditOf(t, e, "webhook.change")
	if len(a) != 2 || a[1].Details != "nas → hooks.example.com; address changed; no longer on the local network" || a[0].Details != "hooks.example.com → nas; address changed; now on the local network" {
		t.Errorf("audited: %+v", a)
	}
}

func TestALocalWebhookReachesTheLocalNetworkOnly(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	id := mustDo(t, owner, "POST", webhooksPath, localWebhook("Home", "https://nas.example.com/in")).Body["id"]
	inside := strings.TrimPrefix(e.receiver.URL, "https://")
	leads := func(to string) { e.receiver.leads("nas.example.com:443", to) }
	leads(inside) // as if it were of the local network
	if why := tested(t, e, owner, id); why != "" {
		t.Fatalf("the local network: %s", why)
	}
	const refusal = "this host does not lead to the local network, or leads to a network of Docker"
	// The name is judged at each connection, by where it leads then.
	for _, to := range []string{"127.0.0.1:1", "[::1]:443", "[::ffff:127.0.0.1]:1", "0.0.0.0:443", "169.254.169.254:80", "[fe80::1]:443", "1.1.1.1:443",
		"172.17.0.1:443", "172.18.0.2:443", "[::ffff:172.18.0.2]:443", "[fd42:4110:6713::2]:443", "[64:ff9b::ac12:2]:443"} {
		leads(to)
		if why := tested(t, e, owner, id); why != refusal {
			t.Errorf("%s: %s", to, why)
		}
	}
	leads(inside)

	// Docker's networks are those of the moment, or the last ones known.
	docks := func(err error, subnets ...string) {
		e.docker.mu.Lock()
		defer e.docker.mu.Unlock()
		n := docker.Network{Name: "all"}
		for _, s := range subnets {
			n.Subnets = append(n.Subnets, netip.MustParsePrefix(s))
		}
		e.docker.networks, e.docker.networksErr = []docker.Network{n}, err
	}
	docks(nil, "172.17.0.0/16", "127.0.0.0/8")
	if why := tested(t, e, owner, id); why != refusal {
		t.Errorf("a new network of Docker: %s", why)
	}
	docks(errors.New("no Docker"))
	if why := tested(t, e, owner, id); why != refusal {
		t.Errorf("the same, while Docker does not answer: %s", why)
	}
	docks(nil, "172.17.0.0/16")
	if why := tested(t, e, owner, id); why != "" {
		t.Errorf("without that network: %s", why)
	}

	// A redirect is an answer, not followed.
	e.receiver.answers(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+receiverHost+"/", http.StatusTemporaryRedirect)
	})
	if r := mustDo(t, owner, "POST", webhookPath(id, "/test"), nil); r.Body["ok"] != false || r.Body["status"] != float64(307) || len(e.receiver.messages()) != 1 {
		t.Errorf("a redirect: %s", r.Raw)
	}
	for _, a := range []string{"http://127.0.0.1/", "http://localhost/", "http://169.254.169.254/", "http://[::1]/", "http://1.1.1.1/"} {
		if r := owner.do("POST", webhooksPath, localWebhook("Refused", a)); r.Status != 400 || r.Body["error"] != "address: must be on the local network: not this server nor the internet" {
			t.Errorf("%s: %d %s", a, r.Status, r.Raw)
		}
	}
}

// A network of Docker may have public addresses: neither a webhook nor the Heartbeat
// reaches it as the internet, also while Docker does not answer.
func TestTheInternetIsNoneOfDockersNetworks(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	id := addWebhook(t, owner, "Public", webhookAddress, "")["id"]
	reaches := func(what string, want bool) {
		t.Helper()
		if why := tested(t, e, owner, id); (why == "") != want {
			t.Errorf("a webhook, %s: %q", what, why)
		}
		if got := saveHeartbeat(t, owner, "https://"+receiverHost+"/beat", false).Call.OK; got != want {
			t.Errorf("the Heartbeat, %s: %v", what, got)
		}
		e.receiver.messages()
	}
	docks := func(err error, subnet string) {
		e.docker.mu.Lock()
		defer e.docker.mu.Unlock()
		e.docker.networks, e.docker.networksErr = []docker.Network{{Name: "all", Subnets: []netip.Prefix{netip.MustParsePrefix(subnet)}}}, err
	}
	docks(errors.New("no Docker"), "127.0.0.0/8") // the receiver is there
	e.rounds()
	reaches("without any list", true)
	docks(nil, "127.0.0.0/8")
	e.rounds(time.Minute)
	reaches("on a network of Docker", false)
	docks(errors.New("no Docker"), "127.0.0.0/8")
	e.rounds(2 * time.Minute)
	reaches("the same, by the last list", false)
	docks(nil, "2001:db8::/64")
	e.rounds(4 * time.Minute)
	reaches("without that network", true)
}

// Nothing goes to the local network before Docker has said once which networks
// are its own; the watch asks it, so that the list is there when Docker stops.
func TestALocalWebhookWaitsForDockersNetworks(t *testing.T) {
	t.Parallel()
	for _, watched := range []bool{false, true} {
		e := usersEnv(t)
		owner := e.signedIn(testUser)
		id := mustDo(t, owner, "POST", webhooksPath, localWebhook("Home", "https://nas/in")).Body["id"]
		e.receiver.leads("nas:443", strings.TrimPrefix(e.receiver.URL, "https://"))
		if watched {
			e.rounds()
		}
		e.docker.mu.Lock()
		e.docker.networksErr = errors.New("no Docker")
		e.docker.mu.Unlock()
		want := "Docker does not answer, and its networks have to be known to refuse them"
		// The receiver's certificate does not name "nas": the connection was made.
		if watched {
			want = "the certificate of this host is not valid, or not trusted"
		}
		if why := tested(t, e, owner, id); why != want {
			t.Errorf("watched %v: %s", watched, why)
		}
	}
}

// What a refusal says holds neither the address nor where it leads.
func TestTheReasonsOfAWebhookGiveNothingAway(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	var said []string
	for i, address := range []string{"http://nas/s3cret", "http://10.1.2.3/s3cret"} {
		id := mustDo(t, owner, "POST", webhooksPath, localWebhook(fmt.Sprintf("Home %d", i), address)).Body["id"]
		e.receiver.leads("nas:80", "172.18.0.9:80")
		e.receiver.leads("10.1.2.3:80", "172.18.0.9:80")
		said = append(said, string(mustDo(t, owner, "POST", webhookPath(id, "/test"), nil).Raw))
	}
	said = append(said, string(mustDo(t, owner, "GET", "/api/audit", nil).Raw), e.log.String())
	for _, text := range said {
		if i := slices.IndexFunc([]string{"s3cret", "172.18.0.9"}, func(s string) bool { return strings.Contains(text, s) }); i >= 0 {
			t.Errorf("told: %s", text)
		}
	}
}
