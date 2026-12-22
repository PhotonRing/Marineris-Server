package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/golden"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	caddyOverridePath = "/api/config/overrides/caddy"
	caddyPreviewPath  = "/api/config/components/caddy/preview"
)

func op(action, anchor, payload string) string {
	return fmt.Sprintf(`{"action": %q, "anchor": %q, "payload": %s}`, action, anchor, payload)
}

func ops(o ...string) string { return "[" + strings.Join(o, ",\n") + "]" }

// addSite is an added site for a host, answering with a text.
func addSite(host string) string {
	return op("add_route", "server:edge", fmt.Sprintf(`{"match": [{"host": [%q]}], "handle": [{"handler": "static_response", "body": "hello"}]}`, host))
}

// caddyEnv has the routes app (Authelia, rate limited), docs (Public) and off
// (disabled) on example.com, and CrowdSec on.
func caddyEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e, owner := restrictedEnv(t)
	e.addUser("bob", store.GroupAdmins)
	app := routeTo("app", "container", map[string]any{"container": "web", "port": 80})
	app["auth"], app["rate_limit"] = "authelia", map[string]any{"events": 100, "window": "1m"}
	mustDo(t, owner, "POST", "/api/routes", app)
	mustDo(t, owner, "POST", "/api/routes", routeTo("docs", "spa", map[string]any{"folder": "docs"}))
	off := routeTo("off", "spa", map[string]any{"folder": "off"})
	off["enabled"] = false
	mustDo(t, owner, "POST", "/api/routes", off)
	e.settledLoads()
	return e, e.signedIn(testUser)
}

func mustSaveCaddy(t *testing.T, c *client, override string) {
	t.Helper()
	if r := c.do("PUT", caddyOverridePath, text(override)); r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
}

