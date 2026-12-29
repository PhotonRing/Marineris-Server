package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

const blogApp, journalApp = "blog-app-1", "journal-app-1"

// newMeasuredBlog is a server with the stack "blog" deployed, whose containers go
// when it is taken down, as Docker's do.
func newMeasuredBlog(t *testing.T) *measured {
	t.Helper()
	e, admin := updateEnv(t, staysUp, staysUp)
	m := &measured{env: e, admin: admin, at: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	m.server(1000, 1000, 4*gib, 8*gib)
	e.stacks.onCall = func(call string) {
		what, name, _ := strings.Cut(call, ":")
		name, _, _ = strings.Cut(name, ":")
		if what == "down" || what == "move" {
			e.engine.removes(name)
		}
	}
	return m
}

func (m *measured) rename(from, to string) {
	m.t.Helper()
	mustDo(m.t, m.admin, "POST", "/api/stacks/"+from+"/rename", map[string]string{"name": to})
}

func (m *measured) create(name, compose string) {
	m.t.Helper()
	mustDo(m.t, m.admin, "POST", "/api/stacks", map[string]any{"name": name, "compose": compose})
}

// wantNoHistory checks samples and averages.
func (m *measured) wantNoHistory(stack string) {
	m.t.Helper()
	for period := range spans {
		got := m.serviceOver(stack, "app", period)
		if got.Memory.Average != nil || got.CPU.Average != nil || got.MemoryLimit != nil {
			m.t.Errorf("%s has a history over %s: memory %s, limit %v", stack, period, inGiB(got.Memory), got.MemoryLimit)
		}
	}
}

func (m *measured) wantMemoryOf(stack, period, want string) {
	m.t.Helper()
	if got := inGiB(m.serviceOver(stack, "app", period).Memory); got != want {
		m.t.Errorf("memory of %s over %s: %s, want %s", stack, period, got, want)
	}
}

func TestTheHistoryFollowsARenamedStack(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	// A project made outside Marineris had the new name.
	outside := docker.Container{ID: "outside", Name: journalApp, Stack: "journal", Service: "app"}
	m.runs(outside)
	m.uses(journalApp, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 7 * gib, MemoryLimit: 7 * gib})
	m.next(blogApp, 100, 1000, gib)
	m.next(blogApp, 300, 2000, 3*gib)
	m.round(48 * time.Hour) // 3 GiB, and averages of the two before
	outside.State = "exited"
	m.runs(outside)

	m.rename("blog", "journal")
	m.uses(blogApp, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 6 * gib}) // gone
	m.next(journalApp, 100, 1000, 5*gib)
	m.next(journalApp, 500, 2000, 5*gib)
	m.wantMemoryOf("journal", "1h", "26T10:00:20 3.000, 26T10:00:30 5.000, 26T10:00:40 5.000, 5.000, 4.333, 5.000")
	m.wantMemoryOf("journal", "7d", "24T10:00:00 2.000, 26T10:00:00 4.333, 5.000, 3.400, 4.333")
	m.wantMemoryOf("journal", "90d", "24T06:00:00 2.000, 26T06:00:00 4.333, 5.000, 3.400, 4.333")
	wantPoints(t, "processor", m.service("journal", "app").CPU, "-", "40.0")

	// And averages worked out since.
	m.silent(journalApp)
	m.round(48 * time.Hour)
	m.wantMemoryOf("journal", "90d", "24T06:00:00 2.000, 26T06:00:00 4.333, -, 3.400, 4.333")

	m.create("blog", appCompose)
	m.wantNoHistory("blog")
}

func TestTheHistoryGoesWithADeletedStack(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.next(blogApp, 100, 1000, gib)
	m.round(48 * time.Hour)
	mustDo(t, m.admin, "DELETE", "/api/stacks/blog", nil)
	m.round(10 * time.Second)
	m.create("blog", appCompose)
	m.wantNoHistory("blog")
	// It has a history of its own from then on.
	mustDo(t, m.admin, "POST", "/api/stacks/blog/deploy", nil)
	m.next(blogApp, 100, 1000, 2*gib)
	m.wantMemoryOf("blog", "90d", "26T06:00:00 2.000, 2.000, 2.000, 2.000")
}

