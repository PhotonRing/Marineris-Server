package updates

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updatecheck"
)

// tagLimit ends the request that puts a name back.
const tagLimit = 30 * time.Second

// download asks the registries which images have changed, downloads these and,
// unless the Update is automatic, those a registry says nothing of, then marks the services to replace: those
// whose containers do not all run the image their name now points to.
func (m *Manager) download(ctx context.Context, op *operation) *store.UpdateFailure {
	limited, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	all := names(op.Services)
	st, err := m.Store.GetStack(limited, op.Stack)
	if err != nil {
		return failure(all, err.Error())
	}
	states, err := m.Checks.AskAbout(limited, st, all)
	if err != nil {
		return failure(all, err.Error())
	}
	var wanted []*store.UpdateService
	var images []string
	for i := range op.Services {
		s := &op.Services[i]
		wants := !states[s.Name].Settled()
		if op.Automatic {
			wants = states[s.Name].Installable()
		}
		if wants {
			wanted, images = append(wanted, s), append(images, s.Image)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	if failed := m.downloadImages(limited, op, wanted, images); failed != nil {
		return failed
	}
	containers, err := m.Docker.List(limited)
	if err != nil {
		return failure(names(op.Services), noAnswer(err))
	}
	for _, s := range wanted {
		id, err := m.Docker.ImageID(limited, s.Image)
		if err != nil {
			return failure([]string{s.Name}, err.Error())
		}
		if left, err := m.wasLeft(limited, op, s, id); err != nil {
			return failure([]string{s.Name}, err.Error())
		} else if left {
			// Docker may ask a mirror, which is late.
			if s.Tagged != "" {
				if err := m.Docker.TagImage(limited, s.Tagged, s.Image); err != nil {
					return failure([]string{s.Name}, err.Error())
				}
			}
			continue
		}
		for _, c := range containersOf(containers, op.Stack, s.Name) {
			if c.ImageID != id {
				s.New = id
			}
		}
	}
	if err := m.addFollowers(limited, op, containers); err != nil {
		return failure(all, err.Error())
	}
	return nil
}

// wasLeft tells whether an Automatic update would give a service the image it
// last left.
func (m *Manager) wasLeft(ctx context.Context, op *operation, s *store.UpdateService, id string) (bool, error) {
	if !op.Automatic {
		return false, nil
	}
	images, err := m.Store.ServiceImages(ctx, op.Stack)
	if err != nil {
		return false, err
	}
	left := images[s.Name].Left
	if left == nil || left.Name != s.Image {
		return false, nil
	}
	d, err := m.Docker.ImageDigests(ctx, id)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(updatecheck.Digests(id, d), func(digest string) bool { return slices.Contains(left.Digests, digest) }), nil
}

// downloadImages downloads the images of services one after the other, each
// once: a failure then says whose it is.
func (m *Manager) downloadImages(ctx context.Context, op *operation, services []*store.UpdateService, images []string) *store.UpdateFailure {
	defer m.Checks.Downloads(ctx, images)(ctx)
	for n, s := range services {
		if slices.Contains(images[:n], s.Image) {
			continue
		}
		if err := m.Stacks.DownloadImages(ctx, op.def, []string{s.Name}); err != nil {
			return failure([]string{s.Name}, err.Error())
		}
	}
	return nil
}

// putTagsBack undoes a download: each name points again to the image it pointed
// to before. One that cannot does not keep the others from it.
func (m *Manager) putTagsBack(ctx context.Context, op *operation) (failed *store.UpdateFailure) {
	for _, s := range op.Services {
		if s.Tagged == "" {
			continue // there is nothing to point it to
		}
		if id, err := m.Docker.ImageID(ctx, s.Image); err == nil && id == s.Tagged {
			continue
		}
		if err := m.tagAgain(ctx, op, s.Tagged, s.Image); err != nil && failed == nil {
			failed = failure([]string{s.Name}, err.Error())
		}
	}
	return failed
}

// replaceAll gives new containers to the services that have a new image and to
// their followers, until one of them does not start properly.
func (m *Manager) replaceAll(ctx context.Context, op *operation) *store.UpdateFailure {
	waves := op.waves(func(s store.UpdateService) bool { return s.New != "" || s.Follows })
	for _, wave := range waves {
		m.step(ctx, op.Update, StepStarting)
		if failed := m.replaceAndWatch(ctx, op, wave, false); failed != nil {
			return failed
		}
	}
	return nil
}

// bringBack returns the services to the images they ran before. Their names
// point to them again, so that a later recreation does not start what failed.
// Those whose containers were not replaced yet keep them, unless they share a
// namespace of one that was. When one cannot be returned or does not start
// properly, the others are returned all the same: it says why the first one does
// not. One whose image is gone keeps the newer one, which its name still leads
// to. A return by hand is this from its start: nothing was replaced before it.
func (m *Manager) bringBack(ctx context.Context, op *operation) (failed *store.UpdateFailure) {
	op.StillFailing, op.keeps = nil, nil
	op.def.Returning = true
	var replaced []string
	for _, s := range op.Services {
		if s.New != "" {
			if err := m.tagAgain(ctx, op, s.Ran, s.Image); err != nil {
				if failed == nil {
					failed = failure([]string{s.Name}, err.Error())
				}
				if s.Replaced {
					op.keeps = append(op.keeps, s.Name)
				}
				continue
			}
		}
		if s.Replaced || op.Return && s.New != "" {
			replaced = append(replaced, s.Name)
		}
	}
	replaced = op.withFollowers(replaced)
	for _, wave := range op.waves(func(s store.UpdateService) bool { return slices.Contains(replaced, s.Name) }) {
		if f := m.replaceAndWatch(ctx, op, wave, true); failed == nil {
			failed = f
		}
		if ctx.Err() != nil {
			return failed
		}
	}
	return failed
}

// replaceAndWatch gives services that do not need each other new containers, with
// their new images or those they ran, and says why one of them does not start
// properly. Those that were stopped stay so. A service that did not work before
// is no failure: it goes to op.StillFailing.
func (m *Manager) replaceAndWatch(ctx context.Context, op *operation, services []*store.UpdateService, returning bool) (failed *store.UpdateFailure) {
	var started []store.UpdateService
	for _, s := range services {
		if s.Made { // before Marineris restarted
			if s.State != WasStopped {
				started = append(started, *s)
			}
			continue
		}
		s.Replaced = true
		m.step(ctx, op.Update, op.Step) // before it is done: what is cut short is known
		image := s.Ran
		if s.New != "" && (!returning || slices.Contains(op.keeps, s.Name)) {
			image = s.New
		}
		replace := func(ctx context.Context) error { return m.replace(ctx, op.def, s, image) }
		var err error
		if returning {
			err = m.insist(ctx, op, replace)
		} else {
			err = replace(ctx)
		}
		m.Attach(ctx, op.Stack, s.Apps)
		if err != nil {
			still, f := blame([]store.UpdateService{*s}, err.Error())
			op.StillFailing = append(op.StillFailing, still...)
			if f != nil && !returning {
				return f
			}
			// The Update goes on without it; a return would try again.
			s.Made = f == nil && !returning
			if failed == nil {
				failed = f
			}
			continue
		}
		s.Made = true
		m.step(ctx, op.Update, op.Step)
		if s.State != WasStopped {
			started = append(started, *s)
		}
	}
	if len(started) == 0 {
		return failed
	}
	if !returning { // a return is one step, its watch included
		m.step(ctx, op.Update, StepWatching)
	}
	still, f := m.watch(ctx, op.Stack, started)
	op.StillFailing = append(op.StillFailing, still...)
	if failed == nil {
		failed = f
	}
	return failed
}

// replace gives a service new containers that run an image, by its ID. Compose
// only knows the name of the image: when it points elsewhere, because another
// stack or service moved it, it points there again afterwards.
func (m *Manager) replace(ctx context.Context, def stacks.Definition, s *store.UpdateService, image string) error {
	// One at a time: the name leads elsewhere meanwhile.
	m.replacing.Lock()
	defer m.replacing.Unlock()
	points, err := m.imageID(ctx, s.Image)
	if err != nil {
		return err
	}
	// A name with a digest leads to one image only.
	if points != image && !strings.Contains(s.Image, "@") {
		if err := m.Docker.TagImage(ctx, image, s.Image); err != nil {
			return err
		}
		if points != "" {
			defer func() {
				// Also when Marineris stops.
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tagLimit)
				defer cancel()
				if err := m.Docker.TagImage(ctx, points, s.Image); err != nil {
					m.Log.Error("pointing the name of an image back failed", "stack", def.Name, "service", s.Name, "image", s.Image, "err", err)
				}
			}()
		}
	}
	with := m.Stacks.ReplaceContainers
	if s.State == WasStopped {
		with = m.Stacks.ReplaceStoppedContainers
	}
	limited, cancel := context.WithTimeout(ctx, replaceLimit)
	defer cancel()
	return with(limited, def, []string{s.Name})
}
