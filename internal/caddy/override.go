package caddy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// Bounds of a Caddy Override.
const (
	MaxOverride    = 64 << 10
	maxOperations  = 50
	maxNestedLevel = 24
)

// OverrideError reports a Caddy Override that cannot be applied. The message
// may quote the Override: only the Owner and Proxy & SSO Administrators see
// it.
type OverrideError struct {
	// Operation counts from 1; 0 when the text as a whole is refused.
	Operation int
	Action    string
	Anchor    string
	// Path is the refused value inside the operation, "" for all of it.
	Path   string
	Reason string
	// Missing: the operation is fine, but its site is not served now. False
	// for everything an Override may never do.
	Missing bool
}

func (e *OverrideError) Error() string {
	var where []string
	if e.Operation > 0 {
		op := fmt.Sprintf("operation %d", e.Operation)
		if e.Action != "" && e.Anchor != "" {
			op += fmt.Sprintf(" (%s on %s)", e.Action, e.Anchor)
		}
		where = append(where, op)
	}
	if e.Path != "" {
		where = append(where, e.Path)
	}
	return strings.Join(append(where, e.Reason), ": ")
}

// The actions of an Override (docs/adr/0003), and the anchors each takes.
const (
	actionAddHandlers = "add_handlers" // site:<host><path>
	actionAddRoute    = "add_route"    // server:edge
	actionAddServer   = "add_server"   // app:http
	actionMerge       = "merge"        // app:tls, app:pki
)

// anchorPKI is a target although the generated configuration has no such
// app: an empty one would make Caddy create a certificate authority.
const anchorPKI = "app:pki"

// reservedAnchors are never targets, with the reason.
var reservedAnchors = map[string]string{
	AnchorUI:       "the Marineris web interface cannot be changed",
	AnchorPortal:   "the Authelia portal cannot be changed",
	"admin":        "Caddy's admin endpoint cannot be changed",
	"server:probe": "the health check server cannot be changed",
	"app:crowdsec": "CrowdSec is set on its own page",
}

// BuildOverridden renders the configuration as Build does, with the Override
// applied: all its operations, or none. A refused Override, or one whose site
// is missing, is an *OverrideError.
//
// The checks run on the decoded text, and Caddy is given that same data
// written out again: it never reads the text itself, so the two cannot
// understand it differently.
func BuildOverridden(in Input, text string) ([]byte, error) {
	cfg, err := render(in)
	if err != nil {
		return nil, err
	}
	ops, err := parseOverride(text)
	if err != nil {
		return nil, err
	}
	o := newOverlay(in, cfg)
	for i, op := range ops {
		if err := o.apply(op); err != nil {
			return nil, op.failed(i+1, err)
		}
	}
	o.finish()
	return marshal(cfg)
}

type operation struct {
	action, anchor string
	payload        any
}

// errMissing: the site of an operation is not served now.
var errMissing = errors.New("no such site: it was removed, disabled, or its address changed")

func (op operation) failed(n int, err error) error {
	e := &OverrideError{Operation: n, Action: op.action, Anchor: op.anchor, Reason: err.Error(), Missing: errors.Is(err, errMissing)}
	var r *refusal
	if errors.As(err, &r) {
		e.Path, e.Reason = r.at, r.why
	}
	return e
}

