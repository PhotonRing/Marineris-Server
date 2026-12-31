package api

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/updates"
)

// sharedCompose is a stack whose app and web use the share films. db has nothing.
const sharedCompose = appCompose + "    volumes: ['data:/data']\n  web:\n    image: " + dbImage + "\n    volumes: ['films:/films']\nvolumes:\n  data: {}\n  films:\n"

func sharedFile(server string) string {
	return strings.Replace(sharedCompose, "depends_on: [db]", "depends_on: [db]\n    volumes: ['films:/films']", 1) +
		strings.Replace(smbShare, "//nas/", "//"+server+"/", 1)
}

func sharedVolumes() []docker.Volume {
	return []docker.Volume{{Name: "blog_data", Driver: "local", Stack: "blog"}, {Name: "blog_films", Driver: "local", Stack: "blog",
		Options: map[string]string{"type": "cifs", "o": "username=u,password=part1secret", "device": "//old/films"}}}
}

// sharesEnv is the stack "blog" deployed, whose share films was then corrected.
func sharesEnv(t *testing.T) (*env, *client, *fakeShares) {
	t.Helper()
	e, admin := updateEnvOf(t, sharedFile("old"), 1, staysUp, staysUp)
	f := e.withShares(t, sharedVolumes(), map[string][]string{"blog-app-1": {"blog_films"}, "blog-web-1": {"blog_films"}, "blog-db-1": {"blog_data"}})
	mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": sharedFile("new"), "env": "PASSWORD=part2secret\n"})
	e.srv.Wait()
	e.stacks.calls, e.docker.actions = nil, nil
	return e, admin, f
}

const sharesAsked = `{"services":["app","web"],"shares":["films"]}`

// asksShares checks that a deployment asks, and returns what confirms it.
func asksShares(t *testing.T, r resp) map[string]any {
	t.Helper()
	got, err := json.Marshal(r.Body["details"])
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != http.StatusConflict || r.code() != "share_changed" || string(got) != sharesAsked {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	return map[string]any{"confirmed_shares": r.Body["details"]}
}

func TestDeployingAChangedShareAsksFirst(t *testing.T) {
	t.Parallel()
	e, admin, _ := sharesEnv(t)
	const deploy = "/api/stacks/blog/deploy"
	confirm := asksShares(t, admin.do("POST", deploy, nil))
	asksShares(t, admin.do("POST", deploy, map[string]any{}))
	asksShares(t, admin.do("POST", deploy, map[string]any{"confirmed_shares": map[string]any{"shares": []string{"films"}, "services": []string{"app"}}}))
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	if got := e.audited("stack.deploy", "%s %s %s %v"); len(got) != 1 { // the first, before the change
		t.Errorf("audit log: %q", got)
	}
	services := mustDo(t, admin, "GET", "/api/stacks/blog/services", nil)
	if services.Body["pending_changes"] != true || volumeChanges(t, admin, "blog") != `[{"is":"SMB","name":"films","wants":"SMB"}]` {
		t.Errorf("not pending: %s", services.Raw)
	}

	mustDo(t, admin, "POST", deploy, confirm)
	if got := reached(e); !slices.Equal(got, []string{"shares:blog/"}) {
		t.Errorf("reached Docker: %v", got)
	}
	if got := e.audited("volume.", "%s %s %s %v %q"); !slices.Equal(got, []string{testUser + ` volume.recreate blog_films true ""`}) {
		t.Errorf("audit log: %q", got)
	}
	services = mustDo(t, admin, "GET", "/api/stacks/blog/services", nil)
	if services.Body["pending_changes"] != false || volumeChanges(t, admin, "blog") != "[]" {
		t.Errorf("still pending: %s", services.Raw)
	}
	mustDo(t, admin, "POST", deploy, nil) // nothing left to ask
	e.wantNowhere(admin, "part1secret", "part2secret")
}

func TestSavingAndRecreatingAServiceSavesThenAsks(t *testing.T) {
	t.Parallel()
	e, admin, _ := sharesEnv(t)
	const service = "/api/stacks/blog/services/app"
	r := mustDo(t, admin, "PUT", service, map[string]any{"environment": []map[string]string{{"key": "MODE", "value": "dark"}}, "deploy": true})
	if r.Body["deployed"] != false || r.Body["shares_changed"] != true || !strings.Contains(r.Body["compose"].(string), "MODE") {
		t.Fatalf("saved: %s", r.Raw)
	}
	confirm := asksShares(t, admin.do("POST", service+"/recreate", nil))
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	before := []string{e.engine.containerOf("blog", "app"), e.engine.containerOf("blog", "web"), e.engine.containerOf("blog", "db")}
	mustDo(t, admin, "POST", service+"/recreate", confirm)
	if e.engine.containerOf("blog", "app") == before[0] || e.engine.containerOf("blog", "web") == before[1] || e.engine.containerOf("blog", "db") != before[2] {
		t.Error("app and web, and they alone, have new containers")
	}
	if got := e.audited("stack.recreate", "%[3]s %[4]v %[5]s"); !slices.Equal(got, []string{"blog/app true recreated too: web"}) {
		t.Errorf("audit log: %q", got)
	}
	// db does not use the share: nothing is asked.
	mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": sharedFile("other"), "env": "PASSWORD=part2secret\n"})
	mustDo(t, admin, "POST", "/api/stacks/blog/services/db/recreate", nil)
}

// Only .env changes: Docker still has the share with the password of before.
func TestAnotherPasswordAloneIsAChangedShare(t *testing.T) {
	t.Parallel()
	e, admin, _ := sharesEnv(t)
	e.docker.mu.Lock()
	for i, v := range e.docker.volumes {
		if v.Name == "blog_films" {
			options := maps.Clone(v.Options)
			options["device"], options["o"] = "//new/films", strings.ReplaceAll(options["o"], "part1secret", "part2secret")
			e.docker.volumes[i].Options = options
		}
	}
	e.docker.mu.Unlock()
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil) // as in the file: nothing to ask

	const service = "/api/stacks/blog/services/app"
	services := mustDo(t, admin, "GET", "/api/stacks/blog/services", nil)
	share := services.Body["shares"].([]any)[0].(map[string]any)
	delete(share, "used_by")
	share["password"] = "part3secret"
	file := mustDo(t, admin, "GET", "/api/stacks/blog", nil)
	r := mustDo(t, admin, "PUT", service, map[string]any{"version": file.Body["version"], "shares": []any{share}, "deploy": true})
	if r.Body["shares_changed"] != true || r.Body["deployed"] != false || r.Body["compose"] != file.Body["compose"] {
		t.Fatalf("saved: %s", r.Raw)
	}
	mustDo(t, admin, "POST", service+"/recreate", asksShares(t, admin.do("POST", service+"/recreate", nil)))
	e.wantNowhere(admin, "part1secret", "part2secret", "part3secret")
}

