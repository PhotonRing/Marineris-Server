package updates

import (
	"context"
	"fmt"
	"slices"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	// steadyFor is how long a service without a healthcheck has to stay up.
	steadyFor = 30 * time.Second
	// watchLimit is how long a service may take to start properly, and taskLimit
	// how long a one-shot task may take to end.
	watchLimit = 5 * time.Minute
	taskLimit  = 30 * time.Minute
	watchEvery = time.Second
)

// stateOf tells how a service is before an Update: failing as soon as one of
// its containers is.
func (m *Manager) stateOf(ctx context.Context, own []docker.Container, task bool) (string, error) {
	state := WasStopped
	for _, c := range own {
		d, err := m.Docker.Inspect(ctx, c.ID)
		if cerrdefs.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		switch s := stateBefore(d, task, m.Clock.Now()); s {
		case WasFailing:
			return s, nil
		case WasStopped:
		default:
			state = s
		}
	}
	return state, nil
}

func stateBefore(d *docker.Detail, task bool, now time.Time) string {
	switch d.State {
	case "restarting":
		return WasFailing
	case "running", "paused": // one that is paused was not stopped
		if d.Health == "unhealthy" || d.Health != "healthy" && justRestarted(d, now) {
			return WasFailing
		}
		return WasRunning
	case "exited", "dead":
		// Docker does not tell a service that ended from one stopped by hand;
		// only a task is meant to end.
		if task && d.ExitCode == 0 {
			return WasDone
		}
		if task {
			return WasFailing
		}
	}
	return WasStopped
}

// justRestarted: a container that restarts again and again is seen running in
// between.
func justRestarted(d *docker.Detail, now time.Time) bool {
	started, err := time.Parse(time.RFC3339Nano, d.StartedAt)
	return err == nil && d.RestartCount > 0 && now.Sub(started) < steadyFor
}

// worked tells whether a service worked before the Update. One that did not
// never makes it fail.
func worked(s store.UpdateService) bool { return s.State != WasFailing && s.State != WasStopped }

// blame sorts what went wrong with services taken together: a failure, unless
// none of them worked before.
func blame(services []store.UpdateService, reason string) (still []store.UpdateFailure, failed *store.UpdateFailure) {
	if slices.ContainsFunc(services, worked) {
		return nil, failure(names(services), reason)
	}
	for _, s := range services {
		still = append(still, store.UpdateFailure{Service: s.Name, Reason: reason})
	}
	return still, nil
}

// watched is a new container, until it is judged.
type watched struct {
	service store.UpdateService
	id      string
	// checked: it has a healthcheck, which decides, within healthLimit.
	checked     bool
	healthLimit time.Duration
	// since is when it was first seen running, started at startedAt.
	since     time.Time
	startedAt string
}

// watch follows the containers of services, as they are recorded, until each has
// started properly or one that worked before has not (failed). Those that did
// not work before, and still do not, are in still. Docker not answering for a
// moment is no failure.
func (m *Manager) watch(ctx context.Context, stack string, services []store.UpdateService) (still []store.UpdateFailure, failed *store.UpdateFailure) {
	began := m.Clock.Now()
	var pending []*watched
	listed := false
	for {
		elapsed := m.Clock.Now().Sub(began)
		var problems []problem
		if !listed {
			containers, err := m.Docker.List(ctx)
			if err == nil {
				listed = true
				pending, problems = toWatch(containers, stack, services)
			} else if elapsed >= watchLimit {
				return blame(services, noAnswer(err))
			}
		}
		pending = slices.DeleteFunc(pending, func(w *watched) bool {
			done, reason := m.look(ctx, w, elapsed)
			if reason != "" {
				problems = append(problems, problem{w.service, reason})
			}
			return done
		})
		for _, p := range problems {
			f := store.UpdateFailure{Service: p.service.Name, Reason: p.reason}
			if worked(p.service) {
				return still, &f
			}
			if !slices.ContainsFunc(still, func(s store.UpdateFailure) bool { return s.Service == f.Service }) {
				still = append(still, f)
			}
			// One of its containers is enough to know.
			pending = slices.DeleteFunc(pending, func(w *watched) bool { return w.service.Name == f.Service })
		}
		if listed && len(pending) == 0 {
			return still, nil
		}
		if err := m.Clock.Sleep(ctx, watchEvery); err != nil {
			return still, failure(names(services), err.Error())
		}
	}
}

