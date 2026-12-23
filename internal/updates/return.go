package updates

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// ReturnRequest is a return by hand to make.
type ReturnRequest struct {
	Stack, Service string
	// Actor is who asks for it.
	Actor string
}

// Return begins the return of a service to its Previous image, as Start begins
// an Update: the same refusals, the same turn of the server, the same record,
// with ErrNoPreviousImage and ErrPreviousImageGone besides. When that image does
// not start properly, nothing else is tried.
func (m *Manager) Return(ctx context.Context, r ReturnRequest) (*store.Update, error) {
	if err := m.life.Err(); err != nil {
		return nil, err
	}
	def, containers, err := m.ready(ctx, r.Stack, []string{r.Service})
	if err != nil {
		return nil, err
	}
	op := m.operation(ctx, def, &store.Update{Stack: r.Stack, Actor: r.Actor, Return: true})
	if err := m.describeReturn(ctx, op, containers, r.Service); err != nil {
		return nil, err
	}
	return m.enqueue(ctx, op)
}

// describeReturn records the return of a service, and its followers, as an
// Update to bring back (store.Update.Return).
func (m *Manager) describeReturn(ctx context.Context, op *operation, containers []docker.Container, service string) error {
	services, err := m.before(ctx, op, containers, []string{service})
	if err != nil {
		return err
	}
	images, err := m.Store.PreviousImages(ctx, op.Stack)
	if err != nil {
		return err
	}
	p, ok := previousOf(images[service], services[0].Image, containersOf(containers, op.Stack, service))
	if !ok {
		return ErrNoPreviousImage
	}
	if id, err := m.imageID(ctx, p.ID); err != nil {
		return err
	} else if id == "" {
		return ErrPreviousImageGone
	}
	services[0].Ran, services[0].New = p.ID, p.leaves
	op.Services = services
	return m.addFollowers(ctx, op, containers)
}

type previous struct {
	store.PreviousImage
	leaves string // the ID of the image its containers run
}

// previousOf tells whether a service can return to its Previous image: it has
// one, for the image its file names, and does not run it. It may run it because
// another stack that returned moved their name, and someone recreated it.
func previousOf(p store.PreviousImage, name string, own []docker.Container) (previous, bool) {
	n := slices.IndexFunc(own, func(c docker.Container) bool { return c.ImageID != p.ID })
	if p.ID == "" || p.Name != name || n < 0 {
		return previous{}, false
	}
	return previous{p, own[n].ImageID}, true
}

// PreviousImage is the image a service can return to.
type PreviousImage struct {
	// ReplacedAt is when the Update that replaced it ended.
	ReplacedAt time.Time `json:"replaced_at"`
	// Gone: the server no longer has it.
	Gone bool `json:"gone"`
}

// PreviousImages returns the images the services of a stack can return to, by
// service. Docker not answering is not taken for an image that is gone.
func (m *Manager) PreviousImages(ctx context.Context, stack string, containers []docker.Container) (map[string]PreviousImage, error) {
	images, err := m.Store.PreviousImages(ctx, stack)
	if err != nil || len(images) == 0 {
		return nil, err
	}
	out := map[string]PreviousImage{}
	for service, i := range images {
		// The name is that of the last deployment: ForgetImages sees to it.
		p, ok := previousOf(i, i.Name, containersOf(containers, stack, service))
		if !ok {
			continue
		}
		_, err := m.Docker.ImageID(ctx, p.ID)
		out[service] = PreviousImage{ReplacedAt: p.At, Gone: errors.Is(err, docker.ErrNoImage)}
	}
	return out, nil
}

// returnByHand makes the return of a service that was asked for. Cut short, it is
// made again from its record: bringBack repeats what was done.
func (m *Manager) returnByHand(ctx context.Context, op *operation) (outcome string) {
	n := slices.IndexFunc(op.Services, func(s store.UpdateService) bool { return s.New != "" })
	service := op.Services[n].Name
	if op.Step == StepWaiting {
		// The operations before this one may have changed what it was based on.
		containers, err := m.Docker.List(ctx)
		if err != nil {
			op.ReturnFailure = failure([]string{service}, noAnswer(err))
			return ReturnFailed
		}
		if err := m.describeReturn(ctx, op, containers, service); err != nil {
			op.ReturnFailure = failure([]string{service}, err.Error())
			return ReturnFailed
		}
		m.step(ctx, op.Update, StepReturning)
	}
	op.ReturnFailure = m.bringBack(ctx, op)
	if op.ReturnFailure == nil {
		// Whoever asks for it wants the service to work: here, that it did not
		// before is no excuse.
		if n := slices.IndexFunc(op.StillFailing, func(f store.UpdateFailure) bool { return f.Service == service }); n >= 0 {
			f := op.StillFailing[n]
			op.ReturnFailure, op.StillFailing = &f, slices.Delete(op.StillFailing, n, n+1)
		}
	}
	if op.ReturnFailure != nil {
		return ReturnFailed
	}
	return Returned
}
