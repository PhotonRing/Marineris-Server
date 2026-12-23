package caddy

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/validate"
)

// What the payload of an Override's operation may contain: a field, handler
// or matcher absent from these tables is refused. The names are compared
// exactly, whereas Caddy would also accept "Handler" for "handler".

// refusal is a refused value of a payload.
type refusal struct{ at, why string }

func (r *refusal) Error() string { return strings.TrimPrefix(r.at+": "+r.why, ": ") }

func refuse(at, format string, args ...any) error {
	return &refusal{at, fmt.Sprintf(format, args...)}
}

// reservedFields are fields Marineris sets itself, with the reason.
var reservedFields = map[string]string{
	"errors": "error answers are set by Marineris only: the page of a banned visitor is one of them",
}

// rule checks the value found at a place of a payload.
type rule func(in Input, at string, v any) error

func object(fields map[string]rule, required ...string) rule {
	return func(in Input, at string, v any) error {
		m, ok := v.(obj)
		if !ok {
			return refuse(at, "must be an object")
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			check, ok := fields[k]
			if why := reservedFields[k]; !ok && why != "" {
				return refuse(join(at, k), "%s", why)
			}
			if !ok {
				return refuse(join(at, k), "is not a field an Override may set (allowed: %s)", strings.Join(slices.Sorted(maps.Keys(fields)), ", "))
			}
			if err := check(in, join(at, k), m[k]); err != nil {
				return err
			}
		}
		for _, k := range required {
			if _, ok := m[k]; !ok {
				return refuse(join(at, k), "is required")
			}
		}
		return nil
	}
}

func join(at, k string) string { return strings.TrimPrefix(at+"."+k, ".") }

func list(item rule) rule {
	return func(in Input, at string, v any) error {
		l, ok := v.([]any)
		if !ok {
			return refuse(at, "must be a list")
		}
		for i, x := range l {
			if err := item(in, fmt.Sprintf("%s[%d]", at, i), x); err != nil {
				return err
			}
		}
		return nil
	}
}

// dict is an object whose keys are free names, checked by key.
func dict(key func(k string) error, value rule) rule {
	return func(in Input, at string, v any) error {
		m, ok := v.(obj)
		if !ok {
			return refuse(at, "must be an object")
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if err := key(k); err != nil {
				return refuse(join(at, k), "%v", err)
			}
			if err := value(in, join(at, k), m[k]); err != nil {
				return err
			}
		}
		return nil
	}
}

func text(_ Input, at string, v any) error {
	if _, ok := v.(string); !ok {
		return refuse(at, "must be a text")
	}
	return nil
}

func boolean(_ Input, at string, v any) error {
	if _, ok := v.(bool); !ok {
		return refuse(at, "must be true or false")
	}
	return nil
}

// textThat is a text without placeholders that check accepts.
func textThat(check func(in Input, s string) error) rule {
	return func(in Input, at string, v any) error {
		s, ok := v.(string)
		if !ok {
			return refuse(at, "must be a text")
		}
		if strings.ContainsAny(s, "{}") {
			return refuse(at, "must not contain a placeholder")
		}
		if err := check(in, s); err != nil {
			return refuse(at, "%v", err)
		}
		return nil
	}
}

// textOf is textThat for a check that needs no input.
func textOf(check func(string) error) rule {
	return textThat(func(_ Input, s string) error { return check(s) })
}

func anyName(string) error { return nil }

// plain is for values checked further on, or compared with a known list:
// what Caddy itself would refuse has its own rule, because Caddy writes a
// refused value to its log.
var plain = textOf(anyName)

func oneOf(values ...string) rule {
	return textOf(func(s string) error {
		if !slices.Contains(values, s) {
			return errors.New("must be one of: " + strings.Join(values, ", "))
		}
		return nil
	})
}

func number(lo, hi int64) rule {
	return func(_ Input, at string, v any) error {
		if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil && i >= lo && i <= hi {
				return nil
			}
		}
		return refuse(at, "must be a number between %d and %d", lo, hi)
	}
}

func fraction(_ Input, at string, v any) error {
	if n, ok := v.(json.Number); ok {
		if f, err := n.Float64(); err == nil && f > 0 && f < 1 {
			return nil
		}
	}
	return refuse(at, "must be a number between 0 and 1")
}