func TestAShareUsedElsewhereIsNotApplied(t *testing.T) {
	t.Parallel()
	e, admin, _ := sharesEnv(t)
	confirm := asksShares(t, admin.do("POST", "/api/stacks/blog/deploy", nil))
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "series", "compose": "services: {a: {image: x}}\nvolumes: {theirs: {name: blog_films, external: true}}\n"})
	for _, path := range []string{"/deploy", "/services/web/recreate"} {
		r := admin.do("POST", "/api/stacks/blog"+path, confirm)
		if r.Status != http.StatusConflict || r.code() != "share_in_use" || !strings.Contains(string(r.Raw), `the stack \"series\" uses it too`) {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	r := mustDo(t, admin, "PUT", "/api/stacks/blog/services/app", map[string]any{"environment": []map[string]string{{"key": "MODE", "value": "dark"}}, "deploy": true})
	if r.Body["deployed"] != false || r.Body["shares_changed"] != true {
		t.Errorf("saved: %s", r.Raw)
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	if got := e.audited("volume.", "%s %s %s %v"); len(got) != 0 {
		t.Errorf("audit log: %q", got)
	}
	e.wantNowhere(admin, "part1secret", "part2secret")
}

func TestDockerThatDoesNotAnswerAboutASharesVolumesStopsNothing(t *testing.T) {
	t.Parallel()
	e, admin, _ := sharesEnv(t)
	e.stacks.server = failingVolumes{}
	if r := admin.do("POST", "/api/stacks/blog/deploy", nil); r.Status < 400 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
}

// What the policy says comes before any question.
func TestAStackThatWaitsForTheOwnerDoesNotAskAboutItsShares(t *testing.T) {
	t.Parallel()
	_, admin, _ := sharesEnv(t)
	unsafe := strings.Replace(sharedFile("new"), "  web:\n", "  web:\n    privileged: true\n", 1)
	mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": unsafe, "env": "PASSWORD=part2secret\n"})
	if r := admin.do("POST", "/api/stacks/blog/deploy", nil); r.code() != "waits_for_owner" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

func TestOnlyTheOwnerAppliesAChangedShareOfALockedStack(t *testing.T) {
	t.Parallel()
	e, owner, bob, _ := lockedEnv(t)
	e.withShares(t, []docker.Volume{{Name: "home_films", Driver: "local", Stack: "home", Options: map[string]string{"type": "nfs", "o": "addr=old", "device": ":/films"}}}, nil)
	mustSaveStack(t, owner, usbCompose+"    volumes: ['films:/films']\nvolumes:\n  films: {driver_opts: {type: nfs, o: addr=new, device: ':/films'}}\n", usbEnv)
	for _, path := range []string{"/deploy", "/services/app/recreate"} {
		if r := bob.do("POST", "/api/stacks/home"+path, nil); !lockRefusal(r) {
			t.Errorf("bob, %s: %d %s", path, r.Status, r.Raw)
		}
		if r := owner.do("POST", "/api/stacks/home"+path, nil); r.code() != "share_changed" {
			t.Errorf("Owner, %s: %d %s", path, r.Status, r.Raw)
		}
	}
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
}

// The error can quote the options that Docker had, and those of the file.
func TestAShareThatFailsHalfwayStaysPending(t *testing.T) {
	t.Parallel()
	for _, deletes := range []bool{true, false} {
		e, admin, f := sharesEnv(t)
		f.deletes, f.err = deletes, errors.New("mount o=username=u,pass=part1secret then o=username=u,pass=part2secret: failed")
		confirm := asksShares(t, admin.do("POST", "/api/stacks/blog/deploy", nil))
		if r := admin.do("POST", "/api/stacks/blog/deploy", confirm); r.Status != http.StatusBadGateway || !strings.Contains(string(r.Raw), "failed") {
			t.Fatalf("%d %s", r.Status, r.Raw)
		}
		if mustDo(t, admin, "GET", "/api/stacks/blog/services", nil).Body["pending_changes"] != true {
			t.Error("not pending any more")
		}
		var want []string
		if deletes {
			want = []string{"blog_films false"}
		}
		if got := e.audited("volume.recreate", "%[3]s %[4]v"); !slices.Equal(got, want) {
			t.Errorf("audit log: %q, want %q", got, want)
		}
		e.wantNowhere(admin, "part1secret", "part2secret")
	}
}

// vpn follows app. One of the services that use the share fails: vpn follows the new
// container of app all the same, and stays when app has none.
func TestFollowersAreRecreatedWhenAnotherServiceFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fails    string
		replaced []string
		audited  string
	}{
		"another service":  {"web", []string{"app", "vpn"}, "blog/app false recreated too: web, vpn; no space left on device"},
		"the one followed": {"app", []string{"app"}, "blog/app false recreated too: web; no space left on device"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServiceEnv(t, "app ", "vpn , network_mode: 'service:app'", "web ")
			s.withShares(t, []docker.Volume{{Name: "blog_films", Driver: "local", Stack: "blog", Options: map[string]string{"type": "nfs", "o": "addr=old", "device": ":/films"}}},
				map[string][]string{"blog-app-1": {"blog_films"}, "blog-web-1": {"blog_films"}})
			st, err := s.store.GetStack(t.Context(), "blog")
			if err != nil {
				t.Fatal(err)
			}
			compose := st.Compose + "volumes:\n  films: {driver_opts: {type: nfs, o: addr=new, device: ':/films'}}\n"
			mustDo(t, s.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": compose})
			before := s.containers()
			s.engine.replaceErr[ran(s.no(c.fails))] = errors.New("no space left on device")
			if c.fails == "app" { // its container goes before the share does
				s.stacks.onCall = func(string) { s.engine.removes("blog", "app") }
			}
			const path = "/api/stacks/blog/services/app/recreate"
			asked := s.admin.do("POST", path, nil)
			if r := s.admin.do("POST", path, map[string]any{"confirmed_shares": asked.Body["details"]}); r.Status != http.StatusBadGateway || !strings.Contains(string(r.Raw), "no space left") {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			wantList(t, "replaced", s.replaced(before), c.replaced...)
			wantList(t, "audit log", s.audited("stack.recreate", "%[3]s %[4]v %[5]s"), c.audited)
			if c.fails == "web" {
				wantList(t, "cut off", s.engine.cutOff("blog"))
			}
		})
	}
}

func TestAnAutomaticUpdateLeavesAChangedShare(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	file := "services:\n  app:\n    image: '" + n.image("app") + "'\n    volumes: ['films:/films']\nvolumes:\n  films: {driver_opts: {type: nfs, o: addr=new, device: ':/films'}}\n"
	mustDo(t, n.admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": file})
	mustDo(t, n.admin, "POST", "/api/stacks/blog/deploy", nil)
	n.withShares(t, []docker.Volume{{Name: "blog_films", Driver: "local", Stack: "blog", Options: map[string]string{"type": "nfs", "o": "addr=old", "device": ":/films"}}}, nil)
	n.choose("app")
	n.newer("app", staysUp)
	n.stacks.calls = nil
	if got := n.night(); got != updates.Updated {
		t.Fatal(got)
	}
	if got := volumeChanges(t, n.admin, "blog"); got != `[{"is":"NFS","name":"films","wants":"NFS"}]` {
		t.Errorf("shown: %s", got)
	}
	if slices.ContainsFunc(n.stacks.calls, func(c string) bool { return strings.HasPrefix(c, "shares:") }) {
		t.Errorf("calls: %v", n.stacks.calls)
	}
}
