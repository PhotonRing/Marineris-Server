package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
)

const visitorsHubPath = "/api/visitors/hub"

// visitorsEnv is a server whose Hub is open to Visitors, with a route for each
// answer to "who sees it": only "blog" and "photos" are for everyone.
func visitorsEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e, owner := appliedEnv(t)
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	for _, body := range []map[string]any{
		withHub(routeBody("photos", store.AuthNone), "everyone"),
		withHub(routeBody("notes", store.AuthNone), "users"),
		withHub(routeBody("secret", store.AuthNone), "hidden"),
		withHub(routeBody("cloud", store.AuthAuthelia), "users"),
		withHub(routeBody("family", store.AuthRestricted, "family"), "users"),
	} {
		mustDo(t, owner, "POST", "/api/routes", body)
	}
	blog := routeBody("blog", store.AuthNone)
	blog["path_prefix"] = "/news"
	blog["hub"] = map[string]any{"visibility": "everyone", "title": "The blog", "subtitle": "News of Mars"}
	mustDo(t, owner, "POST", "/api/routes", blog)
	off := withHub(routeBody("off", store.AuthNone), "everyone")
	off["enabled"] = false
	mustDo(t, owner, "POST", "/api/routes", off)
	openHub(t, owner, true)
	return e, owner
}

// putHubSetting saves the general settings with the Hub open or not.
func putHubSetting(c *client, open bool) resp {
	st := c.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["hub_open_to_visitors"] = open
	return c.do("PUT", "/api/settings", st)
}

func openHub(t *testing.T, c *client, open bool) {
	t.Helper()
	if r := putHubSetting(c, open); r.Status != 200 || r.Body["hub_open_to_visitors"] != open {
		t.Fatalf("open the Hub %v: %d %s", open, r.Status, r.Raw)
	}
}

func TestVisitorsSeeTheAppsShownToEveryoneAndNothingElse(t *testing.T) {
	t.Parallel()
	e, owner := visitorsEnv(t)
	mustDo(t, owner, "PUT", "/api/branding", map[string]any{"name": "Olympus", "accent": "#e8743b"})
	r := mustDo(t, e.edgeClient(), "GET", visitorsHubPath, nil)
	// The whole answer: a new field is a new thing told to strangers.
	want := `{"title":"Marineris","background":false,"brand":{"name":"Olympus","accent":"#e8743b"},"tiles":[` +
		`{"id":1,"title":"photos","subtitle":"","url":"https://photos.example.com/"},` +
		`{"id":6,"title":"The blog","subtitle":"News of Mars","url":"https://blog.example.com/news/"}]}`
	if got := strings.TrimSpace(string(r.Raw)); got != want {
		t.Errorf("the Visitors' Hub:\n%s\nwant:\n%s", got, want)
	}
	// Whatever is stored, a route that is not Public is not shown.
	if _, err := e.openDB().Exec(`UPDATE routes SET hub_visibility = 'everyone'`); err != nil {
		t.Fatal(err)
	}
	if got := hubTitles(e.edgeClient().do("GET", visitorsHubPath, nil)); fmtList(got) != "[The blog notes photos secret]" {
		t.Errorf("with everyone stored on every route: %v", got)
	}
}

func TestVisitorsEndpointsIgnoreWhoAsks(t *testing.T) {
	t.Parallel()
	e, owner := visitorsEnv(t)
	want := e.edgeClient().do("GET", visitorsHubPath, nil).Raw
	sessions := func() (n int) {
		if err := e.openDB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := sessions()
	named := e.autheliaClient(testUser)
	withCookie := e.edgeClient()
	withCookie.cookie = owner.cookie
	both := e.autheliaClient("carol")
	both.cookie = owner.cookie
	for name, c := range map[string]*client{"Remote-User": named, "a session cookie": withCookie, "both, of two people": both} {
		r := c.do("GET", visitorsHubPath, nil)
		if r.Status != 200 || string(r.Raw) != string(want) || r.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %s, cookies %q", name, r.Status, r.Raw, r.Header.Get("Set-Cookie"))
		}
	}
	if got := sessions(); got != before {
		t.Errorf("sessions: %d, want %d", got, before)
	}
}

