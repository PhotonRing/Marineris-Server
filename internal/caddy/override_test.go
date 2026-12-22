package caddy

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// fullOverride uses every action.
const fullOverride = `[
 {"action": "add_handlers", "anchor": "site:media.example.com/api", "payload": [
  {"handler": "rate_limit", "rate_limits": {"override_api": {"key": "{http.request.remote.host}", "window": "1m", "max_events": 5}}},
  {"handler": "headers", "request": {"set": {"X-App": ["{http.request.host}"]}}, "response": {"set": {"X-Robots-Tag": ["noindex"]}, "delete": ["Server"], "deferred": true}},
  {"handler": "encode", "encodings": {"gzip": {"level": 5}, "zstd": {"level": "fastest"}}, "prefer": ["zstd", "gzip"], "minimum_length": 256},
  {"handler": "request_body", "max_size": 1048576},
  {"handler": "authentication", "providers": {"http_basic": {"realm": "x", "accounts": [{"username": "x", "password": "$2a$14$Zkx19XLiW6VYouLHR5NmfOFU0z2GTNmpkT/5qqR7hx4IjWJPDhjvG"}]}}},
  {"handler": "subroute", "routes": [
   {"match": [{"path": ["/old/*"], "method": ["GET"], "header": {"X-A": ["1"]}, "header_regexp": {"X-B": {"name": "b", "pattern": "^b"}}, "query": {"q": ["1"]},
     "protocol": "https", "remote_ip": {"ranges": ["192.168.0.0/16"]}, "client_ip": {"ranges": ["10.0.0.0/8"]}, "not": [{"path_regexp": {"name": "p", "pattern": "^/a{2,3}"}}]}],
    "handle": [{"handler": "rewrite", "strip_path_prefix": "/old", "uri_substring": [{"find": "a", "replace": "b", "limit": 1}], "path_regexp": [{"find": "a+", "replace": "b"}]}]},
   {"match": [{"path": ["/gone"]}], "handle": [{"handler": "error", "status_code": "410", "error": "gone"}], "terminal": true}]}]},
 {"action": "add_route", "anchor": "server:edge", "payload": {"match": [{"host": ["blog.other.org", "new.example.com"]}], "handle": [
  {"handler": "crowdsec"},
  {"handler": "reverse_proxy", "upstreams": [{"dial": "192.168.1.30:8080", "max_requests": 10}, {"dial": "blog:80"}], "flush_interval": -1, "stream_timeout": "24h",
   "headers": {"request": {"set": {"Host": ["{http.reverse_proxy.upstream.hostport}"]}}}, "rewrite": {"method": "GET", "uri": "/v1{http.request.uri}"},
   "load_balancing": {"selection_policy": {"policy": "ip_hash"}, "retries": 2, "try_duration": "5s", "try_interval": "250ms"},
   "transport": {"protocol": "http", "dial_timeout": "3s", "response_header_timeout": "10s", "read_timeout": "10s", "write_timeout": "10s", "versions": ["1.1", "2"],
    "tls": {"server_name": "api.lan", "insecure_skip_verify": true, "handshake_timeout": "5s"}}}]}},
 {"action": "add_server", "anchor": "app:http", "payload": {"listen": [":80"], "routes": [{"match": [{"host": ["plain.other.org"]}], "handle": [
  {"handler": "static_response", "status_code": 200, "headers": {"Content-Type": ["application/json"]}, "body": "{\"now\": \"{time.now.http}\"}", "close": true}]}]}},
 {"action": "add_server", "anchor": "app:http", "payload": {"listen": [":8443"], "read_timeout": "10s", "read_header_timeout": "10s", "write_timeout": "1m", "idle_timeout": "5m",
  "max_header_bytes": 65536, "automatic_https": {"disable_redirects": true}, "routes": [{"match": [{"host": ["alt.other.org"]}], "handle": [
  {"handler": "file_server", "root": "/srv/static/alt", "index_names": ["index.html"], "status_code": 200, "pass_thru": true, "canonical_uris": false}]}]}},
 {"action": "merge", "anchor": "app:tls", "payload": {"automation": {"policies": [
  {"subjects": ["nas.lan", "*.lab.lan"], "key_type": "p256", "must_staple": false, "renewal_window_ratio": 0.5, "issuers": [{"module": "internal", "ca": "home", "lifetime": "24h"}]},
  {"subjects": ["blog.other.org"], "issuers": [{"module": "acme", "ca": "https://ca.other.org/dir", "email": "x@other.org", "profile": "shortlived",
   "preferred_chains": {"smallest": true}, "challenges": {"http": {"disabled": true}, "tls-alpn": {"disabled": false}}}]}]},
  "certificates": {"automate": ["nas.lan"]}, "session_tickets": {"disabled": true}, "cache": {"capacity": 2000}}},
 {"action": "merge", "anchor": "app:pki", "payload": {"certificate_authorities": {"home": {"name": "Home", "root_common_name": "Home root",
  "intermediate_common_name": "Home", "intermediate_lifetime": "168h", "install_trust": false}}}}
]`

