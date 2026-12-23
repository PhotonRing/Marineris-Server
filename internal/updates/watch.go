package updates

import (
	"context"
	"fmt"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	// steadyFor is how long a service without a healthcheck has to stay up.
	steadyFor = 30 * time.Second
	// watchLimit is how long a service may take to start properly.
	watchLimit = 5 * time.Minute
	watchEvery = time.Second
)

// watched is a new container, until it is judged.
type watched struct {
	service, id string
	// checked: it has a healthcheck, which decides.
	checked bool
	// since is when it was first seen running, started at startedAt.
	since     time.Time
	startedAt string
}

// watch follows the containers of services until each has started properly
// (nil), or one has not. Docker not answering for a moment is no failure.
func (m *Manager) watch(ctx context.Context, stack string, services []string) *store.UpdateFailure {
	began := m.Clock.Now()
	var pending []*watched
	listed := false
	var silence error // why Docker's last answer is missing
	for {
		if !listed {
			var containers []docker.Container
			if containers, silence = m.Docker.List(ctx); silence == nil {
				listed = true
				for _, service := range services {
					own := containersOf(containers, stack, service)
					if len(own) == 0 {
						return &store.UpdateFailure{Service: service, Reason: "it has no container"}
					}
					for _, c := range own {
						pending = append(pending, &watched{service: service, id: c.ID})
					}
				}
			}
		}
		var left []*watched
		for _, w := range pending {
			d, err := m.Docker.Inspect(ctx, w.id)
			switch {
			case cerrdefs.IsNotFound(err):
				return &store.UpdateFailure{Service: w.service, Reason: "its container is gone"}
			case err != nil:
				silence = err
				left = append(left, w)
				continue
			}
			silence = nil
			done, problem := w.judge(d, m.Clock.Now())
			if problem != "" {
				return &store.UpdateFailure{Service: w.service, Reason: problem}
			}
			if !done {
				left = append(left, w)
			}
		}
		pending = left
		if listed && len(pending) == 0 {
			return nil
		}
		if m.Clock.Now().Sub(began) >= watchLimit {
			if silence != nil {
				return failure(services, "Docker does not answer: "+silence.Error())
			}
			return &store.UpdateFailure{Service: pending[0].service, Reason: fmt.Sprintf("it was not healthy after %d minutes", int(watchLimit.Minutes()))}
		}
		if err := m.Clock.Sleep(ctx, watchEvery); err != nil {
			return failure(services, err.Error())
		}
	}
}

// judge says whether a container has started properly, or why it has not;
// neither while it is too early to tell.
func (w *watched) judge(d *docker.Detail, now time.Time) (done bool, problem string) {
	w.checked = w.checked || d.Health != "" && d.Health != "none"
	switch d.State {
	case "running":
	case "restarting":
		if w.checked {
			return false, ""
		}
		return false, "it restarted"
	case "created":
		return false, ""
	case "exited", "dead":
		return false, fmt.Sprintf("it stopped with exit code %d", d.ExitCode)
	default:
		return false, "its container is " + d.State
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
