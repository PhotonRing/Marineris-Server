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

// operation is an Update being made: its record, and the stack as its file
// describes it, which does not change meanwhile.
type operation struct {
	*store.Update
	def stacks.Definition
	// images are the services of the file, each after those it needs.
	images []stacks.ServiceImage
}

func (m *Manager) operation(ctx context.Context, def stacks.Definition, u *store.Update) *operation {
	return &operation{Update: u, def: def, images: inOrder(m.Stacks.Images(ctx, def.Name, def.Compose, def.Env))}
}

// inOrder puts each service after those it needs.
func inOrder(images []stacks.ServiceImage) []stacks.ServiceImage {
	var out []stacks.ServiceImage
	seen := map[string]bool{}
	var add func(name string)
	add = func(name string) {
		n := slices.IndexFunc(images, func(i stacks.ServiceImage) bool { return i.Service == name })
		if n < 0 || seen[name] {
			return
		}
		seen[name] = true
		for _, needed := range images[n].Needs {
			add(needed)
		}
		out = append(out, images[n])
	}
	for _, i := range images {
		add(i.Service)
	}
	return out
}

// before describes services as they are now, all those that have a container
// when none is named.
func (m *Manager) before(ctx context.Context, op *operation, containers []docker.Container, names []string) (out []store.UpdateService, err error) {
	for _, i := range op.images {
		own := containersOf(containers, op.Stack, i.Service)
		if len(names) == 0 && len(own) > 0 || slices.Contains(names, i.Service) {
			s, err := m.describe(ctx, i, own)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNotDeployed, op.Stack)
	}
	return out, nil
}

// describe records a service as it is now, with its containers.
func (m *Manager) describe(ctx context.Context, i stacks.ServiceImage, own []docker.Container) (s store.UpdateService, err error) {
	if len(own) == 0 {
		return s, fmt.Errorf("%w: %s", ErrNotDeployed, i.Service)
	}
	s = store.UpdateService{Name: i.Service, Image: i.Image, Task: i.Task, Ran: own[0].ImageID}
	for _, c := range own {
		if c.Routable {
			s.Apps = append(s.Apps, c.Name)
		}
	}
	if s.State, err = m.stateOf(ctx, own, s.Task); err != nil {
		return s, err
	}
	s.Tagged, err = m.imageID(ctx, s.Image)
	return s, err
}

// imageID is the ID of the image a name points to on this server, "" without one.
func (m *Manager) imageID(ctx context.Context, name string) (string, error) {
	id, err := m.Docker.ImageID(ctx, name)
	if errors.Is(err, docker.ErrNoImage) {
		return "", nil
	}
	return id, err
}

// describeAgain describes the services of an operation as they are by now.
func (m *Manager) describeAgain(ctx context.Context, op *operation) *store.UpdateFailure {
	containers, err := m.Docker.List(ctx)
	if err != nil {
		return failure(names(op.Services), noAnswer(err))
	}
	services, err := m.before(ctx, op, containers, names(op.Services))
	if err != nil {
		return failure(names(op.Services), err.Error())
	}
	op.Services = services
	return nil
}

func containersOf(all []docker.Container, stack, service string) []docker.Container {
	return slices.DeleteFunc(slices.Clone(all), func(c docker.Container) bool { return c.Stack != stack || c.Service != service })
}

// addFollowers adds to an operation the services that share a namespace of those
// it gives a new image, directly or not: they would be cut off.
func (m *Manager) addFollowers(ctx context.Context, op *operation, containers []docker.Container) error {
	var replaced []string
	for _, s := range op.Services {
		if s.New != "" {
			replaced = append(replaced, s.Name)
		}
	}
	replaced = op.withFollowers(replaced)
	var services []store.UpdateService
	for _, i := range op.images {
		n := slices.IndexFunc(op.Services, func(s store.UpdateService) bool { return s.Name == i.Service })
		if n >= 0 {
			s := op.Services[n]
			s.Follows = s.New == "" && slices.Contains(replaced, s.Name)
			services = append(services, s)
			continue
		}
		own := containersOf(containers, op.Stack, i.Service)
		if len(own) == 0 || !slices.Contains(replaced, i.Service) {
			continue
		}
		s, err := m.describe(ctx, i, own)
		if err != nil {
			return err
		}
		s.Follows = true
		services = append(services, s)
	}
	op.Services = services
	return nil
}

// withFollowers adds to services those that share a namespace of one of them,
// directly or not.
func (op *operation) withFollowers(services []string) []string {
	out := slices.Clone(services)
	for grown := true; grown; {
		grown = false
		for _, i := range op.images {
			if !slices.Contains(out, i.Service) && slices.ContainsFunc(i.Shares, func(name string) bool { return slices.Contains(out, name) }) {
				out, grown = append(out, i.Service), true
			}
		}
	}
	return out
}

// waves groups the services chosen: each wave needs only services of those
// before it, or left alone.
func (op *operation) waves(chosen func(store.UpdateService) bool) [][]*store.UpdateService {
	var out [][]*store.UpdateService
	depth := map[string]int{} // how many waves come before what needs the service
	for _, i := range op.images {
		for _, needed := range i.Needs {
			depth[i.Service] = max(depth[i.Service], depth[needed])
		}
		n := slices.IndexFunc(op.Services, func(s store.UpdateService) bool { return s.Name == i.Service })
		if n < 0 || !chosen(op.Services[n]) {
			continue
		}
		if wave := depth[i.Service]; wave == len(out) {
			out = append(out, nil)
		}
		out[depth[i.Service]] = append(out[depth[i.Service]], &op.Services[n])
		depth[i.Service]++
	}
	return out
}
