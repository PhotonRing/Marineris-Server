package updates

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// Followers are the services of a stack that share a namespace of another, as
// they were before a deployment that is not an Update. Compose leaves them cut
// off when it recreates that other one alone.
type Followers struct {
	m          *Manager
	op         *operation
	containers []docker.Container
	// renamed are those whose file names another image than their container's.
	renamed map[string]bool
}

// Followers describes the followers of a stack before services of it are
// recreated: one that shares the processes of another ends with it, and would
// look stopped afterwards.
func (m *Manager) Followers(ctx context.Context, def stacks.Definition) (*Followers, error) {
	f := &Followers{m: m, op: m.operation(ctx, def, &store.Update{Stack: def.Name}), renamed: map[string]bool{}}
	if !slices.ContainsFunc(f.op.images, func(i stacks.ServiceImage) bool { return len(i.Shares) > 0 }) {
		return f, nil
	}
	var err error
	if f.containers, err = m.Docker.List(ctx); err != nil {
		return nil, err
	}
	for _, i := range f.op.images {
		own := containersOf(f.containers, def.Name, i.Service)
		if len(i.Shares) == 0 || len(own) == 0 {
			continue
		}
		s, err := m.describe(ctx, i, own)
		if err != nil {
			return nil, err
		}
		d, err := m.Docker.Inspect(ctx, own[0].ID)
		if err != nil {
			return nil, err
		}
		f.renamed[s.Name] = d.Image != s.Image
		f.op.Services = append(f.op.Services, s)
	}
	return f, nil
}

// Recreate gives new containers to the followers of the services replaced since,
// and returns those that have one: with the image they ran, unless the file names
// another by now, and not started if they were stopped. One that fails does not
// stop the others; the error names it. partly: the deployment failed on the way; a
// service that it left without a container has none to follow, and its followers stay.
func (f *Followers) Recreate(ctx context.Context, partly bool) (recreated []string, err error) {
	if f == nil || len(f.op.Services) == 0 {
		return nil, nil
	}
	now, err := f.m.Docker.List(ctx)
	if err != nil {
		return nil, err
	}
	var replaced []string
	for _, i := range f.op.images {
		if partly && len(containersOf(now, f.op.Stack, i.Service)) == 0 {
			continue
		}
		if slices.ContainsFunc(containersOf(f.containers, f.op.Stack, i.Service), func(c docker.Container) bool {
			return !slices.ContainsFunc(now, func(o docker.Container) bool { return o.ID == c.ID })
		}) {
			replaced = append(replaced, i.Service)
		}
	}
	left := stacks.LeftBehind(f.op.images, replaced)
	var errs []error
	for n := range f.op.Services {
		s := &f.op.Services[n]
		if !slices.Contains(left, s.Name) {
			continue
		}
		own := containersOf(now, f.op.Stack, s.Name)
		if len(own) > 0 && slices.Contains(replaced, s.Name) { // what the deployment gave it
			s.Ran, f.renamed[s.Name] = own[0].ImageID, false
		}
		if s.State == WasStopped && slices.ContainsFunc(own, func(c docker.Container) bool { return c.State == "running" }) {
			s.State = WasRunning // the deployment started it
		}
		if err := f.recreate(ctx, s); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
			continue
		}
		recreated = append(recreated, s.Name)
	}
	return recreated, errors.Join(errs...)
}

func (f *Followers) recreate(ctx context.Context, s *store.UpdateService) error {
	image := s.Ran
	if f.renamed[s.Name] {
		var err error
		if image, err = f.m.imageID(ctx, s.Image); err != nil {
			return err
		}
		if image == "" {
			if err := f.m.Stacks.DownloadImages(ctx, f.op.def, []string{s.Name}); err != nil {
				return err
			}
			if image, err = f.m.Docker.ImageID(ctx, s.Image); err != nil {
				return err
			}
		}
	}
	err := f.m.replace(ctx, f.op.def, s, image)
	f.m.Attach(ctx, f.op.Stack, s.Apps)
	return err
}