var duration = textOf(func(s string) error {
	if d, err := time.ParseDuration(s); err != nil || d <= 0 {
		return errors.New(`must be a duration such as "30s", "5m" or "24h"`)
	}
	return nil
})

func flushInterval(in Input, at string, v any) error {
	if v == json.Number("-1") {
		return nil
	}
	return duration(in, at, v)
}

// status is a status code, which Caddy takes as a number or a text.
func status(in Input, at string, v any) error {
	if s, ok := v.(string); ok {
		v = json.Number(s)
	}
	return number(100, 599)(in, at, v)
}

func pattern(_ Input, at string, v any) error {
	s, ok := v.(string)
	if !ok {
		return refuse(at, "must be a text")
	}
	if err := validate.Regexp(s); err != nil {
		return refuse(at, "is not a valid regular expression: %v", err)
	}
	return nil
}

// --- Headers

// requestHeaderName refuses the identity headers, with the spellings
// some applications take for them.
func requestHeaderName(k string) error {
	if err := validate.HeaderName(k); err != nil {
		return err
	}
	for _, h := range forwardAuthHeaders {
		if strings.EqualFold(strings.ReplaceAll(k, "_", "-"), h) {
			return errors.New("is set by the sign-in only: applications trust it to know who is signed in")
		}
	}
	return nil
}

func headerOps(name func(string) error, more map[string]rule) rule {
	fields := map[string]rule{
		"add":     dict(name, list(text)),
		"set":     dict(name, list(text)),
		"delete":  list(textOf(name)),
		"replace": dict(name, list(object(map[string]rule{"search": text, "search_regexp": pattern, "replace": text}))),
	}
	maps.Copy(fields, more)
	return object(fields)
}

func headerFields() map[string]rule {
	return map[string]rule{
		"request": headerOps(requestHeaderName, nil),
		"response": headerOps(validate.HeaderName, map[string]rule{
			"deferred": boolean,
			"require":  object(map[string]rule{"status_code": list(number(1, 599)), "headers": dict(validate.HeaderName, list(text))}),
		}),
	}
}

// --- Matchers and handlers

func matcherFields() map[string]rule {
	ranges := object(map[string]rule{"ranges": list(textOf(validate.IPRange))}, "ranges")
	re := object(map[string]rule{"name": textOf(validate.MatcherName), "pattern": pattern}, "pattern")
	return map[string]rule{
		"host": list(textOf(validate.MatchedHost)), "path": list(text), "path_regexp": re, "method": list(textOf(validate.HTTPMethod)),
		"header": dict(validate.HeaderName, list(text)), "header_regexp": dict(validate.HeaderName, re),
		"query":     dict(anyName, list(text)),
		"protocol":  oneOf("http", "https", "grpc", "http/1.0", "http/1.0+", "http/1.1", "http/1.1+", "http/2", "http/2+", "http/3", "http/3+"),
		"remote_ip": ranges, "client_ip": ranges,
		"not": func(in Input, at string, v any) error { return matcherSets(in, at, v) },
	}
}

func matcherSets(in Input, at string, v any) error {
	return list(object(matcherFields()))(in, at, v)
}

// routeRule is a route of a subroute, or an added one.
func routeRule(in Input, at string, v any) error {
	return object(map[string]rule{"match": matcherSets, "handle": handlerList, "terminal": boolean}, "handle")(in, at, v)
}

func handlerList(in Input, at string, v any) error {
	if err := list(handlerRule)(in, at, v); err != nil {
		return err
	}
	if len(v.([]any)) == 0 {
		return refuse(at, "has no handler")
	}
	return nil
}

func handlerRule(in Input, at string, v any) error {
	m, ok := v.(obj)
	if !ok {
		return refuse(at, "must be an object")
	}
	all := handlerFields()
	name, _ := m["handler"].(string)
	h, ok := all[name]
	if !ok {
		return refuse(join(at, "handler"), "%q is not a handler an Override may use (allowed: %s)", name, strings.Join(slices.Sorted(maps.Keys(all)), ", "))
	}
	if name == "crowdsec" && !crowdsecOn(in) {
		return refuse(at, "CrowdSec is off: it is turned on from its own page")
	}
	h.fields["handler"] = plain
	return object(h.fields, h.required...)(in, at, v)
}