// Docker was asked before, the file is written after.
func TestARoundUnderWayWritesNothingUnderAFormerName(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(*measured){
		"rename": func(m *measured) { m.rename("blog", "journal") },
		"delete": func(m *measured) { mustDo(m.t, m.admin, "DELETE", "/api/stacks/blog", nil) },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredBlog(t)
			m.runs(docker.Container{ID: "outside", Name: journalApp, Stack: "journal", Service: "app"})
			m.uses(journalApp, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 7 * gib})
			m.next(blogApp, 100, 1000, gib)

			m.docker.counters.onAsk = func(name string) {
				if name == blogApp {
					change(m)
				}
			}
			m.next(blogApp, 200, 2000, 2*gib)
			m.docker.counters.onAsk = nil
			if what == "rename" {
				m.wantMemoryOf("journal", "1h", "24T10:00:10 1.000, -, 1.000, 1.000")
			}
			m.create("blog", appCompose)
			m.wantNoHistory("blog")
			// The next one measures as before.
			mustDo(t, m.admin, "POST", "/api/stacks/blog/deploy", nil)
			m.next(blogApp, 300, 3000, 3*gib)
			m.wantMemoryOf("blog", "1h", "24T10:00:30 3.000, 3.000, 3.000, 3.000")
		})
	}
}

