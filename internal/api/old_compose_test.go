package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/updates"
)

// oldComposeSaid is what tells of an older compose.yml: the problem in the list
// of stacks, the one on the page of the stack, and the alerts of the Dashboard.
func oldComposeSaid(t *testing.T, c *client) string {
	t.Helper()
	listed := mustDo(t, c, "GET", "/api/stacks", nil).array()
	out := []string{fmt.Sprint(listed[0]["update_problem"]), fmt.Sprint(mustDo(t, c, "GET", "/api/stacks/blog/services", nil).Body["update_problem"])}
	for _, a := range mustDo(t, c, "GET", "/api/overview", nil).Body["alerts"].([]any) {
		if m := a.(map[string]any); m["code"] != nil {
			out = append(out, fmt.Sprintf("%s %s %s: %s", m["code"], m["level"], m["link"], m["message"]))
		}
	}
	return strings.Join(out, " | ")
}

const (
	nothingOld = "<nil> | <nil>"
	updatesOld = "old_compose | old_compose | old_compose info /stacks: compose.yml is older than this version of Marineris. " +
		"Everything runs as before, but the Updates of your stacks need the new one."
)

func TestUpdatesAreRefusedWithAnOlderComposeFile(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	if got := oldComposeSaid(t, admin); got != nothingOld {
		t.Errorf("with the file of this version: %s", got)
	}
	e.setDocker(func(f *fakeDocker) { f.imagesFixed = true })
	e.stacks.calls = nil
	for _, path := range []string{"/api/stacks/blog/services/app/update", "/api/stacks/blog/update"} {
		r := admin.do("POST", path, nil)
		if r.Status != http.StatusConflict || r.code() != "old_compose" || !strings.Contains(fmt.Sprint(r.Body["error"]), "docker compose up -d") {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	e.srv.Wait()
	if len(e.stacks.calls) != 0 || updateShown(admin) != "none" {
		t.Errorf("calls %q, update %s", e.stacks.calls, updateShown(admin))
	}
	if got, want := e.audited("stack.update", "%s %s %s %v%.0s"), []string{"admin stack.update.start blog false", "admin stack.update.start blog/app false"}; !slices.Equal(got, want) {
		t.Errorf("audit log: %q, want %q", got, want)
	}
	if got := oldComposeSaid(t, admin); got != updatesOld {
		t.Errorf("said: %s", got)
	}
	// The rest of the stack works as before.
	mustDo(t, admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)

	// The file is replaced: nothing else has to be done.
	e.setDocker(func(f *fakeDocker) { f.imagesFixed = false })
	if got := oldComposeSaid(t, admin); got != nothingOld {
		t.Errorf("once it is replaced: %s", got)
	}
	if got := updateApp(t, e, admin); got != updates.Updated {
		t.Errorf("update: %s", got)
	}
}

// Without an answer, an Update fails on that, and no file is blamed.
func TestDockerNotAnsweringIsNotAnOlderComposeFile(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	e.setDocker(func(f *fakeDocker) { f.imagesErr = errors.New("connection refused") })
	if got := oldComposeSaid(t, admin); got != nothingOld {
		t.Errorf("said: %s", got)
	}
	r := admin.do("POST", "/api/stacks/blog/services/app/update", nil)
	if r.Status < 400 || r.code() == "old_compose" {
		t.Errorf("update: %d %s", r.Status, r.Raw)
	}
	if updateShown(admin) != "none" {
		t.Error("an Update has started")
	}
}

// Docker logs each question as an error: the pages, which ask every few
// seconds, do not repeat it once the answer is yes.
func TestThePagesAskOnceWhenImagesMayBeChanged(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	for range 3 {
		oldComposeSaid(t, admin)
	}
	e.setDocker(func(f *fakeDocker) {
		if f.imagesAsked != 1 {
			t.Errorf("asked %d times", f.imagesAsked)
		}
	})
}

// A file old enough for both CrowdSec and the Updates is told once.
func TestTheDashboardTellsOfAnOlderComposeFileOnce(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		crowdsec, updates bool
		want              string
	}{
		{false, false, "|"},
		{true, false, "the CrowdSec page needs the new one.|/crowdsec"},
		{false, true, "the Updates of your stacks need the new one.|/stacks"},
		{true, true, "the CrowdSec page and the Updates of your stacks need the new one.|/crowdsec"},
	} {
		message, link := oldComposeAlert(tc.crowdsec, tc.updates)
		if _, needs, _ := strings.Cut(message, "but "); needs+"|"+link != tc.want {
			t.Errorf("%v %v: %q %q", tc.crowdsec, tc.updates, message, link)
		}
	}
	// No stack, nothing to update.
	e := newEnv(t)
	admin, _ := e.completeSetup()
	e.setDocker(func(f *fakeDocker) { f.imagesFixed = true })
	for _, a := range mustDo(t, admin, "GET", "/api/overview", nil).Body["alerts"].([]any) {
		if a.(map[string]any)["code"] != nil {
			t.Errorf("without a stack: %v", a)
		}
	}
}