type handlerSpec struct {
	fields   map[string]rule
	required []string
}

func fileName(s string) error {
	if validate.FolderName(s) != nil {
		return errors.New("must be a file name")
	}
	return nil
}

// handlerFields are the handlers an Override may use. Left out on purpose:
// the ones that read files or variables of the container (templates, vars,
// map), serve Caddy's own data (metrics, acme_server) or run routes this
// check does not see (invoke, intercept).
func handlerFields() map[string]handlerSpec {
	rewrite := map[string]rule{
		"method": textOf(validate.HTTPMethod), "uri": text, "strip_path_prefix": text, "strip_path_suffix": text,
		"uri_substring": list(object(map[string]rule{"find": text, "replace": text, "limit": number(0, 1000)}, "find")),
		"path_regexp":   list(object(map[string]rule{"find": pattern, "replace": text}, "find")),
	}
	return map[string]handlerSpec{
		"headers": {fields: headerFields()},
		"encode": {fields: map[string]rule{
			"encodings": object(map[string]rule{
				"gzip": object(map[string]rule{"level": number(1, 9)}),
				"zstd": object(map[string]rule{"level": oneOf("fastest", "default", "better", "best")}),
			}),
			"prefer": list(oneOf("gzip", "zstd")), "minimum_length": number(0, 1<<30),
		}, required: []string{"encodings"}},
		"static_response": {fields: map[string]rule{"status_code": status, "headers": dict(validate.HeaderName, list(text)), "body": text, "close": boolean, "abort": boolean}},
		"error":           {fields: map[string]rule{"status_code": status, "error": text}},
		"rewrite":         {fields: maps.Clone(rewrite)},
		"request_body":    {fields: map[string]rule{"max_size": number(1, 1<<40)}, required: []string{"max_size"}},
		"rate_limit": {fields: map[string]rule{
			"rate_limits": dict(validate.OverrideZone, object(map[string]rule{"key": text, "window": duration, "max_events": number(1, 1_000_000)}, "window", "max_events")),
		}, required: []string{"rate_limits"}},
		"crowdsec": {fields: map[string]rule{}},
		"authentication": {fields: map[string]rule{"providers": object(map[string]rule{
			"http_basic": object(map[string]rule{
				"accounts": list(object(map[string]rule{"username": textOf(validate.AccountName), "password": textOf(validate.BcryptHash)}, "username", "password")),
				"realm":    textOf(validate.CommonName),
			}, "accounts"),
		}, "http_basic")}, required: []string{"providers"}},
		"subroute":    {fields: map[string]rule{"routes": list(routeRule)}, required: []string{"routes"}},
		"file_server": {fields: map[string]rule{"root": textThat(staticFolder), "index_names": list(textOf(fileName)), "status_code": status, "pass_thru": boolean, "canonical_uris": boolean}, required: []string{"root"}},
		"reverse_proxy": {fields: map[string]rule{
			"upstreams": upstreams, "headers": object(headerFields()), "rewrite": object(rewrite),
			"flush_interval": flushInterval, "stream_timeout": duration,
			"load_balancing": object(map[string]rule{
				"selection_policy": object(map[string]rule{"policy": oneOf("random", "round_robin", "least_conn", "first", "ip_hash", "uri_hash")}, "policy"),
				"retries":          number(0, 100), "try_duration": duration, "try_interval": duration,
			}),
			"transport": object(map[string]rule{
				"protocol": oneOf("http"), "dial_timeout": duration, "response_header_timeout": duration, "read_timeout": duration, "write_timeout": duration,
				"versions": list(oneOf("1.1", "2", "h2c")),
				"tls":      object(map[string]rule{"server_name": textOf(validate.ServerName), "insecure_skip_verify": boolean, "handshake_timeout": duration}),
			}, "protocol"),
		}, required: []string{"upstreams"}},
	}
}

func upstreams(in Input, at string, v any) error {
	if err := list(object(map[string]rule{"dial": textThat(dialAddress), "max_requests": number(0, 1_000_000)}, "dial"))(in, at, v); err != nil {
		return err
	}
	if len(v.([]any)) == 0 {
		return refuse(at, "is empty")
	}
	return nil
}

