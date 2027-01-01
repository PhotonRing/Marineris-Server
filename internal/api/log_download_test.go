package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

const webFile = "/api/containers/web-1/logs/download"

// download asks for a log as a file. Whoever calls it reads the answer, at their pace.
func (c *client) download(path string) (res *http.Response, leave context.CancelFunc) {
	c.t.Helper()
	ctx, leave := context.WithCancel(context.Background())
	c.t.Cleanup(leave)
	res, err := http.DefaultClient.Do(c.request("GET", path, nil).WithContext(ctx))
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(res.Body)
		c.t.Fatalf("GET %s: %d %s", path, res.StatusCode, raw)
	}
	return res, leave
}

// huge gives a container a log of n pieces of 16 KB, far more than what the connections
// hold on the way. oneLine: they all are of the same line.
func (f *fakeLogs) huge(id string, n int, oneLine bool) {
	text := bytes.Repeat([]byte("x"), dockerPiece)
	f.set(id, func(l *fakeLog) {
		for i := range n {
			at := noon.Add(time.Duration(i))
			if oneLine {
				at = noon
			}
			l.pieces = append(l.pieces, docker.LogLine{At: at, Text: text, GoesOn: oneLine && i < n-1})
		}
	})
}

// isCut reads an answer to its end, which must not be that of a whole file.
func isCut(t *testing.T, res *http.Response) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, res.Body)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("the download ended as a whole one")
		}
	case <-time.After(10 * time.Second):
		t.Error("the download goes on")
	}
}

// freeSeats waits until nothing is downloaded.
func freeSeats(t *testing.T, c *client) {
	t.Helper()
	for range 200 {
		if r := c.do("GET", webFile+"?check=1", nil); r.Status == 204 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("a seat is still taken")
}

func TestALogIsDownloadedWhole(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	var want strings.Builder
	paris := time.FixedZone("", 3600)
	for i := range 12_000 { // more than a view may show
		at := noon.Add(time.Duration(i) * time.Millisecond)
		e.docker.logs.writes(id, at.In(paris), fmt.Sprint("line ", i))
		fmt.Fprintf(&want, "%s line %d\n", at.Format(time.RFC3339Nano), i)
	}
	long := strings.Repeat("a", dockerPiece-3)
	e.docker.logs.writes(id, noon.Add(time.Hour), "stderr: \x1b[31mno\x1b[0m\tanswer\r")
	// Docker cuts this one in the middle of the code of a colour.
	e.docker.logs.writes(id, noon.Add(time.Hour+1), long+"\x1b[1;31m"+long+"\x1b[0m the end")
	fmt.Fprintf(&want, "2026-12-30T13:00:00Z no      answer\n2026-12-30T13:00:00.000000001Z %s%s the end\n", long, long)

	res, _ := owner.download(webFile)
	got, err := io.ReadAll(res.Body)
	if err != nil || string(got) != want.String() {
		t.Errorf("%d bytes of %d, %v: %.300q", len(got), want.Len(), err, got[max(0, len(got)-200):])
	}
	name := `attachment; filename=web-1_` + time.Now().UTC().Format(time.DateOnly) + `.log`
	if h := res.Header; h.Get("Content-Disposition") != name || h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("%v", h)
	}
}

// Docker mixes the pieces of the two outputs: each line is whole all the same.
func TestALongLineIsNotMixedWithTheOtherOutput(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	piece := func(text string, stderr, goesOn bool) docker.LogLine {
		return docker.LogLine{At: noon, Stderr: stderr, GoesOn: goesOn, Text: []byte(text)}
	}
	a, b := strings.Repeat("a", dockerPiece), strings.Repeat("b", dockerPiece)
	e.docker.logs.set(id, func(l *fakeLog) {
		l.pieces = []docker.LogLine{piece(a, false, true), piece("problem", true, false), piece(b, true, true), piece(" out", false, false), piece("next", false, false), piece(" err", true, false)}
	})
	res, _ := owner.download(webFile)
	got, err := io.ReadAll(res.Body)
	const at = "2026-12-30T12:00:00Z "
	if want := at + a + " out\n" + at + "problem\n" + at + b + " err\n" + at + "next\n"; err != nil || string(got) != want {
		t.Errorf("%v: %d bytes, want %d", err, len(got), len(want))
	}

	// A line without end does not make the other output wait in memory.
	e.docker.logs.set(id, func(l *fakeLog) {
		l.pieces = []docker.LogLine{piece(a, false, true)}
		for range 200 {
			l.pieces = append(l.pieces, piece(b, true, false))
		}
	})
	res, _ = owner.download(webFile)
	in := bufio.NewReader(res.Body)
	for i := range 201 {
		if line, err := in.ReadString('\n'); err != nil || len(line) != len(at)+dockerPiece+1 {
			t.Fatalf("line %d: %d bytes, %v", i, len(line), err)
		}
	}
}