func parseOverride(text string) ([]operation, error) {
	whole := func(format string, args ...any) error { return &OverrideError{Reason: fmt.Sprintf(format, args...)} }
	if len(text) > MaxOverride {
		return nil, whole("the Override is longer than %d KiB", MaxOverride>>10)
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	v, err := decodeStrict(dec, "", 0)
	if err == nil {
		if _, more := dec.Token(); !errors.Is(more, io.EOF) {
			err = errors.New("the Override must be a single JSON list")
		}
	}
	if err != nil {
		return nil, whole("%v", err)
	}
	items, ok := v.([]any)
	switch {
	case !ok:
		return nil, whole("the Override must be a JSON list of operations")
	case len(items) == 0:
		return nil, whole("the Override is empty: delete it instead")
	case len(items) > maxOperations:
		return nil, whole("the Override has more than %d operations", maxOperations)
	}
	ops := make([]operation, len(items))
	// The payload is checked once the action is known.
	envelope := object(map[string]rule{"action": plain, "anchor": plain, "payload": func(Input, string, any) error { return nil }}, "action", "anchor", "payload")
	for i, item := range items {
		if err := envelope(Input{}, "", item); err != nil {
			return nil, operation{}.failed(i+1, err)
		}
		m := item.(obj)
		ops[i] = operation{m["action"].(string), m["anchor"].(string), m["payload"]}
	}
	return ops, nil
}

// decodeStrict decodes the next JSON value and refuses what encoding/json
// lets through (a key given twice: the last one would win) and what has a
// meaning of its own for Caddy anywhere: "@id" and placeholders.
func decodeStrict(dec *json.Decoder, at string, level int) (any, error) {
	if level > maxNestedLevel {
		return nil, refuse(at, "is nested too deeply")
	}
	tok, err := dec.Token()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("the Override is empty or cut short")
	} else if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	switch tok := tok.(type) {
	case string:
		return tok, checkPlaceholders(at, tok)
	case json.Delim:
		if tok == '[' {
			l := []any{}
			for dec.More() {
				v, err := decodeStrict(dec, fmt.Sprintf("%s[%d]", at, len(l)), level+1)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			return l, endOf(dec)
		}
		m := obj{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("not valid JSON: %w", err)
			}
			k := key.(string)
			switch _, twice := m[k]; {
			case twice:
				return nil, refuse(join(at, k), "is given twice")
			case k == "@id":
				return nil, refuse(join(at, k), "anchors are set by Marineris only")
			case strings.ContainsAny(k, "{}"):
				return nil, refuse(join(at, k), "a name must not contain a placeholder")
			}
			if m[k], err = decodeStrict(dec, join(at, k), level+1); err != nil {
				return nil, err
			}
		}
		return m, endOf(dec)
	}
	return tok, nil // number, boolean or null
}

// endOf reads the closing bracket of a list or object.
func endOf(dec *json.Decoder) error {
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("not valid JSON: %w", err)
	}
	return nil
}

// placeholders an Override may use: what the request and its answer hold.
// Caddy also has {file.*} and {env.*}, which would show the certificate keys
// and the environment of its container.
var placeholders = []string{"http.request.", "http.regexp.", "http.error.", "http.auth.user.", "http.reverse_proxy.", "time.now"}