// dialAddress accepts what the target of an external route may be, but not
// one of Marineris's own services by name or by ID. The IP address of a
// container is not recognised (docs/threat-model.md).
func dialAddress(in Input, s string) error {
	dial, _, err := validate.UpstreamURL("http://" + s)
	if err != nil {
		return err
	}
	if dial != s {
		return errors.New("must be host:port")
	}
	return in.Env.checkTarget(hostOf(dial))
}

func staticFolder(in Input, s string) error {
	folder := path.Base(s)
	if validate.FolderName(folder) != nil || s != path.Join(in.Env.StaticRoot, folder) {
		return errors.New("must be a static folder: " + in.Env.StaticRoot + "/<name>")
	}
	return nil
}

// --- Servers

func serverRule(in Input, at string, v any) error {
	return object(map[string]rule{
		"listen": list(plain), "routes": list(routeRule),
		"read_timeout": duration, "read_header_timeout": duration, "write_timeout": duration, "idle_timeout": duration,
		"max_header_bytes": number(1024, 1<<20),
		"automatic_https":  object(map[string]rule{"disable": boolean, "disable_redirects": boolean}),
	}, "listen", "routes")(in, at, v)
}

// --- Certificates

func tlsRule(in Input, at string, v any) error {
	return object(map[string]rule{
		"automation": object(map[string]rule{"policies": list(object(map[string]rule{
			"subjects": list(plain), "key_type": oneOf("ed25519", "p256", "p384", "rsa2048", "rsa4096"),
			"must_staple": boolean, "renewal_window_ratio": fraction, "issuers": list(issuerRule),
		}, "subjects"))}),
		"certificates":    object(map[string]rule{"automate": list(plain)}),
		"session_tickets": object(map[string]rule{"disabled": boolean}),
		"cache":           object(map[string]rule{"capacity": number(1000, 1_000_000)}),
	})(in, at, v)
}

func issuerRule(in Input, at string, v any) error {
	m, ok := v.(obj)
	if !ok {
		return refuse(at, "must be an object")
	}
	off := object(map[string]rule{"disabled": boolean})
	switch m["module"] {
	case "internal":
		return object(map[string]rule{"module": plain, "ca": textOf(validate.CAName), "lifetime": duration})(in, at, v)
	case "acme":
		return object(map[string]rule{
			"module": plain, "ca": textOf(httpsURL), "profile": textOf(validate.CAName),
			"email":            textOf(validate.Email),
			"preferred_chains": object(map[string]rule{"smallest": boolean, "root_common_name": list(textOf(validate.CommonName)), "any_common_name": list(textOf(validate.CommonName))}),
			"challenges":       object(map[string]rule{"http": off, "tls-alpn": off}),
		})(in, at, v)
	}
	return refuse(join(at, "module"), `must be "acme" or "internal"`)
}

func httpsURL(s string) error {
	if u, err := url.Parse(s); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("must be an https:// address")
	}
	return nil
}

func pkiRule(in Input, at string, v any) error {
	return object(map[string]rule{"certificate_authorities": dict(validate.CAName, object(map[string]rule{
		"name": textOf(validate.CommonName), "root_common_name": textOf(validate.CommonName), "intermediate_common_name": textOf(validate.CommonName), "intermediate_lifetime": duration,
		"install_trust": func(_ Input, at string, v any) error {
			if v != false {
				return refuse(at, "must be false: Caddy's container has no trust store to install it in")
			}
			return nil
		},
	}))}, "certificate_authorities")(in, at, v)
}

// --- Ports

// listenPort returns the port of an added server.
func listenPort(in Input, listen []any) (string, error) {
	form := errors.New(`must be one ":<port>"`)
	if len(listen) != 1 {
		return "", form
	}
	digits, ok := strings.CutPrefix(listen[0].(string), ":")
	port, err := strconv.Atoi(digits)
	if !ok || err != nil || strconv.Itoa(port) != digits || validate.Port(port) != nil {
		return "", form
	}
	switch digits {
	case "443":
		return "", errors.New("port 443 is the server of every site: use add_route on server:edge")
	case portOf(in.Env.ProbeListen), portOf(in.Env.AdminListen):
		return "", errors.New("port " + digits + " is used by Marineris")
	}
	return digits, nil
}

func portOf(listen string) string { return listen[strings.LastIndex(listen, ":")+1:] }