func TestAnEmptyLogIsAnEmptyFile(t *testing.T) {
	t.Parallel()
	_, owner, _ := liveEnv(t, time.Minute)
	res, _ := owner.download(webFile)
	if got, err := io.ReadAll(res.Body); err != nil || len(got) != 0 {
		t.Errorf("%q %v", got, err)
	}
}

// Not in parallel: it measures the memory of the process.
func TestADownloadIsNotHeldInMemory(t *testing.T) { //nolint:paralleltest
	for name, oneLine := range map[string]bool{"lines": false, "one line": true} {
		t.Run(name, func(t *testing.T) {
			e, owner, id := liveEnv(t, time.Minute)
			const pieces, most = 6000, 20 << 20 // 94 MB
			e.docker.logs.huge(id, pieces, oneLine)
			held := func() uint64 {
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				return m.HeapAlloc
			}
			before := held()
			res, _ := owner.download(webFile)
			total := 0
			for {
				n, err := io.CopyN(io.Discard, res.Body, 16<<20)
				total += int(n)
				// What others allocate between the collection and the count is not held: on
				// one processor it can be all of it. What is held shows every time.
				now := held()
				for try := 0; now > before+most && try < 10; try++ {
					now = min(now, held())
				}
				if now > before+most {
					t.Fatalf("%d MB held after %d MB", (now-before)>>20, total>>20)
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if total < pieces*dockerPiece {
				t.Errorf("%d bytes", total)
			}
		})
	}
}

// The limits of the server on a request do not cut a download that progresses, and
// one whose browser takes nothing is cut.
func TestADownloadLastsAsLongAsItProgresses(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.srv.liveLogs.Limits.Downloads = 1
	e.docker.logs.huge(id, 6000, false)
	edge := httptest.NewUnstartedServer(e.srv.Handler(Local))
	edge.Config.ReadTimeout, edge.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	edge.Start()
	t.Cleanup(edge.Close)
	slow := *owner
	slow.base = edge.URL

	res, _ := slow.download(webFile)
	began, total := time.Now(), int64(0)
	for {
		n, err := io.CopyN(io.Discard, res.Body, 8<<20)
		total += n
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("cut after %v and %d MB: %v", time.Since(began), total>>20, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if took := time.Since(began); total < 6000*dockerPiece || took < 900*time.Millisecond {
		t.Errorf("%d MB in %v", total>>20, took)
	}
	// The next request on this connection has its own limits.
	if r := slow.do("GET", webFile+"?check=1", nil); r.Status != 204 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}

	e.srv.downloadWait = 200 * time.Millisecond
	res, _ = slow.download(webFile)
	freeSeats(t, owner)
	isCut(t, res)
}

// A download lasts as long as the session and the rights.
func TestADownloadEndsWithTheRights(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		log     string
		lose    func(e *env, owner, bob *client)
		audited bool
	}{
		"no longer an Administrator": {webFile, func(e *env, _, _ *client) {
			if err := e.store.RemoveGroupMember(e.t.Context(), e.userID("bob"), store.GroupAdmins); err != nil {
				e.t.Fatal(err)
			}
		}, true},
		"no longer sees the Overrides": {"/api/containers/marineris-caddy/logs/download", func(e *env, _, _ *client) {
			if err := e.store.RemoveGroupMember(e.t.Context(), e.userID("bob"), store.GroupProxyAdmins); err != nil {
				e.t.Fatal(err)
			}
		}, true},
		"disabled": {webFile, func(e *env, owner, _ *client) {
			mustDo(e.t, owner, "POST", userPath(e.userID("bob"), "/disable"), nil)
		}, false},
		"session ended": {webFile, func(e *env, _, bob *client) {
			mustDo(e.t, bob, "POST", "/api/auth/logout", nil)
		}, false},
		"session at its longest": {webFile, func(e *env, _, _ *client) {
			e.exec(e.openDB(), `UPDATE sessions SET expires_at = ? WHERE user_id = ?`, time.Now().UTC(), e.userID("bob"))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, id := liveEnv(t, 100*time.Millisecond)
			caddy := strings.Repeat("cd", 32)
			e.docker.system = append(e.docker.system, docker.Container{ID: caddy, Name: "marineris-caddy", Service: "caddy", System: true})
			e.docker.logs.huge(id, 20_000, false)
			e.docker.logs.huge(caddy, 20_000, false)
			secret := e.addUser("bob", store.GroupAdmins, store.GroupProxyAdmins)
			bob := e.edgeClient()
			if r := e.signInDirectAs(bob, "bob", testPassword, secret); r.Status != 200 {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			tab := *bob
			res, _ := bob.download(c.log)
			time.Sleep(300 * time.Millisecond) // checked several times
			if _, err := io.CopyN(io.Discard, res.Body, 30<<20); err != nil {
				t.Fatalf("with the rights: %v", err)
			}
			c.lose(e, owner, &tab)
			time.Sleep(300 * time.Millisecond)
			isCut(t, res)
			entries, err := e.store.ListAudit(t.Context(), 200)
			if err != nil {
				t.Fatal(err)
			}
			audited := 0
			for _, a := range entries {
				if a.Target == downloadRoute && a.Action == "not_allowed" && a.Actor == "bob" && !a.Success {
					audited++
				}
			}
			if c.audited != (audited == 1) || audited > 1 {
				t.Errorf("%d entries in the audit log", audited)
			}
		})
	}
}

// Behind Authelia, the sign-in there is asked for again too. Its restarts, at each
// change of its configuration, cut nothing.
func TestADownloadEndsWithTheSignInAtAuthelia(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answers func(w http.ResponseWriter)
		cut     bool
	}{
		"signed out":              {func(w http.ResponseWriter) { w.WriteHeader(401) }, true},
		"sent to the portal":      {func(w http.ResponseWriter) { w.Header().Set("Location", "/"); w.WriteHeader(302) }, true},
		"someone else":            {func(w http.ResponseWriter) { w.Header().Set("Remote-User", "bob") }, true},
		"does not answer for now": {func(w http.ResponseWriter) { w.WriteHeader(502) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, id := liveEnv(t, 100*time.Millisecond)
			e.setAutheliaProtection(true)
			e.docker.logs.huge(id, 20_000, false)
			var asked, changed atomic.Int32
			authelia := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if h := r.Header; r.URL.Path != "/api/authz/forward-auth" || !strings.Contains(h.Get("Cookie"), "authelia_session=theirs") ||
					h.Get("X-Forwarded-Uri") != webFile || h.Get("X-Forwarded-Method") != "GET" || h.Get("X-Forwarded-Proto") != "https" || h.Get("X-Forwarded-Host") == "" {
					t.Errorf("%s %v", r.URL, h)
				}
				asked.Add(1)
				// For two checks only when it does not answer.
				if n := changed.Load(); n > 0 && (c.cut || changed.Add(1) <= 3) {
					c.answers(w)
					return
				}
				w.Header().Set("Remote-User", testUser)
			}))
			t.Cleanup(authelia.Close)
			e.srv.Config.AutheliaURL = authelia.URL
			owner := e.autheliaClient(testUser)
			owner.header["Cookie"] = "authelia_session=theirs" // the first request has no other session
			res, _ := owner.download(webFile)
			waits := func(n int32) {
				for until := time.Now().Add(10 * time.Second); asked.Load() < n; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(until) {
						t.Fatalf("asked %d times", asked.Load())
					}
				}
			}
			waits(2)
			if _, err := io.CopyN(io.Discard, res.Body, 30<<20); err != nil {
				t.Fatalf("signed in: %v", err)
			}
			changed.Store(1)
			if c.cut {
				isCut(t, res)
				return
			}
			waits(asked.Load() + 5)
			if _, err := io.CopyN(io.Discard, res.Body, 30<<20); err != nil {
				t.Errorf("cut: %v", err)
			}
		})
	}
}

