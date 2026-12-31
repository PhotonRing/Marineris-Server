package api

import (
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

const (
	appUnmounted = `critical The service "app" of "blog" could not start: the Network share "blog_films" could not be mounted.`
	jobUnmounted = `critical The container "job" could not start: the Network share "blog_films" could not be mounted.`
)

// nas has Docker know the shares of twoShares.
func (e *env) nas() {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	e.docker.volumes = []docker.Volume{
		{Name: "blog_films", Driver: "local", Options: map[string]string{"type": "nfs", "device": ":/films", "o": "addr=nas,nfsvers=4"}},
		{Name: "blog_photos", Driver: "local", Options: map[string]string{"type": "cifs", "device": "//nas/photos", "o": "username=u,password=Zebra1,,Tail2,uid=1000,gid=1000"}},
		{Name: "blog_data", Driver: "local"},
	}
}

// newMeasuredJobOnNAS is a server where the job runs, on a share.
func newMeasuredJobOnNAS(t *testing.T) *measured {
	t.Helper()
	m := newMeasuredJob(t)
	m.nas()
	return m
}

// What Docker 29.10.2 leaves when it starts while a share cannot be mounted, recorded
// on 2026-12-31 for NFS and SMB, refused and without an answer. Whatever the restart
// policy ("always", "unless-stopped", "on-failure"), it tries once: the container stays
// "exited" with the code it ended with when the server stopped, and the error is kept
// with it. With the policy "no", nothing is tried and there is no error. One that
// never started is "created", with code 128, and is not tried again either.
func TestAServiceThatAShareKeepsDownIsAnAlertThatNamesIt(t *testing.T) {
	t.Parallel()
	silent := shareRefused("blog_films", "connection timed out")
	for name, c := range map[string]struct {
		state string
		code  int
		err   string
		want  []string
	}{
		"ended by force":        {"exited", 137, silent, []string{jobUnmounted}},
		"ended as asked":        {"exited", 143, silent, []string{jobUnmounted}},
		"ended with code 0":     {"exited", 0, silent, []string{jobUnmounted}},
		"never started":         {"created", 128, silent, []string{jobUnmounted}},
		"another share":         {"exited", 0, shareRefused("blog_photos", "operation now in progress"), []string{strings.Replace(jobUnmounted, "films", "photos", 1)}},
		"not a share":           {"exited", 1, shareRefused("blog_data", "no such device"), []string{jobLost + "1" + nobodySaw}},
		"another error":         {"created", 127, "exec: \"nothing\": executable file not found in $PATH", []string{jobLost + "127" + nobodySaw}},
		"not started by Docker": {"exited", 137, "", []string{jobLost + "137" + nobodySaw}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMeasuredJobOnNAS(t)
			m.unfollow() // the server stops, and Marineris with it
			m.runs(job(c.state))
			m.docker.counters.refused("job-id", c.code, c.err)
			m.restartMarineris()
			m.during(110 * time.Second)
			m.wantAlerts("before two minutes")
			m.during(30 * time.Second)
			m.wantAlerts("after two minutes", c.want...)
			m.during(time.Hour)
			if got := m.changes(); got != strings.TrimSpace(strings.Repeat("opened ", len(c.want))) {
				t.Errorf("told %q", got)
			}
		})
	}
}

func TestTheAlertOfAShareClosesOnceTheServiceRuns(t *testing.T) {
	t.Parallel()
	m := newMeasuredJobOnNAS(t)
	m.ends("stop-refuses")
	m.docker.counters.refused("job-id", 137, shareRefused("blog_films", "connection refused"))
	m.during(3 * time.Minute)
	m.wantAlerts("Docker was asked to start it", jobUnmounted)

	m.docker.inspectErr = docker.ErrNotRunning
	m.restartMarineris()
	m.during(time.Minute)
	m.docker.inspectErr = nil
	m.during(10 * time.Minute)
	m.wantAlerts("Marineris started again", jobUnmounted)

	m.docker.counters.refused("job-id", 0, "")
	m.starts()
	m.during(5 * time.Minute)
	m.wantAlerts("not five minutes yet", jobUnmounted)
	m.round(10 * time.Second)
	m.wantAlerts("it runs")
	if got := m.changes(); got != "opened closed" {
		t.Errorf("told %q", got)
	}
	for _, action := range m.docker.actions {
		if strings.HasSuffix(action, ":job-id") || strings.HasSuffix(action, ":job") {
			t.Errorf("Marineris did %q", action)
		}
	}
}