// problem is why a service has not started properly.
type problem struct {
	service store.UpdateService
	reason  string
}

// toWatch returns every container of services.
func toWatch(containers []docker.Container, stack string, services []store.UpdateService) (out []*watched, missing []problem) {
	for _, s := range services {
		own := containersOf(containers, stack, s.Name)
		if len(own) == 0 {
			missing = append(missing, problem{s, "it has no container"})
		}
		for _, c := range own {
			out = append(out, &watched{service: s, id: c.ID})
		}
	}
	return out, missing
}

func noAnswer(err error) string { return "Docker does not answer: " + err.Error() }

// look judges a container as it is now, elapsed after the watch began.
func (m *Manager) look(ctx context.Context, w *watched, elapsed time.Duration) (done bool, problem string) {
	d, err := m.Docker.Inspect(ctx, w.id)
	switch {
	case cerrdefs.IsNotFound(err):
		return false, "its container is gone"
	case err != nil:
		// A short time allowed does not end while Docker says nothing.
		if limit, _ := w.limit(); elapsed >= max(limit, watchLimit) {
			return false, noAnswer(err)
		}
		return false, ""
	}
	done, problem = w.judge(d, m.Clock.Now())
	if limit, late := w.limit(); !done && problem == "" && elapsed >= limit {
		problem = fmt.Sprintf("%s after %s", late, spoken(limit))
	}
	return done, problem
}

// judge says whether a container has started properly, or why it has not;
// neither while it is too early to tell.
func (w *watched) judge(d *docker.Detail, now time.Time) (done bool, problem string) {
	if d.Healthcheck != nil || d.Health != "" && d.Health != "none" {
		w.checked, w.healthLimit = true, healthLimit(d.Healthcheck)
	}
	switch d.State {
	case "running":
	case "restarting":
		if w.service.Task {
			return d.ExitCode == 0, "" // its restart policy tries again
		}
		if w.checked {
			return false, ""
		}
		return false, "it restarted"
	case "created":
		return false, ""
	case "exited", "dead":
		switch {
		case !w.service.Task:
			return false, fmt.Sprintf("it stopped with exit code %d", d.ExitCode)
		case d.ExitCode != 0:
			return false, fmt.Sprintf("it ended with exit code %d", d.ExitCode)
		}
		return true, ""
	default:
		return false, "its container is " + d.State
	}
	if w.service.Task {
		return false, ""
	}
	if w.checked {
		if d.Health == "unhealthy" {
			return false, "its healthcheck fails"
		}
		return d.Health == "healthy", ""
	}
	if w.startedAt == "" {
		w.since, w.startedAt = now, d.StartedAt
	}
	if d.RestartCount > 0 || d.StartedAt != w.startedAt {
		return false, "it restarted"
	}
	return now.Sub(w.since) >= steadyFor, ""
}

// limit is how long a container may take, and what is said of one that takes
// longer.
func (w *watched) limit() (limit time.Duration, late string) {
	switch {
	case w.service.Task:
		return taskLimit, "it had not ended"
	case w.checked:
		return w.healthLimit, "it was not healthy"
	}
	return watchLimit, "it had not started"
}

// healthLimit is the time a healthcheck needs to conclude, watchLimit at most.
// Docker's defaults replace what it does not say.
func healthLimit(h *docker.Healthcheck) time.Duration {
	c := docker.Healthcheck{}
	if h != nil {
		c = *h
	}
	if c.Interval <= 0 {
		c.Interval = 30 * time.Second
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	if c.Retries <= 0 {
		c.Retries = 3
	}
	// Whoever wrote the image chose the values: their sum may not fit a Duration.
	total := float64(c.StartPeriod) + float64(c.Retries)*(float64(c.Interval)+float64(c.Timeout))
	if total >= float64(watchLimit) {
		return watchLimit
	}
	return time.Duration(total)
}

// spoken writes a time allowed for a person.
func spoken(d time.Duration) string {
	if d >= 2*time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return fmt.Sprintf("%.0f seconds", d.Seconds())
}