// What fails midway does not end as a whole file.
func TestADownloadThatFailsIsCut(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "one")
	e.docker.logs.set(id, func(l *fakeLog) { l.broken = true })
	res, err := http.DefaultClient.Do(owner.request("GET", webFile, nil))
	if err == nil {
		defer res.Body.Close()
		isCut(t, res)
	}
}

func TestADownloadIsCutWhenMarinerisStops(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.huge(id, 20_000, false)
	res, _ := owner.download(webFile)
	e.srv.EndLiveViews()
	isCut(t, res)
}

// Who may download a log is who may read it live, by every form of reference; a
// refusal is audited, a download is not.
func TestWhoMayDownloadTheLogsOfCaddyAndAuthelia(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.completeSetup()
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	e.addUser("erin", store.GroupAdmins, store.GroupProxyAdmins)
	e.addUser("carol")
	id := func(c string) string { return strings.Repeat(c, 64) }
	e.docker.system = []docker.Container{
		{ID: id("1"), Name: "marineris-caddy", Service: "caddy", System: true},
		{ID: id("2"), Name: "0123456789ab_marineris-authelia", Service: "authelia", System: true},
		{ID: id("3"), Name: "marineris-authelia"},
		{ID: id("4"), Name: "eager_curie", Helper: true},
		{ID: id("5"), Name: "marineris", Service: "marineris", System: true},
	}
	for _, c := range e.docker.system {
		e.docker.logs.writes(c.ID, noon, "written by "+c.ID)
	}
	refusals := 0
	for _, user := range []string{testUser, "erin", "bob", "carol"} {
		c := e.autheliaClient(user)
		for _, ct := range e.docker.system {
			may := user == testUser || user == "erin" || user == "bob" && ct.Name == "marineris"
			for _, ref := range []string{ct.Name, ct.ID, ct.ID[:12], ct.ID[:1]} {
				for query, status := range map[string]int{"": 200, "?check=1": 204} {
					r := c.do("GET", "/api/containers/"+ref+"/logs/download"+query, nil)
					wrote := strings.Contains(string(r.Raw), "written by")
					if may && (r.Status != status || wrote != (query == "")) || !may && (!refused(r) || wrote) {
						t.Errorf("%s, %s%s: %d %s", user, ref, query, r.Status, r.Raw)
					}
					if !may {
						refusals++
					}
				}
			}
		}
	}
	entries, err := e.store.ListAudit(t.Context(), 200)
	if err != nil {
		t.Fatal(err)
	}
	audited := 0
	for _, a := range entries {
		if strings.Contains(a.Action+a.Target, "logs") {
			audited++
			if a.Action != "not_allowed" || a.Target != downloadRoute || a.Success || a.Actor != "bob" && a.Actor != "carol" {
				t.Errorf("audited: %+v", a)
			}
		}
	}
	if audited != refusals {
		t.Errorf("%d entries for %d refusals", audited, refusals)
	}
}

