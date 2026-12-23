package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

const (
	appImage = "app:1"
	dbImage  = "db:1"
	// appCompose is a stack of an app and the database it needs.
	appCompose = "services:\n  app:\n    image: " + appImage + "\n    depends_on: [db]\n  db:\n    image: " + dbImage + "\n"
)

var older, newer, database = imageNo(1), imageNo(2), imageNo(3)

// updateEnv is a server with the stack "blog" deployed: "app" runs the image
// older, "db" the image database. The registry has the image newer for the app,
// whose containers live as given.
func updateEnv(t *testing.T, olderLife, newerLife []moment) (*env, *client) {
	t.Helper()
	return updateEnvOf(t, appCompose, 1, olderLife, newerLife)
}

// updateEnvOf is updateEnv with another file, and several containers of the app.
func updateEnvOf(t *testing.T, compose string, replicas int, olderLife, newerLife []moment) (*env, *client) {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.engine.replicas["app"] = replicas
	e.engine.has(appImage, older, olderLife)
	e.engine.has(dbImage, database, staysUp)
	e.engine.publishes(appImage, newer, newerLife)
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "blog", "compose": compose})
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	return e, admin
}

// startUpdate asks for the Update of the app.
func startUpdate(t *testing.T, c *client) {
	t.Helper()
	if r := c.do("POST", "/api/stacks/blog/services/app/update", nil); r.Status != http.StatusAccepted {
		t.Fatalf("update: %d %s", r.Status, r.Raw)
	}
}

// updateShown is the Update in the answer on the services of the stack:
// "step" or "outcome (service: why) (return: why) [service still failing: why]".
func updateShown(c *client) string {
	u, ok := c.do("GET", "/api/stacks/blog/services", nil).Body["update"].(map[string]any)
	if !ok {
		return "none"
	}
	if step, ok := u["step"]; ok {
		return fmt.Sprint(step)
	}
	out := fmt.Sprint(u["outcome"])
	for _, key := range []string{"failure", "return_failure"} {
		if f, ok := u[key].(map[string]any); ok {
			out += fmt.Sprintf(" (%v: %s)", f["service"], f["reason"])
		}
	}
	still, _ := u["still_failing"].([]any)
	for _, v := range still {
		f := v.(map[string]any)
		out += fmt.Sprintf(" [%s: %s]", f["service"], f["reason"])
	}
	return out
}

// updateApp makes an Update of the app and returns what is shown once it is over.
func updateApp(t *testing.T, e *env, c *client) string {
	t.Helper()
	startUpdate(t, c)
	e.srv.Wait()
	return updateShown(c)
}

func TestAnUpdateReplacesTheContainerOfTheServiceOnly(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	if got := updateShown(admin); got != "none" {
		t.Errorf("before any update: %s", got)
	}
	app, db := e.engine.containerOf("blog", "app"), e.engine.containerOf("blog", "db")
	if got := updateApp(t, e, admin); got != updates.Updated {
		t.Fatalf("shown: %s", got)
	}
	if e.engine.running("blog", "app") != newer || e.engine.containerOf("blog", "app") == app {
		t.Error("the app does not run the newer image")
	}
	if e.engine.containerOf("blog", "db") != db {
		t.Error("the database was replaced")
	}
	previous, err := e.store.PreviousImages(t.Context(), "blog")
	if err != nil || len(previous) != 1 || previous["app"].ID != older || previous["app"].Name != appImage {
		t.Errorf("Previous images: %+v %v", previous, err)
	}
	if got := e.audited("stack.update", "%s %s %s %v%s"); !slices.Equal(got, []string{"admin stack.update.end blog trueapp: 010101010101 to 020202020202", "admin stack.update.start blog/app trueapp"}) {
		t.Errorf("audit log: %q", got)
	}

	// The next one finds nothing newer, and changes nothing.
	app = e.engine.containerOf("blog", "app")
	if got := updateApp(t, e, admin); got != updates.UpToDate || e.engine.containerOf("blog", "app") != app {
		t.Errorf("a second update: %s", got)
	}
	if previous, _ := e.store.PreviousImages(t.Context(), "blog"); previous["app"].ID != older {
		t.Errorf("Previous image after an update that changed nothing: %+v", previous)
	}
}