// loaded reads a value of the JSON last loaded into Caddy.
func (e *env) loaded(path ...string) any {
	e.t.Helper()
	e.srv.Wait()
	e.caddy.mu.Lock()
	defer e.caddy.mu.Unlock()
	var v any
	if err := json.Unmarshal(e.caddy.running, &v); err != nil {
		e.t.Fatal(err)
	}
	for _, k := range path {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func handlerNames(chain []map[string]any) string {
	var out []string
	for _, h := range chain {
		name := h["handler"].(string)
		if strings.Contains(asJSON(h), "forward-auth") {
			name = "authelia"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestSiteHandlersRunAfterTheProtectionsAndFollowTheirSite(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	mustSaveCaddy(t, owner, ops(
		op("add_handlers", "site:app.example.com", `[{"handler": "headers", "response": {"set": {"X-Robots-Tag": ["noindex"]}}}]`),
		op("add_handlers", "site:docs.example.com", `[{"handler": "encode", "encodings": {"gzip": {}}}]`),
		op("add_handlers", "site:app.example.com", `[{"handler": "request_body", "max_size": 1000}]`),
	))
	check := func(step string) {
		t.Helper()
		for site, want := range map[string]string{
			"app":  "rate_limit authelia headers request_body reverse_proxy",
			"docs": "headers encode subroute",
		} {
			if got := handlerNames(e.siteChain("site:" + site + ".example.com")); got != want {
				t.Errorf("%s, %s: %s, want %s", step, site, got, want)
			}
		}
	}
	check("saved")
	if !removesIdentity(e.siteChain("site:docs.example.com")[0]) {
		t.Error("docs: the client's identity headers reach the added handlers")
	}
	// Routes sorted before and between them come and go.
	var ids []any
	for _, name := range []string{"aaa", "bbb"} {
		ids = append(ids, mustDo(t, owner, "POST", "/api/routes", routeTo(name, "spa", map[string]any{"folder": name})).Body["id"])
	}
	check("routes added")
	if got := handlerNames(e.siteChain("site:aaa.example.com")); got != "headers subroute" {
		t.Errorf("another site changed: %s", got)
	}
	for _, id := range ids {
		if r := owner.do("DELETE", fmt.Sprintf("/api/routes/%v", id), nil); r.Status != 200 {
			t.Fatalf("delete: %d %s", r.Status, r.Raw)
		}
	}
	check("routes removed")
}

func TestAddedSitesAndServers(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	mustSaveCaddy(t, owner, ops(
		op("add_route", "server:edge", `{"match": [{"host": ["blog.other.org"], "path": ["/x/*"]}, {"host": ["new.example.com"]}],
			"handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "192.168.1.30:8080"}]}]}`),
		op("add_server", "app:http", `{"listen": [":80"], "routes": [{"match": [{"host": ["plain.other.org"]}], "handle": [{"handler": "static_response", "body": "{\"ok\": true}"}]}]}`),
		op("add_server", "app:http", `{"listen": [":8443"], "read_timeout": "10s", "routes": [{"match": [{"host": ["alt.other.org"]}], "handle": [{"handler": "file_server", "root": "/srv/static/alt"}]}]}`),
	))
	routes := e.loaded("apps", "http", "servers", "edge", "routes").([]any)
	added, last := routes[len(routes)-2].(map[string]any), routes[len(routes)-1]
	if !strings.Contains(asJSON(added), "blog.other.org") || added["terminal"] != true || !strings.Contains(asJSON(last), "404") {
		t.Errorf("last routes: %s, %s", asJSON(added), asJSON(last))
	}
	if first := added["handle"].([]any)[0].(map[string]any); !removesIdentity(first) {
		t.Errorf("the added site takes identity headers from the client: %s", asJSON(added))
	}
	servers := e.loaded("apps", "http", "servers").(map[string]any)
	http, alt := asJSON(servers["override-80"]), asJSON(servers["override-8443"])
	// Caddy puts every site's redirect to HTTPS on the server of port 80.
	if !strings.Contains(http, "plain.other.org") || strings.Contains(http, "404") {
		t.Errorf("port 80: %s", http)
	}
	if !strings.Contains(alt, "404") || !strings.Contains(alt, `"hide":[".*"]`) || !strings.Contains(alt, `"default_logger_name":"access"`) {
		t.Errorf("port 8443: %s", alt)
	}
}

func TestCertificateSettingsAreAddedToTheGeneratedOnes(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	before := e.loaded("apps", "tls", "automation", "policies").([]any)
	mustSaveCaddy(t, owner, ops(
		op("merge", "app:tls", `{"automation": {"policies": [
			{"subjects": ["nas.lan", "*.lab.lan"], "issuers": [{"module": "internal", "ca": "home"}]},
			{"subjects": ["blog.other.org"], "key_type": "p384"}]},
			"certificates": {"automate": ["blog.other.org"]}, "session_tickets": {"disabled": true}}`),
		op("merge", "app:pki", `{"certificate_authorities": {"home": {"name": "Home"}}}`),
	))
	after := e.loaded("apps", "tls", "automation", "policies").([]any)
	n := len(before)
	if len(after) != n+2 || asJSON(after[:n-1]) != asJSON(before[:n-1]) || asJSON(after[n+1]) != asJSON(before[n-1]) {
		t.Errorf("policies: %s\nbefore: %s", asJSON(after), asJSON(before))
	}
	// Without an issuer, the one of every other site.
	if got := after[n].(map[string]any)["issuers"]; asJSON(got) != asJSON(before[n-1].(map[string]any)["issuers"]) {
		t.Errorf("default issuer: %s", asJSON(got))
	}
	if got := asJSON(e.loaded("apps", "pki")); got != `{"certificate_authorities":{"home":{"install_trust":false,"name":"Home"}}}` {
		t.Errorf("pki: %s", got)
	}
	if got := asJSON(e.loaded("apps", "tls", "certificates")); got != `{"automate":["blog.other.org"]}` {
		t.Errorf("names: %s", got)
	}
	if r := owner.do("DELETE", caddyOverridePath, nil); r.Status != 200 || e.loaded("apps", "pki") != nil {
		t.Errorf("delete: %d %s", r.Status, r.Raw)
	}
}

// Every handler and matcher an Override may use.
const everything = `[
 {"handler": "crowdsec"},
 {"handler": "rate_limit", "rate_limits": {"override_x": {"key": "{http.request.remote.host}", "window": "1m", "max_events": 5}}},
 {"handler": "headers", "request": {"set": {"X-User": ["{http.auth.user.id}"]}, "delete": ["Cookie"], "replace": {"Accept": [{"search_regexp": "a{2,3}", "replace": "b"}]}},
  "response": {"add": {"X-A": ["1"]}, "deferred": true, "require": {"status_code": [2]}}},
 {"handler": "encode", "encodings": {"gzip": {"level": 5}, "zstd": {}}, "prefer": ["zstd"], "minimum_length": 256},
 {"handler": "authentication", "providers": {"http_basic": {"accounts": [{"username": "x", "password": "$2a$14$abcdefghijklmnopqrstuuJ9Zr0Zr0Zr0Zr0Zr0Zr0Zr0Zr0Zr0Zr"}]}}},
 {"handler": "subroute", "routes": [
  {"match": [{"path": ["/old/*"], "method": ["GET"], "header": {"X-A": ["1"]}, "header_regexp": {"X-B": {"name": "b", "pattern": "^b"}}, "query": {"q": ["1"]},
    "protocol": "https", "remote_ip": {"ranges": ["192.168.0.0/16"]}, "client_ip": {"ranges": ["10.0.0.0/8"]}, "not": [{"path_regexp": {"pattern": "^/a"}}]}],
   "handle": [{"handler": "rewrite", "strip_path_prefix": "/old", "path_regexp": [{"find": "a+", "replace": "b"}]}, {"handler": "request_body", "max_size": 1000}], "terminal": false},
  {"match": [{"path": ["/gone"]}], "handle": [{"handler": "error", "status_code": "410", "error": "gone"}]},
  {"match": [{"path": ["/files/*"]}], "handle": [{"handler": "file_server", "root": "/srv/static/files", "index_names": ["index.html"], "pass_thru": true}]},
  {"match": [{"path": ["/api/*"]}], "handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "api:3000"}], "flush_interval": -1,
    "headers": {"request": {"set": {"Host": ["{http.reverse_proxy.upstream.hostport}"]}}}, "rewrite": {"uri": "/v1{http.request.uri}"},
    "load_balancing": {"selection_policy": {"policy": "first"}, "try_duration": "5s"},
    "transport": {"protocol": "http", "dial_timeout": "3s", "versions": ["1.1"], "tls": {"server_name": "api.lan", "insecure_skip_verify": true}}}]}]},
 {"handler": "static_response", "status_code": 200, "headers": {"Content-Type": ["application/json"]}, "body": "{\"now\": \"{time.now.http}\"}", "close": true}
]`

func TestEveryAllowedHandlerIsAccepted(t *testing.T) {
	t.Parallel()
	_, owner := caddyEnv(t)
	noCrowdSec := strings.Replace(everything, ` {"handler": "crowdsec"},`, "", 1)
	r := owner.do("POST", caddyPreviewPath, map[string]any{"override": ops(op("add_handlers", "site:app.example.com", noCrowdSec))})
	if r.Status != 200 || r.Body["valid"] != true {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
}

func TestARefusedCaddyOverrideSaysWhereAndWhy(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	loads := e.settledLoads()
	handlers := func(h string) string { return ops(op("add_handlers", "site:docs.example.com", "["+h+"]")) }
	nested := func(h string) string {
		return handlers(`{"handler": "subroute", "routes": [{"handle": [` + h + `]}]}`)
	}
	nestedMatch := func(m string) string {
		return handlers(`{"handler": "subroute", "routes": [{"match": [` + m + `], "handle": [{"handler": "error"}]}]}`)
	}
	proxy := func(dial, more string) string {
		return handlers(fmt.Sprintf(`{"handler": "reverse_proxy", "upstreams": [{"dial": %q}]%s}`, dial, more))
	}
	route := func(match string) string {
		return ops(op("add_route", "server:edge", `{"match": `+match+`, "handle": [{"handler": "static_response"}]}`))
	}
	server := func(listen, host string) string {
		return ops(op("add_server", "app:http", `{"listen": `+listen+`, "routes": [{"match": [{"host": ["`+host+`"]}], "handle": [{"handler": "static_response"}]}]}`))
	}
	tls := func(p string) string { return ops(op("merge", "app:tls", p)) }
	policy := func(p string) string { return tls(`{"automation": {"policies": [` + p + `]}}`) }
	pki := func(ca string) string {
		return ops(op("merge", "app:pki", `{"certificate_authorities": {"home": `+ca+`}}`))
	}

	var refusals golden.Refusals
	for _, c := range []struct{ text, want string }{
		// The text.
		{`{}`, "must be a JSON list"},
		{`[]`, "empty"},
		{`  `, "empty"},
		{`[{]`, "not valid JSON"},
		{`[{"action": "merge"`, "not valid JSON"},
		{ops(addSite("a.other.org")) + `[]`, "single JSON list"},
		{`[{"action": "merge", "action": "merge"}]`, "[0].action: is given twice"},
		{`[{"action": "merge", "anchor": "app:tls"}]`, "operation 1: payload: is required"},
		{`[{"Action": "merge", "anchor": "app:tls", "payload": {}}]`, "Action: is not a field"},
		{ops(addSite("a.other.org"), op("merge", "admin", "{}")), "operation 2 (merge on admin): Caddy's admin endpoint"},
		{strings.Repeat(" ", caddy.MaxOverride) + "[]", "longer than"},
		{nested(strings.Repeat(`{"handler":"subroute","routes":[{"handle":[`, 9) + `{"handler":"error"}` + strings.Repeat(`]}]}`, 9)), "nested too deeply"},
		{ops(slices.Repeat([]string{addSite("a.other.org")}, 51)...), "more than 50"},

		// Targets.
		{ops(op("add_handlers", "marineris-ui", `[{"handler": "error"}]`)), "the Marineris web interface cannot be changed"},
		{ops(op("add_handlers", "site:"+uiHost, `[{"handler": "error"}]`)), "the Marineris web interface cannot be changed"},
		{ops(op("add_handlers", "authelia-portal", `[{"handler": "error"}]`)), "the Authelia portal cannot be changed"},
		{ops(op("add_handlers", "site:auth.example.com", `[{"handler": "error"}]`)), "the Authelia portal cannot be changed"},
		{ops(op("merge", "app:http", `{}`)), "not allowed"},
		{ops(op("merge", "app:crowdsec", `{}`)), "CrowdSec is set in the Settings"},
		{ops(op("merge", "server:edge", `{}`)), "not allowed"},
		{ops(op("add_route", "server:probe", `{}`)), "health check server"},
		{ops(op("replace", "site:docs.example.com", `[]`)), "not allowed"},
		{ops(op("add_handlers", "site:gone.example.com", `[{"handler": "error"}]`)), "no such site"},
		{ops(op("add_handlers", "site:off.example.com", `[{"handler": "error"}]`)), "no such site"},

		// What Caddy would refuse, and write to its log.
		{nestedMatch(`{"client_ip": {"ranges": ["10.0.0.0/33"]}}`), "client_ip.ranges[0]: must be an IP address or a range"},
		{nestedMatch(`{"remote_ip": {"ranges": ["private"]}}`), "remote_ip.ranges[0]: must be an IP address or a range"},
		{nestedMatch(`{"host": ["*"]}`), "host[0]: "},
		{nestedMatch(`{"method": ["get"]}`), "method[0]: must be a method in capitals"},
		{nestedMatch(`{"protocol": "gopher"}`), "protocol: must be one of"},
		{nestedMatch(`{"path_regexp": {"name": "a.b", "pattern": "a"}}`), "path_regexp.name: must be"},

		// Hosts and ports.
		{route(`[]`), "payload.match: is required"},
		{route(`[{"path": ["/"]}]`), "match[0].host: is required"},
		{route(`[{"host": ["a.other.org"]}, {"path": ["/"]}]`), "match[1].host: is required"},
		{route(`[{"host": []}]`), "match[0].host: is required"},
		{route(`[{"not": [{"host": ["a.other.org"]}]}]`), "match[0].host: is required"},
		{route(`[{"path_regexp": {"pattern": "."}}]`), "match[0].host: is required"},
		{route(`[{"host": ["*.other.org"]}]`), "without wildcard"},
		{route(`[{"host": ["App.example.com"]}]`), "lowercase"},
		{route(`[{"host": ["app.example.com."]}]`), "not valid"},
		{route(`[{"host": ["app.example.com:443"]}]`), "not valid"},
		{route(`[{"host": ["{http.request.host}"]}]`), "must not contain a placeholder"},
		{route(`[{"host": ["10.0.0.1"]}]`), "not an IP address"},
		{route(`[{"host": ["app.example.com"]}]`), `used by the route "app"`},
		{route(`[{"host": ["off.example.com"]}]`), `used by the route "off"`},
		{route(`[{"host": ["` + uiHost + `"]}]`), "used by the Marineris web interface"},
		{route(`[{"host": ["auth.example.com"]}]`), "used by the Authelia portal"},
		{route(`[{"host": ["a.other.org"], "expression": "true"}]`), "expression: is not a field"},
		{route(`[{"host": ["a.other.org"], "file": {"root": "/"}}]`), "file: is not a field"},
		{server(`[":443"]`, "a.other.org"), "port 443"},
		{server(`[":2020"]`, "a.other.org"), "used by Marineris"},
		{server(`[":8000-9000"]`, "a.other.org"), "must be one"},
		{server(`["0.0.0.0:8443"]`, "a.other.org"), "must be one"},
		{server(`["udp/:8443"]`, "a.other.org"), "must be one"},
		{server(`["unix//run/caddy-admin/x.sock"]`, "a.other.org"), "must be one"},
		{server(`[":08443"]`, "a.other.org"), "must be one"},
		{server(`[":8443", ":8444"]`, "a.other.org"), "must be one"},
		{server(`[":8443"]`, "app.example.com"), "used by the route"},
		{ops(op("add_server", "app:http", `{"listen": [":8443"], "routes": []}`)), "routes: is empty"},
		{ops(op("add_server", "app:http", `{"listen": [":8443"], "routes": [], "trusted_proxies": {}}`)), "trusted_proxies: is not a field"},

		// The page of a banned visitor.
		{ops(op("add_server", "app:http", `{"listen": [":8443"], "routes": [], "errors": {"routes": []}}`)), "payload.errors: error answers are set by Marineris only"},
		{handlers(`{"handler": "subroute", "routes": [], "errors": {"routes": []}}`), "payload[0].errors: error answers are set by Marineris only"},
		{ops(op("merge", "server:edge", `{"errors": {"routes": []}}`)), "payload.errors: error answers are set by Marineris only"},

		// Handlers.
		{handlers(`{"handler": "templates"}`), "is not a handler"},
		{handlers(`{"handler": "vars", "client_ip": "1.1.1.1"}`), "is not a handler"},
		{handlers(`{"handler": "invoke", "name": "x"}`), "is not a handler"},
		{nested(`{"handler": "acme_server"}`), "payload[0].routes[0].handle[0].handler"},
		{handlers(`{"handler": "headers", "@id": "marineris-ui"}`), "anchors are set by Marineris"},
		{handlers(`{"handler": "headers", "\u0040id": "x"}`), "anchors are set by Marineris"},
		{handlers(`{"handler": "crowdsec"}`), "CrowdSec is off"},
		{handlers(`{"handler": "static_response", "body": "{file./data/caddy/key}"}`), "{file./data/caddy/key} is refused"},
		{handlers(`{"handler": "static_response", "body": "{{env.HOME}"}`), "{env.HOME} is refused"},
		{handlers(`{"handler": "static_response", "headers": {"{env.HOME}": ["x"]}}`), "must not contain a placeholder"},
		{handlers(`{"handler": "headers", "request": {"set": {"Remote-User": ["admin"]}}}`), "set by the sign-in only"},
		{nested(`{"handler": "headers", "request": {"add": {"remote_groups": ["admins"]}}}`), "set by the sign-in only"},
		{handlers(`{"handler": "headers", "request": {"replace": {"REMOTE-USER": [{"search": "a", "replace": "b"}]}}}`), "set by the sign-in only"},
		{handlers(`{"handler": "headers", "request": {"delete": ["Remote-*"]}}`), "not a header name"},
		{handlers(`{"handler": "headers", "request": {"delete": ["*"]}}`), "not a header name"},
		{proxy("api:80", `, "headers": {"request": {"set": {"Remote-Email": ["x"]}}}`), "set by the sign-in only"},
		{proxy("0123456789ab:8080", ""), "looks like the ID of a container"},
		{proxy("marineris:8080", ""), "one of Marineris's own services"},
		{proxy("marineris-authelia:9091", ""), "one of Marineris's own services"},
		{proxy("socket-proxy:2375", ""), "one of Marineris's own services"},
		{proxy("127.0.0.1:2020", ""), "loopback"},
		{proxy("localhost:2020", ""), "localhost"},
		{proxy("unix//run/caddy-admin/admin.sock", ""), "upstreams[0].dial"},
		{proxy("api", ""), "host:port"},
		{proxy("{http.request.header.X}:80", ""), "must not contain a placeholder"},
		{proxy("api:80", `, "dynamic_upstreams": {"source": "a"}`), "dynamic_upstreams: is not a field"},
		{proxy("api:80", `, "handle_response": []`), "handle_response: is not a field"},
		{proxy("api:80", `, "transport": {"protocol": "fastcgi"}`), "must be one of: http"},
		{proxy("api:80", `, "transport": {"protocol": "http", "forward_proxy_url": "http://x"}`), "forward_proxy_url: is not a field"},
		{proxy("api:80", `, "transport": {"protocol": "http", "resolver": {}}`), "resolver: is not a field"},
		{handlers(`{"handler": "file_server", "root": "/data"}`), "must be a static folder"},
		{handlers(`{"handler": "file_server", "root": "/srv/static"}`), "must be a static folder"},
		{handlers(`{"handler": "file_server", "root": "/srv/static/../../data"}`), "must be a static folder"},
		{handlers(`{"handler": "file_server"}`), "root: is required"},
		{handlers(`{"handler": "file_server", "root": "/srv/static/a", "browse": {"template_file": "/x"}}`), "browse: is not a field"},
		{handlers(`{"handler": "rate_limit", "rate_limits": {"marineris_login": {"window": "1s", "max_events": 100000}}}`), "must be named"},
		{handlers(`{"handler": "authentication", "providers": {"http_basic": {"accounts": [{"username": "x", "password": "secret"}]}}}`), "bcrypt hash"},
		{handlers(`{"handler": "static_response", "status_code": 99}`), "between 100 and 599"},
		{ops(op("add_handlers", "site:docs.example.com", `[]`)), "has no handler"},

		// Certificates.
		{policy(`{"issuers": [{"module": "internal"}]}`), "subjects: is required"},
		{policy(`{"subjects": []}`), "subjects: is empty"},
		{policy(`{"subjects": ["app.example.com"]}`), "used by the route"},
		{policy(`{"subjects": ["*.example.com"]}`), "overlaps the domain example.com"},
		{policy(`{"subjects": ["*.com"]}`), "fully-qualified"},
		{policy(`{"subjects": ["a.other.org"]}, {"subjects": ["a.other.org"]}`), "already has a policy"},
		{policy(`{"subjects": ["a.other.org"], "on_demand": true}`), "on_demand: is not a field"},
		{policy(`{"subjects": ["a.other.org"], "storage": {}}`), "storage: is not a field"},
		{policy(`{"subjects": ["a.other.org"], "get_certificate": []}`), "get_certificate: is not a field"},
		{policy(`{"subjects": ["a.other.org"], "issuers": [{"module": "zerossl"}]}`), `must be "acme" or`},
		{policy(`{"subjects": ["a.other.org"], "issuers": [{"module": "acme", "ca": "http://ca.lan"}]}`), "https://"},
		{policy(`{"subjects": ["a.other.org"], "issuers": [{"module": "acme", "trusted_roots_pem_files": ["/x"]}]}`), "trusted_roots_pem_files: is not a field"},
		{policy(`{"subjects": ["a.other.org"], "issuers": [{"module": "acme", "challenges": {"dns": {}}}]}`), "dns: is not a field"},
		{tls(`{"automation": {"on_demand": {"ask": "http://x"}}}`), "on_demand: is not a field"},
		{tls(`{"certificates": {"load_files": []}}`), "load_files: is not a field"},
		{tls(`{"certificates": {"automate": ["app.example.com"]}}`), "used by the route"},
		{tls(`{"dns": {}}`), "dns: is not a field"},
		{tls(`{"session_tickets": {"key_source": {}}}`), "key_source: is not a field"},
		{pki(`{"install_trust": true}`), "must be false"},
		{pki(`{"root": {"certificate": "/x"}}`), "root: is not a field"},
		{pki(`{"storage": {}}`), "storage: is not a field"},
		{ops(op("merge", "app:pki", `{"certificate_authorities": {"../certificates": {}}}`)), "lowercase letters"},
	} {
		r := owner.do("PUT", caddyOverridePath, text(c.text))
		if r.Status != 400 || r.code() != "override_refused" || !strings.Contains(problem(r), c.want) {
			t.Errorf("%.200s\n  want %q, got %d %s", c.text, c.want, r.Status, problem(r))
		}
		refusals.Add(c.text, errors.New(problem(r)))
	}
	refusals.Compare(t, "testdata/caddy-override-refusals.golden.json")
	twice := strings.TrimSuffix(server(`[":8443"]`, "a.other.org"), "]") + "," + strings.TrimPrefix(server(`[":8443"]`, "b.other.org"), "[")
	if r := owner.do("PUT", caddyOverridePath, text(twice)); r.Status != 400 || !strings.Contains(problem(r), "operation 2 (add_server on app:http): payload.listen") {
		t.Errorf("same port twice: %d %s", r.Status, r.Raw)
	}
	if n := e.settledLoads(); n != loads {
		t.Errorf("%d configurations sent to Caddy", n-loads)
	}
	if r := owner.do("GET", caddyOverridePath, nil); r.Body["set"] != false {
		t.Errorf("stored: %s", r.Raw)
	}
}

func problem(r resp) string {
	s, _ := r.Body["error"].(string)
	return s
}

func TestAnOverrideCaddyRefusesIsNotStored(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	e.settledLoads()
	e.caddy.mu.Lock()
	e.caddy.fail = &caddy.LoadError{Status: 400, Message: "loading new config: port in use"}
	e.caddy.mu.Unlock()
	r := owner.do("PUT", caddyOverridePath, text(ops(addSite("a.other.org"))))
	if r.Status != 400 || r.code() != "invalid_config" || !strings.Contains(string(r.Raw), "port in use") {
		t.Errorf("refused: %d %s", r.Status, r.Raw)
	}
	e.caddy.mu.Lock()
	e.caddy.fail = errors.New("admin API unreachable")
	e.caddy.mu.Unlock()
	if r := owner.do("PUT", caddyOverridePath, text(ops(addSite("a.other.org")))); r.Status != 502 {
		t.Errorf("unreachable: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", caddyOverridePath, nil); r.Body["set"] != false {
		t.Errorf("stored: %s", r.Raw)
	}
}

func TestWhoMayReadAndChangeTheCaddyOverride(t *testing.T) {
	t.Parallel()
	e, owner := caddyEnv(t)
	e.addUser("erin", store.GroupAdmins, store.GroupProxyAdmins)
	mustSaveCaddy(t, owner, ops(addSite("a.other.org")))
	body := text(ops(addSite("b.other.org")))
	for user, want := range map[string]int{testUser: 200, "erin": 200, "bob": 403, "carol": 403} {
		c := e.signedIn(user)
		for _, r := range []resp{
			c.do("GET", caddyOverridePath, nil),
			c.do("POST", caddyPreviewPath, map[string]any{"override": body["text"]}),
			c.do("PUT", caddyOverridePath, body),
		} {
			if r.Status != want {
				t.Errorf("%s: %d %s, want %d", user, r.Status, r.Raw, want)
			}
		}
	}
	// Signed in, not confirmed again.
	c := e.autheliaClient("erin")
	c.do("GET", "/api/auth/session", nil)
	for _, method := range []string{"PUT", "DELETE"} {
		if r := c.do(method, caddyOverridePath, body); r.Status != 403 || r.code() != "reauth_required" {
			t.Errorf("%s without step-up: %d %s", method, r.Status, r.Raw)
		}
	}
	if r := owner.do("POST", caddyPreviewPath, map[string]any{"settings": map[string]any{}}); r.Status != 400 {
		t.Errorf("settings: %d %s", r.Status, r.Raw)
	}
}

func TestCaddyOverrideNeverReachesOtherAdministrators(t *testing.T) {
	t.Parallel()
	const marker = "olympus-marker"
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	mustSaveCaddy(t, owner, ops(addSite(marker+".other.org")))

	check := func(step string) {
		t.Helper()
		e.srv.Wait()
		seen := func(what string, raw []byte) {
			if strings.Contains(string(raw), marker) {
				t.Errorf("%s: %s shows the Override: %s", step, what, raw)
			}
		}
		for _, rt := range e.srv.Routes() {
			path := strings.ReplaceAll(rt.Pattern, "{component}", "caddy")
			if rt.Method == "GET" && !strings.Contains(path, "{") {
				seen(path, bob.do("GET", path, nil).Raw)
			}
		}
		owners := false
		for _, v := range bob.do("GET", "/api/config/components/caddy/history", nil).array() {
			path := fmt.Sprintf("/api/config/versions/%v", v["id"])
			seen(path, bob.do("GET", path, nil).Raw)
			owners = owners || strings.Contains(string(owner.do("GET", path, nil).Raw), marker)
		}
		if !owners {
			t.Errorf("%s: the Owner does not see it in the history", step)
		}
		seen("the server log", []byte(e.log.String()))
	}
	check("applied")
	current := func(c *client) string {
		return string(c.do("GET", "/api/config/components/caddy/current", nil).Raw)
	}
	if !strings.Contains(current(owner), marker) || !strings.Contains(current(bob), "app.example.com") {
		t.Error("current configuration")
	}

	for step, err := range map[string]error{
		"refused":     &caddy.LoadError{Status: 400, Message: "port in use"},
		"unreachable": errors.New("lost " + marker),
	} {
		e.caddy.mu.Lock()
		e.caddy.fail = err
		e.caddy.mu.Unlock()
		r := bob.do("POST", "/api/routes", routeTo("new", "spa", map[string]any{"folder": "new"}))
		if r.Status != 502 || strings.Contains(string(r.Raw), marker) {
			t.Errorf("%s: %d %s", step, r.Status, r.Raw)
		}
		check(step)
	}
	e.caddy.mu.Lock()
	e.caddy.fail = nil
	e.caddy.mu.Unlock()
}