// A service crashes, and Docker takes three minutes to find that it cannot mount its
// share again: the Alert waits for the reason. Another service is watched meanwhile.
func TestTheAlertWaitsForAShareThatIsBeingMounted(t *testing.T) {
	t.Parallel()
	m := newMeasuredJobOnNAS(t)
	other := docker.Container{ID: "other-id", Name: "other"}
	m.runs(other)
	m.round(10 * time.Second)
	m.ends("crash")
	m.docker.counters.hold("job-id", true)
	m.happens("other-id", "crash")
	other.State = "exited"
	m.runs(other)
	m.during(3 * time.Minute)
	otherStopped := `critical The container "other" stopped by itself, with exit code 3.`
	m.wantAlerts("Docker mounts the share", otherStopped)
	m.docker.counters.hold("job-id", false)
	m.docker.counters.refused("job-id", 3, shareRefused("blog_films", "connection timed out"))
	m.docker.counters.gone("other")
	m.during(130 * time.Second)
	m.wantAlerts("it gave up", jobUnmounted)

	// A Docker that never answers about a container does not hide a crash for ever.
	m = newMeasuredJobOnNAS(t)
	m.ends("crash")
	m.docker.counters.hold("job-id", true)
	m.during(5 * time.Minute)
	m.wantAlerts("no answer for five minutes", webStopped+"3.")
}

func TestADeploymentThatAShareStopsIsAnAlert(t *testing.T) {
	t.Parallel()
	m := newMeasuredBlog(t)
	m.nas()
	m.round(0)
	before := m.stacks.onCall
	m.stacks.onCall = func(call string) {
		before(call)
		m.engine.halt("blog", "created", "app")
		m.docker.counters.refused(m.engine.containerOf("blog", "app"), 128, shareRefused("blog_films", "connection refused"))
		m.during(10 * time.Minute)
		m.wantAlerts("during the deployment")
	}
	mustDo(t, m.admin, "POST", "/api/stacks/blog/deploy", nil)
	m.stacks.onCall = before
	// Compose made its container anew, and could not start it.
	m.engine.halt("blog", "created", "app")
	m.docker.counters.refused(m.engine.containerOf("blog", "app"), 128, shareRefused("blog_films", "connection refused"))
	m.during(2 * time.Minute)
	m.wantAlerts("just after")
	m.during(20 * time.Second)
	m.wantAlerts("two minutes later", appUnmounted)
	if a := m.openAlerts()[0]; a["link"] != "/stacks/blog" {
		t.Errorf("leads to %v", a["link"])
	}
}

// Neither the address of the share nor what Docker says leaves Marineris.
func TestTheAlertOfAShareTellsOnlyItsName(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.nas()
	h := &hooked{m.measured, map[string]string{}}
	h.add("phone")
	h.sentTo([]string{"email", "phone"}, nil)
	h.receiver.messages()
	m.runs(job("exited"))
	m.docker.counters.refused("job-id", 137, shareRefused("blog_photos", "permission denied"))
	m.during(4 * time.Minute)
	m.wantAlerts("down", strings.Replace(jobUnmounted, "films", "photos", 1))
	body := m.wantMails("down", "ops@example.com: Critical on Marineris: Service stopped")[0].body
	if !strings.HasPrefix(body, "Critical: Service stopped\njob: Network share \"blog_photos\" not mounted\n") {
		t.Errorf("the e-mail: %s", body)
	}
	h.wantSent("down", `phone opened: critical Service stopped, job Network share "blog_photos" not mounted`)
	mustDo(t, m.admin, "GET", "/api/containers/job-id", nil)
	m.wantNowhere(m.admin, "username=", "Zebra1", "Tail2", "permission denied", "error while mounting")
	// The page of the volumes shows the address, and only it.
	told := []string{body, m.log.String(), string(mustDo(t, m.admin, "GET", "/api/alerts", nil).Raw), string(mustDo(t, m.admin, "GET", "/api/alerts/history", nil).Raw)}
	for _, sent := range h.receiver.all {
		told = append(told, sent.Body)
	}
	for _, text := range told {
		for _, part := range []string{"nas/photos", "username=", "Zebra1", "Tail2", "permission denied", "/var/lib/docker"} {
			if strings.Contains(text, part) {
				t.Errorf("%q is told: %s", part, text)
			}
		}
	}
}
