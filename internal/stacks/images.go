package stacks

import (
	"context"
	"fmt"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
)

// Definition is a stack as it is deployed: its file, its .env and what the
// Owner accepted of it.
type Definition struct {
	Name         string
	Compose, Env []byte
	Accepted     []Acceptance
	// Returning: services go back to what they ran a moment ago, from the same
	// file. The policy judged it then, and is not asked again (Replaceable).
	Returning bool
}

// SetImagesLeft gives the source of the names of the images that services of a
// stack left, because an Update failed or someone returned from it.
func (m *Manager) SetImagesLeft(source func(ctx context.Context, stack string) (map[string]bool, error)) {
	m.imagesLeft = source
}

// keepImagesLeft makes the names of the images a stack left lead where they lead
// on this server: a pull_policy would download what was left again. It is by
// name, because services of one image share it. An image the server no longer has
// is downloaded, or nothing could run.
func (m *Manager) keepImagesLeft(ctx context.Context, project *types.Project) error {
	if m.imagesLeft == nil {
		return nil
	}
	left, err := m.imagesLeft(ctx, project.Name)
	if err != nil {
		return err
	}
	for name, s := range project.Services {
		if left[s.Image] && s.PullPolicy != types.PullPolicyNever {
			s.PullPolicy = types.PullPolicyMissing
			project.Services[name] = s
		}
	}
	return nil
}

// DownloadImages downloads the images of services, whatever their pull_policy:
// someone asked for it. The images of their dependencies are not downloaded.
func (m *Manager) DownloadImages(ctx context.Context, d Definition, services []string) error {
	project, err := m.only(ctx, d, services, types.PullPolicyAlways)
	if err != nil {
		return err
	}
	svc, err := m.compose()
	if err != nil {
		return err
	}
	if err := svc.Pull(ctx, project, api.PullOptions{Quiet: true}); err != nil {
		return err
	}
	return ctx.Err() // Compose takes an interrupted download for a finished one
}

// ReplaceContainers gives services new containers, from the images their names
// point to on this server: nothing is downloaded, whatever their pull_policy.
// Their dependencies are neither recreated nor started, and their volumes are
// kept, those without a name included.
func (m *Manager) ReplaceContainers(ctx context.Context, d Definition, services []string) error {
	return m.replace(ctx, d, services, m.up)
}

// ReplaceStoppedContainers is ReplaceContainers for services that are stopped:
// the new containers are not started.
func (m *Manager) ReplaceStoppedContainers(ctx context.Context, d Definition, services []string) error {
	return m.replace(ctx, d, services, m.createOnly)
}

func (m *Manager) replace(ctx context.Context, d Definition, services []string,
	with func(context.Context, api.Compose, *types.Project, api.CreateOptions) error) error {
	project, err := m.only(ctx, d, services, types.PullPolicyNever)
	if err != nil {
		return err
	}
	if err := m.Write(d.Name, d.Compose, d.Env); err != nil {
		return err
	}
	svc, err := m.compose()
	if err != nil {
		return err
	}
	return with(ctx, svc, project, api.CreateOptions{
		Services:             services,
		Recreate:             api.RecreateForce,
		RecreateDependencies: api.RecreateNever,
	})
}

// Replaceable loads a stack whose services an Update is about to replace. It has
// to be Deployable, unless they are returning: a setting that became unsafe
// meanwhile, because another stack was locked, would leave them on an image that
// does not work.
func (m *Manager) Replaceable(ctx context.Context, d Definition) (*types.Project, error) {
	if !d.Returning {
		return m.Deployable(ctx, d.Name, d.Compose, d.Env, d.Accepted)
	}
	project, unread, err := m.parse(ctx, d.Name, d.Compose, d.Env)
	if err == nil && project == nil {
		err = &PolicyError{Violations: unread}
	}
	return project, err
}

// only returns a stack that may be replaced, narrowed to services without their
// dependencies, with this pull_policy. Compose does not count the policy as a
// change of the service.
func (m *Manager) only(ctx context.Context, d Definition, services []string, pullPolicy string) (*types.Project, error) {
	project, err := m.Replaceable(ctx, d)
	if err != nil {
		return nil, err
	}
	if len(services) == 0 { // Compose would take them all
		return nil, fmt.Errorf("stack %s: no service given", d.Name)
	}
	if project, err = project.WithSelectedServices(services, types.IgnoreDependencies); err != nil {
		return nil, err
	}
	for name, s := range project.Services {
		s.PullPolicy = pullPolicy
		project.Services[name] = s
	}
	return project, nil
}