func TestAFailedRenameOrDeletionLeavesTheHistory(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		call         string // where it fails
		method, path string
	}{
		"rename": {"move:blog:journal", "POST", "/api/stacks/blog/rename"},
		"delete": {"remove:blog", "DELETE", "/api/stacks/blog"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredBlog(t)
			m.next(blogApp, 100, 1000, gib)
			m.round(48 * time.Hour)
			before := inGiB(m.serviceOver("blog", "app", "90d").Memory)
			db, err := sql.Open("sqlite", m.srv.Config.DBPath())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			m.stacks.onCall = func(call string) {
				if call != c.call {
					return
				}
				if _, err := db.Exec(`CREATE TRIGGER no_rename BEFORE UPDATE ON stacks BEGIN SELECT RAISE(ABORT, 'refused'); END;
					CREATE TRIGGER no_delete BEFORE DELETE ON stacks BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
					t.Error(err)
				}
			}
			if r := m.admin.do(c.method, c.path, map[string]string{"name": "journal"}); r.Status < 400 {
				t.Fatalf("it succeeded: %d %s", r.Status, r.Raw)
			}
			m.wantMemoryOf("blog", "90d", before)
			m.round(10 * time.Second)
			m.wantMemoryOf("blog", "1h", "26T10:00:10 1.000, 26T10:00:20 1.000, 1.000, 1.000, 1.000")
		})
	}
}

func TestAHistoryThatCannotFollowFailsNothing(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.next(blogApp, 100, 1000, gib)
	db, err := sql.Open("sqlite", m.srv.Config.MeasurementsPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER stuck BEFORE UPDATE ON subjects BEGIN SELECT RAISE(ABORT, 'the disk is full'); END;
		CREATE TRIGGER stay BEFORE DELETE ON subjects BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	m.rename("blog", "journal")
	if log := m.log.String(); !strings.Contains(log, "the measurements of a stack did not follow its new name") {
		t.Errorf("the rename is not logged:\n%s", log)
	}
	m.next(journalApp, 100, 1000, gib)
	mustDo(t, m.admin, "DELETE", "/api/stacks/journal", nil)
	if log := m.log.String(); !strings.Contains(log, "the measurements of a deleted stack are still there") {
		t.Errorf("the deletion is not logged:\n%s", log)
	}
	if r := m.admin.do("GET", "/api/stacks/journal", nil); r.Status != http.StatusNotFound {
		t.Errorf("the stack is still there: %d", r.Status)
	}
}

// A stack stored under the name of Marineris's own project is not its project.
func TestDeletingAStackNamedAsMarinerisLeavesItsHistory(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	const caddy = "marineris-caddy-1"
	add := func() {
		t.Helper()
		if err := m.store.CreateStack(t.Context(), &store.Stack{Name: "marineris", Compose: "services:\n  app:\n    image: nginx\n"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.srv.Stacks.CheckName(t.Context(), "marineris"); !errors.Is(err, stacks.ErrOwnProject) {
		t.Fatalf("not the own project: %v", err)
	}
	add()
	m.runs(docker.Container{Name: caddy, Stack: "marineris", Service: "app"})
	m.next(caddy, 100, 1000, gib)
	mustDo(t, m.admin, "DELETE", "/api/stacks/marineris", nil)
	add()
	m.wantMemoryOf("marineris", "1h", "24T10:00:10 1.000, 1.000, 1.000, 1.000")
}

func TestAServiceRemovedFromItsFileKeepsItsHistory(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.next(blogApp, 100, 1000, gib)
	edit := func(compose string) {
		t.Helper()
		mustDo(t, m.admin, "PUT", "/api/stacks/blog", map[string]any{"compose": compose})
	}
	edit("services:\n  db:\n    image: " + dbImage + "\n")
	m.engine.removes("blog")
	m.round(89 * 24 * time.Hour)
	edit(appCompose)
	if got := m.serviceOver("blog", "app", "90d").Memory.Average; got == nil || *got != gib {
		t.Errorf("after 89 days: %v", got)
	}
	m.round(2 * 24 * time.Hour)
	m.round(-2 * 24 * time.Hour) // what a period of 90 days would show
	m.wantNoHistory("blog")
}

// Whose network a service uses is known as of the last round: it follows at once.
func TestWhereToLookFollowsItsStack(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	const compose = "services:\n  app:\n    image: nginx\n  vpn:\n    image: nginx\n"
	m.create("shows", compose)
	m.create("others", compose)
	m.runs(docker.Container{Name: "shows-vpn-1", Stack: "shows", Service: "vpn"})
	m.runs(docker.Container{Name: "shows-app-1", Stack: "shows", Service: "app", NetworkMode: "container:shows-vpn-1"})
	m.runs(docker.Container{Name: "others-app-1", Stack: "others", Service: "app", NetworkMode: "container:shows-vpn-1"})
	// Outside projects of the new name.
	m.runs(docker.Container{Name: "films-vpn-1", Stack: "films", Service: "vpn", NetworkMode: "host"})
	m.round(10 * time.Second)

	m.rename("shows", "films")
	vpn := measurements.Elsewhere{Uses: "container", Container: "shows-vpn-1", Stack: "films", Service: "vpn"}
	wantElsewhere(t, "renamed", m.service("films", "app").Network.Elsewhere, vpn)
	wantElsewhere(t, "another stack that uses it", m.service("others", "app").Network.Elsewhere, vpn)
	if e := m.service("films", "vpn").Network.Elsewhere; e != nil {
		t.Errorf("left by the outside project: %+v", e)
	}
	m.create("shows", compose)
	if e := m.service("shows", "app").Network.Elsewhere; e != nil {
		t.Errorf("a new stack of the former name: %+v", e)
	}

	mustDo(t, m.admin, "DELETE", "/api/stacks/films", nil)
	m.create("films", compose)
	if e := m.service("films", "app").Network.Elsewhere; e != nil {
		t.Errorf("a new stack of a deleted one's name: %+v", e)
	}
	wantElsewhere(t, "of a deleted stack", m.service("others", "app").Network.Elsewhere, measurements.Elsewhere{Uses: "container", Container: "shows-vpn-1"})
}