func overridden(t *testing.T, in Input, text string) map[string]any {
	t.Helper()
	b, err := BuildOverridden(in, text)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAMissingSiteIsNotARefusal(t *testing.T) {
	text := `[{"action": "add_handlers", "anchor": "site:media.example.com/api", "payload": [{"handler": "error"}]}]`
	if _, err := BuildOverridden(baseInput(), text); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(in *Input){
		"removed":      func(in *Input) { in.Routes = in.Routes[:1] },
		"moved":        func(in *Input) { in.Routes[1].PathPrefix = "/v2" },
		"another host": func(in *Input) { in.Routes[1].Host = "api.example.com" },
		"disabled":     func(in *Input) { in.Routes[1].Enabled = false },
	} {
		in := baseInput()
		change(&in)
		_, err := BuildOverridden(in, text)
		var oe *OverrideError
		if !errors.As(err, &oe) || !oe.Missing || oe.Operation != 1 || oe.Anchor != "site:media.example.com/api" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, refused := range []string{
		strings.ReplaceAll(text, "media.example.com/api", "marineris.example.com"),
		strings.ReplaceAll(text, "media.example.com/api", ""),
		strings.ReplaceAll(text, `"error"`, `"templates"`),
		`[]`,
	} {
		_, err := BuildOverridden(baseInput(), refused)
		var oe *OverrideError
		if !errors.As(err, &oe) || oe.Missing {
			t.Errorf("%s: %v", refused, err)
		}
	}
}

func TestAddedHostsUseTheWildcardCertificate(t *testing.T) {
	m := overridden(t, baseInput(), fullOverride)
	servers := at(m, "apps", "http", "servers").(map[string]any)
	for _, name := range []string{"edge", "override-80", "override-8443"} {
		skip, _ := json.Marshal(at(servers, name, "automatic_https", "skip_certificates"))
		if !strings.Contains(string(skip), `"new.example.com"`) || strings.Contains(string(skip), "other.org") {
			t.Errorf("%s: %s", name, skip)
		}
	}
	text := `[{"action": "merge", "anchor": "app:tls", "payload": {"automation": {"policies": [{"subjects": ["new.example.com"]}]}}}]`
	if _, err := BuildOverridden(baseInput(), text); err == nil || !strings.Contains(err.Error(), "covered by the wildcard certificate") {
		t.Errorf("a policy that would never apply: %v", err)
	}
}

func at(v any, path ...string) any {
	for _, k := range path {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// checkUntouched fails when an Override changed anything of the generated
// configuration that keeps the server secure.
func checkUntouched(t *testing.T, in Input, merged map[string]any) {
	t.Helper()
	b, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var generated map[string]any
	if err := json.Unmarshal(b, &generated); err != nil {
		t.Fatal(err)
	}
	same := func(path ...string) {
		if !reflect.DeepEqual(at(generated, path...), at(merged, path...)) {
			t.Fatalf("%v changed", path)
		}
	}
	same("admin")
	same("logging")
	same("apps", "crowdsec")
	same("apps", "http", "servers", "probe")
	same("apps", "http", "servers", "edge", "listen")
	same("apps", "http", "servers", "edge", "errors")

	routes := func(m map[string]any) []any { return at(m, "apps", "http", "servers", "edge", "routes").([]any) }
	old, now := routes(generated), routes(merged)
	n := len(old)
	if len(now) < n || !reflect.DeepEqual(old[n-1], now[len(now)-1]) {
		t.Fatal("the last route changed")
	}
	managed := map[string]bool{}
	for i := range n - 1 {
		o, w := old[i].(map[string]any), now[i].(map[string]any)
		if !reflect.DeepEqual(o["match"], w["match"]) || o["@id"] != w["@id"] {
			t.Fatalf("route %d moved", i)
		}
		for _, h := range at(o["match"].([]any)[0], "host").([]any) {
			managed[h.(string)] = true
		}
		chain := func(r map[string]any) []any {
			return at(r["handle"].([]any)[0].(map[string]any)["routes"].([]any)[0], "handle").([]any)
		}
		before, after := chain(o), chain(w)
		last := len(before) - 1 // the target
		if len(after) < len(before) || !reflect.DeepEqual(before[:last], after[:last]) || !reflect.DeepEqual(before[last], after[len(after)-1]) {
			t.Fatalf("the protections or the target of %v changed", o["@id"])
		}
		if id, _ := o["@id"].(string); !strings.HasPrefix(id, "site:") && len(after) != len(before) {
			t.Fatalf("handlers added to %v", o["match"])
		}
	}
	added := append([]any{}, now[n-1:len(now)-1]...)
	for name, s := range at(merged, "apps", "http", "servers").(map[string]any) {
		if strings.HasPrefix(name, "override-") {
			added = append(added, at(s, "routes").([]any)...)
			if !reflect.DeepEqual(at(s, "errors"), at(generated, "apps", "http", "servers", "edge", "errors")) {
				t.Fatalf("%s: the page of a banned visitor changed", name)
			}
		}
	}
	for _, r := range added {
		sets, _ := at(r, "match").([]any)
		if len(sets) == 0 && strings.Contains(mustJSON(r), "404") {
			continue
		}
		for _, set := range sets {
			hosts, _ := at(set, "host").([]any)
			if len(hosts) == 0 {
				t.Fatal("an added route answers for every host")
			}
			for _, h := range hosts {
				if managed[strings.ToLower(h.(string))] || strings.ContainsAny(h.(string), "*{") {
					t.Fatalf("an added route takes %v", h)
				}
			}
		}
	}

	policies := func(m map[string]any) []any { return at(m, "apps", "tls", "automation", "policies").([]any) }
	op, np := policies(generated), policies(merged)
	k := len(op) - 1
	if len(np) < len(op) || !reflect.DeepEqual(op[:k], np[:k]) || !reflect.DeepEqual(op[k], np[len(np)-1]) {
		t.Fatal("the generated certificate policies changed")
	}
	if text := mustJSON(merged); strings.Contains(text, "{file.") || strings.Contains(text, "{env.") || strings.Count(text, `"set":{"Remote-`) != strings.Count(mustJSON(generated), `"set":{"Remote-`) {
		t.Fatal("a refused value got through")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAnOverrideLeavesTheProtectionsUntouched(t *testing.T) {
	in := baseInput()
	in.Routes[0].Auth = store.AuthRestricted
	checkUntouched(t, in, overridden(t, in, fullOverride))
}

func FuzzOverrideLeavesTheProtectionsUntouched(f *testing.F) {
	f.Add(fullOverride)
	f.Add(`[{"action": "add_handlers", "anchor": "site:www.plain.net", "payload": [{"handler": "headers", "request": {"set": {"X": ["1"]}}}]}]`)
	f.Add(`[{"action": "add_route", "anchor": "server:edge", "payload": {"match": [{"host": ["a.other.org"]}], "handle": [{"handler": "error"}]}}]`)
	f.Add(`[{"action": "merge", "anchor": "app:tls", "payload": {"automation": {"policies": [{"subjects": ["*.other.org"]}]}}}]`)
	f.Fuzz(func(t *testing.T, text string) {
		b, err := BuildOverridden(baseInput(), text)
		if err != nil {
			var oe *OverrideError
			if !errors.As(err, &oe) {
				t.Fatalf("not an OverrideError: %v", err)
			}
			return
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		checkUntouched(t, baseInput(), m)
	})
}
