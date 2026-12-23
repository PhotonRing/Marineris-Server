package updates

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// cleanLimit ends a cleaning: the next Update waits for it.
const cleanLimit = 5 * time.Minute

// Clean deletes, in the background, images that were Previous images until now.
// It takes its turn among the Updates, so that none is changing what it checks.
func (m *Manager) Clean(images []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(images) == 0 || m.life.Err() != nil {
		return
	}
	m.queue(func(ctx context.Context) { m.clean(ctx, images) })
}

// replacedBy are the images that nothing needs once an operation has succeeded,
// or returned: the former Previous image of each service that was updated, and
// the image that each one left. After a return that failed they stay: none is
// known to work. But a service that could not return has another Previous image
// from then on: nobody can return to the former one.
func replacedBy(u *store.Update, before, after map[string]store.ServiceImages) (out []string) {
	for _, s := range u.Services {
		if s.New == "" {
			continue
		}
		switch p := before[s.Name].Previous; {
		case u.Outcome == Updated && p != nil:
			out = append(out, p.ID)
		case u.Outcome == Returned:
			out = append(out, s.New)
		case u.Outcome == ReturnFailed && p != nil:
			if now := after[s.Name].Previous; now != nil && now.ID != p.ID {
				out = append(out, p.ID)
			}
		}
	}
	return out
}

// clean deletes the images, given by ID, that nothing has by now. The caller only
// gives images that Marineris replaced, and has the turn of the server. One that
// is still needed is not Marineris's to delete: when it is another service's, it
// comes back here with that one. Nothing here is a failure of the operation.
func (m *Manager) clean(ctx context.Context, images []string) {
	if len(images) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, cleanLimit)
	defer cancel()
	slices.Sort(images)
	for _, id := range slices.Compact(images) {
		switch why, err := m.neededBy(ctx, id); {
		case errors.Is(err, docker.ErrNoImage):
			continue
		case err != nil:
			m.Log.Warn("a replaced image was kept: whether it is still needed is unknown", "image", id, "err", err)
			continue
		case why != "":
			m.Log.Info("a replaced image was kept", "image", id, "reason", why)
			continue
		}
		if err := m.Docker.DeleteImage(ctx, id); err != nil && !errors.Is(err, docker.ErrNoImage) {
			m.Log.Warn("deleting a replaced image failed", "image", id, "err", err)
			continue
		}
		m.Log.Info("deleted a replaced image", "image", id)
	}
}

// neededBy is what still has an image, "" when nothing does. Docker deletes an
// image with its last name without a word: the names are read last.
func (m *Manager) neededBy(ctx context.Context, id string) (string, error) {
	needed, err := m.Store.NeededImages(ctx)
	if err != nil {
		return "", err
	}
	if needed[id] {
		return "a service may return to it", nil
	}
	used, err := m.Docker.ImagesInUse(ctx)
	if err != nil {
		return "", err
	}
	if used[id] {
		return "a container has it", nil
	}
	names, err := m.Docker.ImageNames(ctx, id)
	if err != nil {
		return "", err
	}
	if len(names) > 0 {
		return "it has a name: " + names[0], nil
	}
	return "", nil
}