// The answer comes at once; the page then reads where the Update is.
func TestAnUpdateSaysWhereItIs(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, []moment{{state: "running", health: "unhealthy"}})
	var seen []string
	look := func() {
		if now := updateShown(admin); len(seen) == 0 || seen[len(seen)-1] != now {
			seen = append(seen, now)
		}
	}
	recorded := make(chan error, 1)
	e.engine.onDownload = func() {
		look()
		// What a return needs is stored before the download.
		u, err := e.store.GetUpdate(t.Context(), "blog")
		if s := u.Services[0]; err == nil && (s.Name != "app" || s.Image != appImage || s.Ran != older || s.State != updates.WasRunning) {
			err = fmt.Errorf("recorded: %+v", s)
		}
		recorded <- err
	}
	e.engine.onReplace = look
	e.engine.clock.onSleep = look
	// The newer image fails after a moment: there is a watch to see.
	e.engine.publishes(appImage, newer, []moment{{state: "running", health: "starting"}, {after: 3 * time.Second, state: "running", health: "unhealthy"}})
	startUpdate(t, admin)
	e.srv.Wait()
	look()
	if err := <-recorded; err != nil {
		t.Error(err)
	}
	if want := []string{"downloading", "starting", "watching", "returning", "returned (app: its healthcheck fails)"}; !slices.Equal(seen, want) {
		t.Errorf("seen %q, want %q", seen, want)
	}
}

func TestOneUpdateOfAStackAtATime(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	begun, finish := make(chan struct{}), make(chan struct{})
	e.engine.onDownload = func() { close(begun); <-finish }
	startUpdate(t, admin)
	<-begun
	r := admin.do("POST", "/api/stacks/blog/services/db/update", nil)
	close(finish)
	if r.Status != http.StatusConflict || r.code() != "update_running" {
		t.Errorf("a second update: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if got := updateShown(admin); got != updates.Updated {
		t.Errorf("the first one: %s", got)
	}
}

func TestAServiceWithoutAContainerIsNotUpdated(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "notes", "compose": appCompose})
	r := admin.do("POST", "/api/stacks/notes/services/app/update", nil)
	if r.Status != http.StatusConflict || r.code() != "not_deployed" {
		t.Errorf("not deployed: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if strings.Contains(strings.Join(e.stacks.calls, ","), "download:") {
		t.Errorf("calls: %q", e.stacks.calls)
	}
}

func TestAFailedDownloadChangesNothing(t *testing.T) {
	t.Parallel()
	for name, images := range map[string]bool{"without the image": false, "once the tag has moved": true} {
		e, admin := updateEnv(t, staysUp, staysUp)
		e.engine.downloadErr, e.engine.downloadsAnyway = errors.New("connection reset by peer"), images
		app := e.engine.containerOf("blog", "app")
		if got := updateApp(t, e, admin); got != "download_failed (app: connection reset by peer)" {
			t.Errorf("%s: %s", name, got)
		}
		if e.engine.tagged(appImage) != older || e.engine.containerOf("blog", "app") != app {
			t.Errorf("%s: the tag points to %s, container %s", name, e.engine.tagged(appImage), e.engine.containerOf("blog", "app"))
		}
	}
}

// Another stack has moved the tag: a failed download leaves it where it was.
func TestAFailedDownloadPutsTheTagWhereItWas(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	e.engine.has(appImage, imageNo(9), staysUp)
	e.engine.downloadErr, e.engine.downloadsAnyway = errors.New("connection reset by peer"), true
	updateApp(t, e, admin)
	if got := e.engine.tagged(appImage); got != imageNo(9) {
		t.Errorf("the tag points to %s", got)
	}
}