func TestVisitorsEndpointsExistOnlyWhileTheHubIsOpen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	visitor := func(what string, c *client, status int) {
		t.Helper()
		if r := c.do("GET", visitorsHubPath, nil); r.Status != status || (status != 200 && r.code() != "not_found") {
			t.Errorf("%s: %d %s, want %d", what, r.Status, r.Raw, status)
		}
	}
	open := func(on bool) {
		if _, err := e.store.UpdateSettings(t.Context(), func(s *store.Settings) error { s.HubOpenToVisitors = on; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	open(true)
	visitor("before setup", e.edgeClient(), 404)
	open(false)
	e.completeSetup()
	visitor("a new server", e.edgeClient(), 404)
	open(true)
	visitor("open", e.edgeClient(), 200)
	visitor("on the local listener", e.localClient(), 404)
	if r := e.edgeClient().do("POST", visitorsHubPath, "{}"); r.Status == 200 {
		t.Errorf("POST: %d", r.Status)
	}
	// Read on every request, whatever Authelia still lets through.
	open(false)
	visitor("closed", e.edgeClient(), 404)
}

func TestVisitorsRoutesOnlyReadUnderTheirPrefix(t *testing.T) {
	t.Parallel()
	good := Route{Method: "GET", Pattern: "/api/visitors/new", Access: Visitors, Who: Anyone}
	if err := validateRoutes([]Route{good}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Route){
		"a change":               func(r *Route) { r.Method = "POST" },
		"the local listener":     func(r *Route) { r.LocalOnly = true },
		"another prefix":         func(r *Route) { r.Pattern = "/api/hub" },
		"a User":                 func(r *Route) { r.Who = AnyUser },
		"another level there":    func(r *Route) { r.Access = Public },
		"a session route there":  func(r *Route) { r.Access, r.Who = Authed, AnyUser },
		"no decision on callers": func(r *Route) { r.Who = 0 },
	} {
		bad := good
		change(&bad)
		if err := validateRoutes([]Route{bad}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestOpeningTheHubNeedsAnAdministratorAndAStepUp(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	closed := e.autheliaFile()
	if mustDo(t, owner, "GET", "/api/settings", nil).Body["hub_open_to_visitors"] != false {
		t.Error("a new server is not closed to Visitors")
	}
	st := mustDo(t, owner, "GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["hub_open_to_visitors"] = true
	if r := e.signedIn("carol").do("PUT", "/api/settings", st); !refused(r) {
		t.Errorf("a User: %d %s", r.Status, r.Raw)
	}
	stale := e.autheliaClient("bob")
	stale.do("GET", "/api/auth/session", nil)
	if r := stale.do("PUT", "/api/settings", st); r.code() != "reauth_required" {
		t.Errorf("without a step-up: %d %s", r.Status, r.Raw)
	}
	if e.autheliaFile() != closed {
		t.Error("a refused change reached Authelia")
	}

	bob := e.signedIn("bob") // an Administrator, neither Owner nor Proxy & SSO Administrator
	openHub(t, bob, true)
	if !strings.Contains(e.autheliaFile(), "policy: bypass") {
		t.Error("open: Authelia lets no Visitor in")
	}
	// Saved without the setting: left as it is.
	delete(st, "hub_open_to_visitors")
	if r := mustDo(t, bob, "PUT", "/api/settings", st); r.Body["hub_open_to_visitors"] != true {
		t.Errorf("saved without the setting: %s", r.Raw)
	}
	openHub(t, bob, false)
	if got := e.autheliaFile(); got != closed {
		t.Errorf("closed again:\n%s\nwant:\n%s", got, closed)
	}
	got := slices.DeleteFunc(e.audited("settings.update", "%[1]s %[4]v %[5]s"), func(s string) bool { return !strings.Contains(s, "Visitors") })
	if want := []string{"bob true Hub: closed to Visitors", "bob true Hub: open to Visitors"}; !slices.Equal(got, want) {
		t.Errorf("audit: %q, want %q", got, want)
	}
}

func TestAnOpenHubAutheliaRefusesIsUndone(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	mustDo(t, owner, "POST", "/api/domains", map[string]any{"name": "example.com"})
	e.configs.AutheliaHealth = func(context.Context) error {
		b, err := os.ReadFile(path.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
		if err == nil && strings.Contains(string(b), "policy: bypass") {
			err = errors.New("not answering")
		}
		return err
	}
	r := putHubSetting(owner, true)
	if r.Status != 502 || r.code() != "apply_failed" || !strings.Contains(errorMessage(r), "not answering") {
		t.Fatalf("unhealthy: %d %s", r.Status, r.Raw)
	}
	if mustDo(t, owner, "GET", "/api/settings", nil).Body["hub_open_to_visitors"] != false || strings.Contains(e.autheliaFile(), "bypass") {
		t.Error("the change was not undone")
	}
	if r := e.edgeClient().do("GET", visitorsHubPath, nil); r.Status != 404 {
		t.Errorf("a Visitor after the refusal: %d", r.Status)
	}
}

// policyRule is a rule of Authelia's configuration.
type policyRule struct {
	Domain    []string `yaml:"domain"`
	Resources []string `yaml:"resources"`
	Methods   []string `yaml:"methods"`
	Subject   []string `yaml:"subject"`
	Policy    string   `yaml:"policy"`
}

// policyFor is what Authelia 4.39 decides for a request on the web interface
// without a sign-in: the first rule that matches the decoded path once cleaned
// (utils.URLPathFullClean), followed by the query.
func policyFor(t *testing.T, rules []policyRule, method, uri string) string {
	t.Helper()
	u, err := url.ParseRequestURI("https://" + uiHost + uri)
	if err != nil {
		return "refused" // Authelia answers 400
	}
	p := path.Clean(u.Path)
	if len(u.Path) > 1 && strings.HasSuffix(u.Path, "/") {
		p += "/"
	}
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	for _, r := range rules {
		if !slices.Contains(r.Domain, uiHost) || (len(r.Methods) > 0 && !slices.Contains(r.Methods, method)) {
			continue
		}
		if len(r.Resources) == 0 || slices.ContainsFunc(r.Resources, func(re string) bool { return regexp.MustCompile(re).MatchString(p) }) {
			return r.Policy
		}
	}
	return "deny"
}

func (e *env) accessRules() []policyRule {
	e.t.Helper()
	in, err := e.configs.AutheliaInput(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	cfg, _, err := authelia.Render(in)
	if err != nil {
		e.t.Fatal(err)
	}
	var doc struct {
		AccessControl struct {
			Rules []policyRule `yaml:"rules"`
		} `yaml:"access_control"`
	}
	if err := yaml.Unmarshal(cfg, &doc); err != nil {
		e.t.Fatal(err)
	}
	return doc.AccessControl.Rules
}

// uiPages are the pages of the web interface, as its source declares them.
func uiPages(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("../../web/src/App.svelte")
	if err != nil {
		t.Fatal(err)
	}
	var pages []string
	for _, m := range regexp.MustCompile(`(?:\bpath: |startsWith\()'(/[^']*)'`).FindAllStringSubmatch(string(src), -1) {
		pages = append(pages, m[1], strings.TrimSuffix(m[1], "/")+"/x")
	}
	if len(pages) < 30 || !slices.Contains(pages, "/settings") || !slices.Contains(pages, "/stacks/x") {
		t.Fatalf("the pages are no longer found in App.svelte: %v", pages)
	}
	return pages
}

var everyMethod = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE", "PROPFIND", "get"}

// The guard for the future: with the Hub open, Authelia lets a request without
// a sign-in through to the home page and the Visitors' endpoints only, and only
// to read. A new endpoint or page is covered without a change here.
func TestAutheliaLetsVisitorsReachTheirListOnly(t *testing.T) {
	t.Parallel()
	e, _ := visitorsEnv(t)
	rules := e.accessRules()
	passes := func(method, uri string) bool { return policyFor(t, rules, method, uri) == "bypass" }
	reads := func(method string) bool { return method == "GET" || method == "HEAD" }
	wildcard := regexp.MustCompile(`\{[a-z]+\}`)
	for _, rt := range e.srv.Routes() {
		for _, method := range everyMethod {
			let := false
			for _, value := range []string{"1", "x", "logo", "hub", "caddy"} {
				uri := wildcard.ReplaceAllString(rt.Pattern, value)
				let = let || passes(method, uri) || passes(method, uri+"?v=1")
			}
			if want := rt.Access == Visitors && reads(method); let != want {
				t.Errorf("%s on %s (%s): passes=%v, want %v", method, rt.Pattern, rt.Access, let, want)
			}
		}
	}
	for _, method := range everyMethod {
		for _, uri := range []string{"/", "/?from=portal", "/assets/index--ZZOtJq9.js", "/assets/index-CM94ljVY.css", "/branding/theme.json",
			"/branding/favicon-32.png", "/branding/icon-192.png", "/branding/background.webp", "/branding/wordmark.svg", visitorsHubPath,
			"/api/visitors/icons/12?v=abc", "/api/visitors/brand/logo?v=abc"} {
			if got := passes(method, uri); got != reads(method) {
				t.Errorf("%s %s: passes=%v", method, uri, got)
			}
		}
		for _, page := range uiPages(t) {
			if passes(method, page) || passes(method, page+"?x=/") {
				t.Errorf("%s on the page %s passes", method, page)
			}
		}
	}
	for _, uri := range []string{
		"/assets", "/assets/", "/assets/index.js/", "/assets/a/b.js", "/assets/.env", "/assets/index.html", "/assets/a.js%0a", "/assets/a.js?/api",
		"/branding/", "/branding/x.png", "/branding/theme.json/", "/branding/themeXjson", "/branding/logo-full.svg", "/%0a", "/%0A?x", "/x?/", "/index.html",
		"/api", "/api/", "/api/visitors", "/api/visitors/", "/api/visitors/hub/", "/api/visitors/hub/x", "/api/visitors/hub%0a", "/api/visitors/hub%0a/x",
		"/api/visitors/hub/../../auth/session", "/api/visitors/hub/%2e%2e/%2e%2e/auth/session", "/api/visitors%2f..%2fauth%2fsession",
		"/api/visitors/icons/", "/api/visitors/icons/x", "/api/visitors/icons/1x", "/api/visitors/icons/1/x", "/api/visitors/icons/-1", "/api/visitors/icons/1%0a",
		"/api/visitors/icons/%D9%A1", "/api/visitors/brand/x", "/api/visitors/brand/logo/x", "/API/visitors/hub", "/x/api/visitors/hub",
		"//api//auth//session", "/assets/../api/auth/session", "/assets/..%2fapi/auth/session", "/api/auth/session?/", "/api/auth/session#/",
	} {
		if passes("GET", uri) {
			t.Errorf("GET %s passes", uri)
		}
	}

	// Closed, nothing passes.
	openHub(t, e.signedIn(testUser), false)
	for _, r := range e.accessRules() {
		if r.Policy == "bypass" {
			t.Errorf("closed: %+v", r)
		}
	}
}

// Authelia decides on the decoded, cleaned path. Whatever the spelling of a
// path it lets through, Marineris answers what anyone may read, and no name in
// the request opens a session.
func TestAPathSpelledOtherwiseIsAnsweredToNobody(t *testing.T) {
	t.Parallel()
	e, _ := visitorsEnv(t)
	rules := e.accessRules()
	targets := []string{"", "api/visitors/hub", "api/visitors/icons/1", "assets/x.js"}
	uris := []string{"//", "//api/visitors/hub", "/./api/visitors/hub", "/api//visitors/hub", "/api%2Fvisitors%2Fhub", "/api/visitors%2fhub", "/%3Fapi", "/%3f/api/auth/session",
		"/api/auth/session/../../../", "/api/auth/session/%2e%2e/%2e%2e/visitors/hub", "/api/auth/session/%2e%2e%2f%2e%2e%2f%2e%2e%2f"}
	// A value of a path that climbs out of its endpoint.
	wildcard := regexp.MustCompile(`\{[a-z]+\}`)
	for _, rt := range e.srv.Routes() {
		if rt.Method != "GET" || !wildcard.MatchString(rt.Pattern) {
			continue
		}
		for _, target := range targets {
			for _, slash := range []string{"%2f", "%2F"} {
				for up := 1; up <= 6; up++ {
					value := strings.Repeat("%2e%2e"+slash, up) + strings.ReplaceAll(target, "/", slash)
					uris = append(uris, wildcard.ReplaceAllLiteralString(rt.Pattern, value))
				}
			}
		}
	}
	let := 0
	for _, uri := range uris {
		if policyFor(t, rules, "GET", uri) != "bypass" {
			continue
		}
		let++
		req, err := http.NewRequest("GET", e.edge.URL+uri, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Remote-User", testUser)
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest || len(res.Cookies()) > 0 {
			t.Errorf("%s: %d, cookies %v", uri, res.StatusCode, res.Cookies())
		}
	}
	if let < 20 {
		t.Errorf("only %d of the %d spellings pass Authelia: the test proves little", let, len(uris))
	}
	// Plain paths are served, a trailing slash included.
	for _, uri := range []string{"/", "/stacks/my-app/", "/?a=%2f..", "/api/health", "/stacks/a%20b"} {
		if r := e.edgeClient().do("GET", uri, nil); r.Status != 200 {
			t.Errorf("%s: %d", uri, r.Status)
		}
	}
}

// The Proxy & SSO page says that the Hub is open on the line of the web
// interface, and what the rule that opens it is limited to.
func TestTheConfigSummarySaysThatTheHubIsOpen(t *testing.T) {
	t.Parallel()
	_, owner := visitorsEnv(t)
	summary := func() (open []string, bypass []any) {
		t.Helper()
		body := mustDo(t, owner, "GET", "/api/config/summary", nil).Body
		for _, x := range body["caddy"].(map[string]any)["sites"].([]any) {
			if s := x.(map[string]any); s["hub_open"] == true {
				open = append(open, s["address"].(string))
			}
		}
		for _, x := range body["authelia"].(map[string]any)["rules"].([]any) {
			r := x.(map[string]any)
			methods := r["methods"].([]any)
			if r["policy"] == "bypass" {
				bypass = append(bypass, methods)
			} else if len(methods) != 0 {
				t.Errorf("a rule for every method says %v", methods)
			}
		}
		return open, bypass
	}
	open, bypass := summary()
	if !slices.Equal(open, []string{uiHost}) || !reflect.DeepEqual(bypass, []any{[]any{"GET", "HEAD"}}) {
		t.Errorf("open: sites %v, bypass rules %v", open, bypass)
	}
	openHub(t, owner, false)
	if open, bypass := summary(); open != nil || bypass != nil {
		t.Errorf("closed: sites %v, bypass rules %v", open, bypass)
	}
}
