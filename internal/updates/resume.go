package updates

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	// askDockerEvery is how often Docker is asked again when it does not answer
	// at start, and askDockerLimit how long it has to answer.
	askDockerEvery = 5 * time.Second
	askDockerLimit = 30 * time.Second
)

// cutShort is why an Update that Marineris left halfway is returned.
const cutShort = "Marineris was restarted before the update was over"

// Resume takes up the Updates that a restart of Marineris cut short, in the
// order they were asked for. Call it before any Start: they come first. Their
// stacks refuse other changes all along, since they are recorded as running.
func (m *Manager) Resume(ctx context.Context) error {
	cut, err := m.Store.UnfinishedUpdates(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range cut {
		m.queue(func(ctx context.Context) {
			if !m.dockerAnswers(ctx) {
				return // Marineris stops: it stays recorded
			}
			m.Log.Info("resuming an update cut short", "stack", u.Stack, "step", u.Step)
			def, err := m.Definition(ctx, u.Stack)
			op := &operation{Update: u}
			if err == nil {
				op = m.operation(ctx, def, u)
				if len(op.images) == 0 {
					err = errors.New("compose.yaml cannot be read")
				}
			}
			m.run(ctx, op, func(ctx context.Context, op *operation) string { return m.resume(ctx, op, err) })
		})
	}
	return nil
}

// dockerAnswers waits until Docker does; false when Marineris stops before.
func (m *Manager) dockerAnswers(ctx context.Context) bool {
	for said := false; ; said = true {
		limited, cancel := context.WithTimeout(ctx, askDockerLimit)
		_, err := m.Docker.List(limited)
		cancel()
		if err == nil {
			return true
		}
		if !said && ctx.Err() == nil {
			m.Log.Warn("an update cut short waits for Docker to answer", "err", err)
		}
		if m.Clock.Sleep(ctx, askDockerEvery) != nil {
			return false
		}
	}
}

// resume finishes an operation from its record: one whose services all have
// their new containers is watched from now on, any other is returned, and a
// return goes to its end. unread is why its stack cannot be read, if so.
func (m *Manager) resume(ctx context.Context, op *operation, unread error) (outcome string) {
	switch {
	case op.Step == StepWaiting && unread == nil:
		return m.update(ctx, op) // nothing was done yet
	case op.Step == StepWaiting && op.Return:
		op.ReturnFailure = failure(nil, unread.Error())
		return ReturnFailed
	case op.Step == StepWaiting:
		op.Failure = failure(nil, unread.Error())
		return DownloadFailed
	case op.Step == StepDownloading: // nothing was replaced yet
		op.Failure = failure(nil, cutShort)
		op.ReturnFailure = m.putTagsBack(ctx, op.Update)
		return DownloadFailed
	case unread != nil:
		if op.Step != StepReturning {
			op.Failure = failure(nil, cutShort)
		}
		op.ReturnFailure = failure(nil, unread.Error())
		return ReturnFailed
	}
	containers, err := m.Docker.List(ctx)
	if err != nil {
		// Without them, what is recorded is not known to be there: all is redone.
		m.Log.Warn("the containers of an update cut short could not be listed", "stack", op.Stack, "err", err)
	}
	op.checkMade(containers)
	m.putFollowedTagsBack(ctx, op)
	if op.Step == StepReturning {
		return m.update(ctx, op)
	}
	if op.allMade() {
		op.StillFailing = nil // judged again
		m.step(ctx, op.Update, StepWatching)
		var started []store.UpdateService
		for _, s := range op.Services {
			if s.Made && s.State != WasStopped {
				started = append(started, s)
			}
		}
		if op.StillFailing, op.Failure = m.watch(ctx, op.Stack, started); op.Failure == nil {
			return Updated
		}
		return m.giveUp(ctx, op)
	}
	op.Failure = failure(nil, cutShort)
	op.leaveUntouchedTasks(containers)
	return m.giveUp(ctx, op)
}

// checkMade forgets that containers were made when they are no longer there,
// with those that share their namespaces.
func (op *operation) checkMade(containers []docker.Container) {
	var gone []string
	for _, s := range op.Services {
		image := s.Ran
		if s.New != "" && op.Step != StepReturning {
			image = s.New
		}
		// One that did not work before may have been left without them.
		if s.Made && worked(s) && !allRun(containersOf(containers, op.Stack, s.Name), image) {
			gone = append(gone, s.Name)
		}
	}
	gone = op.withFollowers(gone)
	for i := range op.Services {
		if s := &op.Services[i]; slices.Contains(gone, s.Name) {
			s.Made = false
		}
	}
}

func allRun(own []docker.Container, image string) bool {
	return len(own) > 0 && !slices.ContainsFunc(own, func(c docker.Container) bool { return c.ImageID != image })
}

// allMade tells whether every service to replace has its new containers.
func (op *operation) allMade() bool {
	return !slices.ContainsFunc(op.Services, func(s store.UpdateService) bool { return (s.New != "" || s.Follows) && !s.Made })
}

// leaveUntouchedTasks spares the tasks that had ended well and whose replacement
// was cut short before it began: a return would run them again for nothing.
func (op *operation) leaveUntouchedTasks(containers []docker.Container) {
	for i := range op.Services {
		if s := &op.Services[i]; s.State == WasDone && s.New != "" && !s.Made && allRun(containersOf(containers, op.Stack, s.Name), s.Ran) {
			s.Replaced = false
		}
	}
}

// putFollowedTagsBack undoes what the replacement of a follower does to the name
// of its image for a moment, when Marineris was killed right then.
func (m *Manager) putFollowedTagsBack(ctx context.Context, op *operation) {
	for _, s := range op.Services {
		updated := slices.ContainsFunc(op.Services, func(o store.UpdateService) bool { return o.New != "" && o.Image == s.Image })
		if !s.Follows || !s.Replaced || updated || s.Tagged == "" || s.Tagged == s.Ran || strings.Contains(s.Image, "@") {
			continue
		}
		points, err := m.imageID(ctx, s.Image)
		if err == nil && points == s.Ran {
			err = m.Docker.TagImage(ctx, s.Tagged, s.Image)
		}
		if err != nil {
			m.Log.Error("pointing the name of an image back failed", "stack", op.Stack, "service", s.Name, "image", s.Image, "err", err)
		}
	}
}
