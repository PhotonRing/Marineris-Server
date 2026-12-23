package stacks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// Move takes a deployed stack down so that it can be deployed under another
// name, with its volumes without a name.
//
// Nothing but a container tells whose these volumes are. Each container that has
// some, and the others of its service, leaves under the new name a holder: a
// container that never runs, with the same number and only these volumes. The
// next deployment, whenever it succeeds, replaces the holders as it does any
// container of an earlier file (up).
func (m *Manager) Move(ctx context.Context, from, to string) error {
	if err := m.CheckName(ctx, to); err != nil {
		return err
	}
	if _, err := m.compose(); err != nil {
		return err
	}
	old, err := m.toHold(ctx, from)
	if err != nil {
		return err
	}
	if len(old) > 0 {
		there, err := m.containersOf(ctx, to)
		if err != nil {
			return err
		}
		if len(there) > 0 {
			return fmt.Errorf("the server already has containers of a Compose project named %s: remove them or choose another name", to)
		}
	}
	holders := make([]string, 0, len(old))
	for _, c := range old {
		id, err := m.hold(ctx, c, to)
		if err != nil {
			return errors.Join(fmt.Errorf("keeping the volumes of %s: %w", c.Name, err), m.removeHolders(ctx, holders))
		}
		holders = append(holders, id)
	}
	if err := m.Down(ctx, from, false); err != nil {
		return errors.Join(err, m.moveBack(ctx, from, old, holders))
	}
	return nil
}

// containersOf lists the containers of a project, without those of one-off
// commands and hooks, which no deployment replaces.
func (m *Manager) containersOf(ctx context.Context, project string) ([]container.Summary, error) {
	res, err := m.engine.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.
		Add("label", api.ProjectLabel+"="+project, api.ConfigHashLabel, api.OneoffLabel+"=False")})
	return res.Items, err
}

// toHold returns the containers of the services that have volumes without a name.
func (m *Manager) toHold(ctx context.Context, project string) ([]container.InspectResponse, error) {
	cs, err := m.containersOf(ctx, project)
	if err != nil {
		return nil, err
	}
	services := map[string]bool{}
	for _, c := range cs {
		if len(unnamedOf(c.Mounts)) > 0 {
			services[c.Labels[api.ServiceLabel]] = true
		}
	}
	var out []container.InspectResponse
	for _, c := range cs {
		if !services[c.Labels[api.ServiceLabel]] {
			continue
		}
		res, err := m.engine.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if err != nil {
			return nil, err
		}
		out = append(out, res.Container)
	}
	return out, nil
}

// unnamedOf returns the mounts that are volumes without a name.
func unnamedOf(mounts []container.MountPoint) []container.MountPoint {
	var out []container.MountPoint
	for _, m := range mounts {
		if m.Type == mount.TypeVolume && unnamed(m.Name) {
			out = append(out, m)
		}
	}
	return out
}

// hold creates the holder of a container in a project.
func (m *Manager) hold(ctx context.Context, c container.InspectResponse, project string) (string, error) {
	labels := map[string]string{
		api.ProjectLabel: project,
		api.OneoffLabel:  "False",
		// Compose only sees containers with a hash; this one is never the file's.
		api.ConfigHashLabel: "holder",
	}
	for _, l := range []string{api.ServiceLabel, api.ContainerNumberLabel} {
		labels[l] = c.Config.Labels[l]
	}
	var mounts []mount.Mount
	held := map[string]bool{}
	for _, v := range unnamedOf(c.Mounts) {
		held[v.Destination] = true
		mounts = append(mounts, mount.Mount{Type: mount.TypeVolume, Source: v.Name, Target: v.Destination, ReadOnly: !v.RW})
	}
	// Docker would make a new volume wherever else the image asks for one.
	for target := range c.Config.Volumes {
		if !held[target] {
			mounts = append(mounts, mount.Mount{Type: mount.TypeTmpfs, Target: target})
		}
	}
	res, err := m.engine.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: fmt.Sprintf("%s-%s-%s-volumes", project, labels[api.ServiceLabel], labels[api.ContainerNumberLabel]),
		Config: &container.Config{
			Image:  c.Image,
			Labels: labels,
			// "Start" must not run the app without its settings: Docker answers
			// that this command does not exist.
			Entrypoint: []string{"only-keeps-volumes-deploy-the-stack-again"},
		},
		HostConfig: &container.HostConfig{Mounts: mounts, NetworkMode: "none"},
	})
	return res.ID, err
}

func (m *Manager) removeHolders(ctx context.Context, ids []string) error {
	var errs []error
	for _, id := range ids {
		if _, err := m.engine.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// moveBack undoes a Move that could not take the stack down: the containers
// already removed get a holder under the name the stack keeps.
func (m *Manager) moveBack(ctx context.Context, from string, old []container.InspectResponse, holders []string) error {
	var errs []error
	for i, c := range old {
		_, err := m.engine.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if errdefs.IsNotFound(err) {
			_, err = m.hold(ctx, c, from)
		}
		if err == nil {
			err = m.removeHolders(ctx, holders[i:i+1])
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("the volumes of %s stay in the container %s: %w", c.Name, holders[i], err))
		}
	}
	return errors.Join(errs...)
}

// unnamedVolumes returns the volumes without a name of a stack. Docker does not
// remove them with their container once it has replaced another one: it takes
// them for named volumes. One the file itself names is not among them.
func (m *Manager) unnamedVolumes(ctx context.Context, name string) ([]string, error) {
	cs, err := m.containersOf(ctx, name)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, c := range cs {
		for _, v := range unnamedOf(c.Mounts) {
			seen[v.Name] = true
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	// Without the file last deployed, what it names is unknown: all stay.
	compose, err := os.ReadFile(filepath.Join(m.Dir(name), "compose.yaml"))
	if err != nil {
		return nil, nil //nolint:nilerr // no reason to refuse to delete the stack
	}
	env, _ := os.ReadFile(filepath.Join(m.Dir(name), ".env"))
	project, _, err := m.parse(ctx, name, compose, env)
	if err != nil || project == nil {
		return nil, nil //nolint:nilerr // as above
	}
	for _, v := range project.Volumes {
		delete(seen, v.Name)
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	return out, nil
}

// removeVolumes removes volumes, except those another container uses.
func (m *Manager) removeVolumes(ctx context.Context, names []string) error {
	var errs []error
	for _, v := range names {
		if _, err := m.engine.VolumeRemove(ctx, v, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) && !errdefs.IsConflict(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