func TestANewContainerIsJudged(t *testing.T) {
	t.Parallel()
	const s = time.Second
	for name, tc := range map[string]struct {
		life []moment
		want string
	}{
		"healthy after a while":            {becomesHealthy, "updated"},
		"unhealthy":                        {[]moment{{state: "running", health: "starting"}, {after: 40 * s, state: "running", health: "unhealthy"}}, "returned (app: its healthcheck fails)"},
		"stopped before it is healthy":     {[]moment{{state: "running", health: "starting"}, {after: 2 * s, state: "exited", health: "starting", exitCode: 3}}, "returned (app: it stopped with exit code 3)"},
		"never healthy":                    {[]moment{{state: "running", health: "starting"}}, "returned (app: it was not healthy after 3 minutes)"},
		"healthy after a restart":          {[]moment{{state: "running", health: "starting"}, {after: s, state: "restarting", restarts: 1}, {after: 9 * s, state: "running", health: "healthy", restarts: 1}}, "updated"},
		"no healthcheck, ends well":        {[]moment{{state: "running"}, {after: 2 * s, state: "exited"}}, "returned (app: it stopped with exit code 0)"},
		"never starts":                     {[]moment{{state: "created"}}, "returned (app: it had not started after 5 minutes)"},
		"no healthcheck, stays up":         {staysUp, "updated"},
		"no healthcheck, stops":            {[]moment{{state: "running"}, {after: 29 * s, state: "exited", exitCode: 1}}, "returned (app: it stopped with exit code 1)"},
		"no healthcheck, stops much later": {[]moment{{state: "running"}, {after: 40 * s, state: "exited", exitCode: 1}}, "updated"},
		"no healthcheck, restarts":         {[]moment{{state: "running"}, {after: 5 * s, state: "running", restarts: 1}}, "returned (app: it restarted)"},
		"no healthcheck, restarting":       {[]moment{{state: "running"}, {after: 5 * s, state: "restarting"}}, "returned (app: it restarted)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnv(t, staysUp, tc.life)
			if got := updateApp(t, e, admin); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

func TestAFailedUpdateBringsThePreviousImageBack(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, becomesHealthy, []moment{{state: "running", health: "unhealthy"}})
	db := e.engine.containerOf("blog", "db")
	if got := updateApp(t, e, admin); got != "returned (app: its healthcheck fails)" {
		t.Fatalf("shown: %s", got)
	}
	check := func(when string) {
		t.Helper()
		if e.engine.tagged(appImage) != older || e.engine.running("blog", "app") != older {
			t.Errorf("%s: the tag points to %s, the app runs %s", when, e.engine.tagged(appImage), e.engine.running("blog", "app"))
		}
	}
	check("after the return")
	if e.engine.containerOf("blog", "db") != db {
		t.Error("the database was replaced")
	}
	mustDo(t, admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
	check(`after "Recreate"`)
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	check(`after "Apply changes"`)
	if previous, err := e.store.PreviousImages(t.Context(), "blog"); err != nil || len(previous) != 0 {
		t.Errorf("Previous images after an update that failed: %+v %v", previous, err)
	}
}

// Compose or Docker may refuse the new container itself.
func TestAContainerThatCannotBeMadeIsAFailure(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	e.engine.replaceErr[newer] = errors.New("exec: no such file")
	if got := updateApp(t, e, admin); got != "returned (app: exec: no such file)" || e.engine.running("blog", "app") != older {
		t.Errorf("shown: %s", got)
	}
}

func TestThePreviousImageMayFailToo(t *testing.T) {
	t.Parallel()
	stops := []moment{{state: "running"}, {after: 5 * time.Second, state: "exited", exitCode: 1}}
	e, admin := updateEnv(t, stops, []moment{{state: "running", health: "unhealthy"}})
	if got := updateApp(t, e, admin); got != "return_failed (app: its healthcheck fails) (app: it stopped with exit code 1)" {
		t.Errorf("shown: %s", got)
	}
	replaced := 0
	for _, call := range e.stacks.calls {
		if strings.HasPrefix(call, "replace:") {
			replaced++
		}
	}
	if replaced != 2 {
		t.Errorf("%d replacements, want the update's and the return's: %q", replaced, e.stacks.calls)
	}
}

// Marineris stopping in the middle is no failure: the Update stays recorded as
// it was, and nothing is returned.
func TestStoppingMarinerisLeavesTheUpdateRecorded(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	watching, stopped := make(chan struct{}), make(chan struct{})
	first := true
	e.engine.clock.onSleep = func() {
		if first {
			first = false
			close(watching)
			<-stopped
		}
	}
	startUpdate(t, admin)
	<-watching
	done := make(chan struct{})
	go func() { e.srv.Stop(); close(done) }()
	for {
		if _, err := e.srv.updates.Start(t.Context(), updates.Request{Stack: "blog"}); !errors.Is(err, store.ErrUpdateRunning) {
			break // the server refuses new ones
		}
		time.Sleep(time.Millisecond)
	}
	close(stopped)
	<-done
	if got := updateShown(admin); got != updates.StepWatching {
		t.Errorf("shown: %s", got)
	}
	if got := e.engine.running("blog", "app"); got != newer {
		t.Errorf("the app runs %s", got)
	}
}

func TestTheRecordOfAnUpdateFollowsItsStack(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	updateApp(t, e, admin)
	mustDo(t, admin, "POST", "/api/stacks/blog/rename", map[string]string{"name": "journal"})
	u, _ := mustDo(t, admin, "GET", "/api/stacks/journal/services", nil).Body["update"].(map[string]any)
	if u["outcome"] != updates.Updated {
		t.Errorf("after the rename: %v", u)
	}
	if p, err := e.store.PreviousImages(t.Context(), "journal"); err != nil || p["app"].ID != older {
		t.Errorf("Previous images after the rename: %+v %v", p, err)
	}
	mustDo(t, admin, "DELETE", "/api/stacks/journal", nil)
	mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "journal", "compose": appCompose})
	if u := mustDo(t, admin, "GET", "/api/stacks/journal/services", nil).Body["update"]; u != nil {
		t.Errorf("a new stack of the same name: %v", u)
	}
	if p, err := e.store.PreviousImages(t.Context(), "journal"); err != nil || len(p) != 0 {
		t.Errorf("Previous images of a new stack of the same name: %+v %v", p, err)
	}
}