func checkPlaceholders(at, s string) error {
	for i, c := range s {
		if c != '{' {
			continue
		}
		name := s[i+1:]
		if name == "" || !isLetter(name[0]) { // {"json": 1}, a{2,3}
			continue
		}
		if !slices.ContainsFunc(placeholders, func(p string) bool { return strings.HasPrefix(name, p) }) {
			name, _, _ = strings.Cut(name, "}")
			return refuse(at, "the placeholder {%s} is refused (allowed: {%s*}); for a plain brace, write a space after it", name, strings.Join(placeholders, "*}, {"))
		}
	}
	return nil
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// overlay applies operations to a built configuration.
type overlay struct {
	in  Input
	cfg obj
	// hosts are the hosts Marineris manages, with what each is for.
	hosts map[string]string
	// added counts the handlers added to each site: those of the next
	// operation come after them.
	added map[string]int
	// subjects are the names given a certificate policy.
	subjects map[string]bool
	// extra are the hosts of the added sites.
	extra []string
}

func newOverlay(in Input, cfg obj) *overlay {
	o := &overlay{in: in, cfg: cfg, hosts: map[string]string{}, added: map[string]int{}, subjects: map[string]bool{}}
	// Disabled routes too: enabling one must not make the Override take, or
	// lose, its host.
	for _, r := range in.Routes {
		o.hosts[r.Host] = fmt.Sprintf("the route %q", r.Name)
	}
	for _, h := range portalHosts(in) {
		o.hosts[h] = "the Authelia portal"
	}
	if h := in.Settings.UIHost; h != "" {
		o.hosts[h] = "the Marineris web interface"
	}
	return o
}

func (o *overlay) app(name string) obj { return o.cfg["apps"].(obj)[name].(obj) }

func (o *overlay) servers() obj { return o.app("http")["servers"].(obj) }

func (o *overlay) apply(op operation) error {
	if why, ok := reservedAnchors[op.anchor]; ok {
		return errors.New(why)
	}
	switch op.action + " " + op.anchor {
	case actionAddRoute + " " + serverAnchor("edge"):
		return o.addRoute(op.payload)
	case actionAddServer + " " + appAnchor("http"):
		return o.addServer(op.payload)
	case actionMerge + " " + appAnchor("tls"):
		return o.mergeTLS(op.payload)
	case actionMerge + " " + anchorPKI:
		return o.mergePKI(op.payload)
	}
	if site, ok := strings.CutPrefix(op.anchor, AnchorSite+":"); ok && op.action == actionAddHandlers {
		return o.addHandlers(op.anchor, site, op.payload)
	}
	// Without its reason, the general answer would hide why.
	if m, ok := op.payload.(obj); ok && op.anchor == serverAnchor("edge") && m["errors"] != nil {
		return refuse("payload.errors", "%s", reservedFields["errors"])
	}
	return fmt.Errorf("not allowed: an Override may use %s on site:<address>, %s on server:edge, %s on app:http, and %s on app:tls or app:pki",
		actionAddHandlers, actionAddRoute, actionAddServer, actionMerge)
}

// addHandlers puts handlers between the protections of a site and its
// target: before, they would run for requests the protections refuse; after,
// never, because the target answers.
func (o *overlay) addHandlers(anchor, site string, payload any) error {
	host, _, _ := strings.Cut(site, "/")
	if err := validate.Hostname(host); err != nil {
		return fmt.Errorf("the site's host %w", err)
	}
	for _, own := range []string{AnchorUI, AnchorPortal} {
		if (own == AnchorUI && host == o.in.Settings.UIHost) || (own == AnchorPortal && slices.Contains(portalHosts(o.in), host)) {
			return errors.New(reservedAnchors[own])
		}
	}
	if err := handlerList(o.in, "payload", payload); err != nil {
		return err
	}
	served := servedRoutes(o.in)
	i := slices.IndexFunc(served, func(r *store.Route) bool { return RouteAnchor(r) == anchor })
	if i < 0 {
		return errMissing
	}
	for _, route := range o.servers()["edge"].(obj)["routes"].([]obj) {
		if route["@id"] != anchor {
			continue
		}
		inner := route["handle"].([]obj)[0]["routes"].([]obj)[0]
		handlers := objects(payload)
		at := len(protections(o.in, served[i])) + o.added[anchor]
		inner["handle"] = slices.Insert(inner["handle"].([]obj), at, handlers...)
		o.added[anchor] += len(handlers)
	}
	return nil
}

// addRoute adds a site for a host Marineris does not manage.
func (o *overlay) addRoute(payload any) error {
	if err := routeRule(o.in, "payload", payload); err != nil {
		return err
	}
	route, err := o.site("payload", payload.(obj))
	if err != nil {
		return err
	}
	edge := o.servers()["edge"].(obj)
	routes := edge["routes"].([]obj)
	edge["routes"] = slices.Insert(routes, len(routes)-1, route) // the last one is the 404
	return nil
}

// site checks the hosts of an added route and prepares it. Every matcher set
// must name its hosts in full: Caddy compares such names as they are, so the
// route cannot catch a host Marineris manages, whatever else it matches.
func (o *overlay) site(at string, route obj) (obj, error) {
	sets, _ := route["match"].([]any)
	if len(sets) == 0 {
		return nil, refuse(at+".match", "is required, with the hosts of the site")
	}
	for i, set := range sets {
		where := fmt.Sprintf("%s.match[%d].host", at, i)
		hosts, _ := set.(obj)["host"].([]any)
		if len(hosts) == 0 {
			return nil, refuse(where, "is required: without it the route would answer for every host")
		}
		for _, h := range hosts {
			if err := o.unmanaged(where, h.(string)); err != nil {
				return nil, err
			}
			o.extra = append(o.extra, h.(string))
		}
	}
	// CrowdSec, and no identity from the client, as on every site.
	chain := append(shield(o.in, "", &store.RateLimit{}), dropIdentity())
	route["handle"] = append(chain, objects(route["handle"])...)
	route["terminal"] = true
	return route, nil
}

// unmanaged refuses a host Marineris manages, or a name that is not one
// exact host.
func (o *overlay) unmanaged(at, host string) error {
	if err := validate.Hostname(host); err != nil {
		return refuse(at, "%q %v (one exact name, without wildcard or port)", host, err)
	}
	if what, ok := o.hosts[host]; ok {
		return refuse(at, "%q is used by %s", host, what)
	}
	return nil
}

// addServer adds a server on another port.
func (o *overlay) addServer(payload any) error {
	if err := serverRule(o.in, "payload", payload); err != nil {
		return err
	}
	srv := payload.(obj)
	port, err := listenPort(o.in, srv["listen"].([]any))
	if err != nil {
		return refuse("payload.listen", "%v", err)
	}
	name := "override-" + port
	if _, ok := o.servers()[name]; ok {
		return refuse("payload.listen", "another operation already uses port %s", port)
	}
	routes := []obj{}
	for i, r := range srv["routes"].([]any) {
		route, err := o.site(fmt.Sprintf("payload.routes[%d]", i), r.(obj))
		if err != nil {
			return err
		}
		routes = append(routes, route)
	}
	if len(routes) == 0 {
		return refuse("payload.routes", "is empty")
	}
	// On port 80, Caddy adds the redirects of every site to HTTPS to this
	// server, some after its last route: a final 404 would hide them.
	if port != "80" {
		routes = append(routes, notFound())
	}
	srv["routes"] = routes
	if o.in.Env.AccessLog != "" {
		srv["logs"] = accessLog()
	}
	answerBanned(o.in, srv)
	o.servers()[name] = srv
	return nil
}

// mergeTLS adds certificate policies and names, and sets a few options. The
// generated policies stay as they are: they hold the DNS credentials.
func (o *overlay) mergeTLS(payload any) error {
	if err := tlsRule(o.in, "payload", payload); err != nil {
		return err
	}
	add, app := payload.(obj), o.app("tls")
	for _, k := range []string{"session_tickets", "cache"} {
		if v, ok := add[k]; ok {
			app[k] = v
		}
	}
	if certs, _ := add["certificates"].(obj); certs != nil {
		names, _ := certs["automate"].([]any)
		for i, n := range names {
			if err := o.certificateName(fmt.Sprintf("payload.certificates.automate[%d]", i), n.(string)); err != nil {
				return err
			}
		}
		all := []any{}
		if generated, ok := app["certificates"].(obj); ok {
			switch have := generated["automate"].(type) {
			case []string:
				for _, n := range have {
					all = append(all, n)
				}
			case []any:
				all = have
			}
		}
		if all = append(all, names...); len(all) > 0 {
			app["certificates"] = obj{"automate": all}
		}
	}
	automation, _ := add["automation"].(obj)
	policies, _ := automation["policies"].([]any)
	generated := app["automation"].(obj)
	for i, p := range policies {
		policy, at := p.(obj), fmt.Sprintf("payload.automation.policies[%d]", i)
		subjects := policy["subjects"].([]any)
		if len(subjects) == 0 {
			return refuse(at+".subjects", "is empty: the policy would apply to every site")
		}
		for j, s := range subjects {
			where := fmt.Sprintf("%s.subjects[%d]", at, j)
			if err := o.certificateName(where, s.(string)); err != nil {
				return err
			}
			if o.subjects[s.(string)] {
				return refuse(where, "%q already has a policy", s)
			}
			o.subjects[s.(string)] = true
		}
		all := generated["policies"].([]obj)
		last := len(all) - 1 // the one for every other name
		issuers, _ := policy["issuers"].([]any)
		if len(issuers) == 0 {
			policy["issuers"] = all[last]["issuers"]
		}
		for _, is := range issuers {
			if is := is.(obj); is["module"] == "internal" {
				name, _ := is["ca"].(string)
				o.authority(name)
			}
		}
		generated["policies"] = slices.Insert(all, last, policy)
	}
	return nil
}

// certificateName accepts the names an Override may manage certificates for.
func (o *overlay) certificateName(at, name string) error {
	zone, wildcard := strings.CutPrefix(name, "*.")
	if !wildcard {
		if o.hosts[name] == "" && slices.Contains(coveredHosts(o.in, []string{name}), name) {
			return refuse(at, "%q is covered by the wildcard certificate of its domain", name)
		}
		return o.unmanaged(at, name)
	}
	if err := validate.Hostname(zone); err != nil {
		return refuse(at, "%q %v", name, err)
	}
	for _, d := range o.in.Domains {
		if validate.HostInZone(zone, d.Name) || validate.HostInZone(d.Name, zone) {
			return refuse(at, "%q overlaps the domain %s, whose certificates are set on the Domains page", name, d.Name)
		}
	}
	return nil
}

// mergePKI adds or tunes certificate authorities.
func (o *overlay) mergePKI(payload any) error {
	if err := pkiRule(o.in, "payload", payload); err != nil {
		return err
	}
	for name, v := range payload.(obj)["certificate_authorities"].(obj) {
		ca := o.authority(name)
		for k, x := range v.(obj) {
			ca[k] = x
		}
	}
	return nil
}

// authority returns a certificate authority of Caddy, added if need be. Caddy
// would add it by itself, but then try to install its root certificate.
func (o *overlay) authority(name string) obj {
	if name == "" {
		name = "local" // Caddy's default
	}
	apps := o.cfg["apps"].(obj)
	pki, ok := apps["pki"].(obj)
	if !ok {
		pki = obj{"certificate_authorities": obj{}}
		apps["pki"] = pki
	}
	all := pki["certificate_authorities"].(obj)
	ca, ok := all[name].(obj)
	if !ok {
		ca = obj{"install_trust": false}
		all[name] = ca
	}
	return ca
}

// finish keeps the hosts of the added sites on the wildcard certificates that
// cover them, as for routes.
func (o *overlay) finish() {
	skip := coveredHosts(o.in, append(portalHosts(o.in), o.extra...))
	if len(skip) == 0 {
		return
	}
	for name, s := range o.servers() {
		if name == "probe" {
			continue
		}
		srv := s.(obj)
		auto, ok := srv["automatic_https"].(obj)
		if !ok {
			auto = obj{}
			srv["automatic_https"] = auto
		}
		auto["skip_certificates"] = skip
	}
}

// objects converts a checked list of objects; dot files stay hidden in every
// file server, as in static routes.
func objects(list any) []obj {
	l := list.([]any)
	out := make([]obj, len(l))
	for i, x := range l {
		out[i] = x.(obj)
		hideDotFiles(x)
	}
	return out
}

func hideDotFiles(v any) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			hideDotFiles(x)
		}
	case obj:
		if v["handler"] == "file_server" {
			v["hide"] = []string{".*"}
		}
		for _, x := range v {
			hideDotFiles(x)
		}
	}
}