func TestDownloadsHaveLimits(t *testing.T) {
	t.Parallel()
	e, _, id := liveEnv(t, time.Minute)
	limited(e)
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	owner, bob := e.autheliaClient(testUser), e.autheliaClient("bob")
	e.docker.logs.huge(id, 6000, false)

	// So many on the whole server, whoever asks.
	most := livelogs.DefaultLimits.Downloads
	_, leave := bob.download(webFile)
	for range most - 1 {
		owner.download(webFile)
	}
	for _, path := range []string{webFile, webFile + "?check=1"} {
		if r := owner.do("GET", path, nil); r.Status != 429 || r.Body["code"] != "too_many" || !strings.Contains(fmt.Sprint(r.Body["error"]), "already being downloaded") {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	leave()
	freeSeats(t, owner)

	// Each is a view of its User, and a container of the server.
	limits := &e.srv.liveLogs.Limits
	limits.Views = most
	refusedAsTooMany(t, func() resp { owner.download(webFile); return owner.do("GET", webLog, nil) }(), "live logs")
	limits.Views, limits.Containers = 100, most
	refusedAsTooMany(t, bob.do("GET", webLog, nil), "containers at once")
}

func TestADownloadThatCannotBegin(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	if r := owner.do("GET", "/api/containers/engine-99/logs/download", nil); r.Status != 404 || r.Body["error"] != "there is no container with this name" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", "/api/containers/..%2Fx/logs/download", nil); r.Status != 400 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	e.docker.logs.set(id, func(l *fakeLog) { l.unreadable = true })
	for range livelogs.DefaultLimits.Downloads + 1 { // each frees its seat
		if r := owner.do("GET", webFile, nil); r.Status != 409 || r.Body["code"] != "unreadable" || r.Header.Get("Content-Disposition") != "" {
			t.Errorf("%d %s", r.Status, r.Raw)
		}
	}
	e.srv.liveStart = 20 * time.Millisecond
	e.docker.onInspect = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	if r := owner.do("GET", webFile, nil); r.Status != 504 || r.Body["error"] != "Docker does not answer" {
		t.Errorf("Docker hangs: %d %s", r.Status, r.Raw)
	}
}
