package stacks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
)

// Nothing but a container tells whose volumes without a name are. When a stack
// goes down to be deployed again, each container that has some, and the others
// of its service, leaves a holder: a container that never runs, with the same
// number and only these volumes. The next deployment, whenever it succeeds,
// replaces the holders as it does any container of an earlier file (up). Until
// then the stack has no container for the rest of Marineris (docker.IsHolder).

// Stop takes a stack down until its next deployment, which finds its volumes
// without a name.
func (m *Manager) Stop(ctx context.Context, name string) error {
	if err := m.CheckName(ctx, name); err != nil {
		return err
	}
	if _, err := m.compose(); err != nil {
		return err
	}
	old, err := m.toHold(ctx, name)
	if err != nil {
		return err
	}
	held, err := m.held(ctx, name)
	if err != nil {
		return err
	}
	// The holders of an earlier Stop stay as they are, those of one that failed too.
	old = slices.DeleteFunc(old, func(c container.InspectResponse) bool { return held[placeOf(c.Config.Labels)] })
	if _, err := m.holdAll(ctx, old, name); err != nil {
		return err
	}
	// When it fails, the holders stay: Docker may still be removing a container
	// that seems to be there. The next deployment drops those not needed.
	_, err = m.Down(context.WithValue(ctx, holdersStayKey{}, true), name, false)
	return err
}

// Move takes a stack down so that it can be deployed under another name, with
// its volumes without a name. It can be stopped already (Stop).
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
	holders, err := m.holdAll(ctx, old, to)
	if err != nil {
		return err
	}
	if err := m.downWithHolders(ctx, from); err != nil {
		return errors.Join(err, m.moveBack(ctx, from, old, holders))
	}
	if len(old) > 0 {
		m.moveFile(from, to)
	}
	return nil
}

// downWithHolders takes a stack down, then removes the holders it had: one after
// the other, and none when a container could not go.
func (m *Manager) downWithHolders(ctx context.Context, name string) error {
	if _, err := m.Down(context.WithValue(ctx, holdersStayKey{}, true), name, false); err != nil {
		return err
	}
	cs, err := m.containersOf(ctx, name)
	if err != nil {
		return err
	}
	var holders []string
	for _, c := range cs {
		if docker.IsHolder(c) {
			holders = append(holders, c.ID)
		}
	}
	return m.removeHolders(ctx, holders)
}

// PinVolumes returns the file of a stack about to be renamed, with the names of
// the volumes it already has (PinVolumeNames). deployed: see mayHaveVolumes.
func (m *Manager) PinVolumes(ctx context.Context, name string, composeYAML []byte, deployed bool) ([]byte, error) {
	if has, err := m.mayHaveVolumes(name, deployed); err != nil {
		return nil, err
	} else if !has {
		return composeYAML, nil
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	return PinVolumeNames(composeYAML, name, func(volume string) bool {
		return slices.ContainsFunc(vols, func(v docker.Volume) bool { return v.Name == volume })
	})
}

// moveFile gives the new name the file last deployed: a stack can be deleted
// before its next deployment, and unnamedVolumes reads it. Without it they stay,
// so a failure costs no data.
func (m *Manager) moveFile(from, to string) {
	compose, err := os.ReadFile(filepath.Join(m.Dir(from), "compose.yaml"))
	if err != nil {
		return
	}
	env, _ := os.ReadFile(filepath.Join(m.Dir(from), ".env"))
	_ = m.Write(to, compose, env)
}

// holdAll creates the holders of containers in a project: all of them or none.
func (m *Manager) holdAll(ctx context.Context, cs []container.InspectResponse, project string) ([]string, error) {
	holders := make([]string, 0, len(cs))
	for _, c := range cs {
		id, err := m.hold(ctx, c, project)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("keeping the volumes of %s: %w", c.Name, err), m.removeHolders(ctx, holders))
		}
		holders = append(holders, id)
	}
	return holders, nil
}

// containersOf lists the containers of a project, without those of one-off
// commands and hooks, which no deployment replaces.
func (m *Manager) containersOf(ctx context.Context, project string) ([]container.Summary, error) {
	res, err := m.engine.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.
		Add("label", api.ProjectLabel+"="+project, api.ConfigHashLabel, api.OneoffLabel+"=False")})
	return res.Items, err
}

// placeOf tells which container of a stack one is, from its labels.
func placeOf(labels map[string]string) string {
	return labels[api.ServiceLabel] + "/" + labels[api.ContainerNumberLabel]
}

// held returns the places of a project that have a holder.
func (m *Manager) held(ctx context.Context, project string) (map[string]bool, error) {
	cs, err := m.containersOf(ctx, project)
	out := map[string]bool{}
	for _, c := range cs {
		if docker.IsHolder(c) {
			out[placeOf(c.Labels)] = true
		}
	}
	return out, err
}

// placesOf returns the containers of a project, with the holders of those that
// are gone. A holder whose container is there all the same, because a Stop or a
// deployment was cut short, is in replaced.
func (m *Manager) placesOf(ctx context.Context, project string) (cs []container.Summary, replaced []string, err error) {
	all, err := m.containersOf(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, c := range all {
		if !docker.IsHolder(c) {
			taken[placeOf(c.Labels)] = true
		}
	}
	for _, c := range all {
		if docker.IsHolder(c) && taken[placeOf(c.Labels)] {
			replaced = append(replaced, c.ID)
		} else {
			cs = append(cs, c)
		}
	}
	return cs, replaced, nil
}

// dropReplaced removes the holders whose container is there: Compose would take
// them for more containers of the service, and mix up their volumes.
func (m *Manager) dropReplaced(ctx context.Context, project string) error {
	_, replaced, err := m.placesOf(ctx, project)
	if err != nil {
		return err
	}
	return m.removeHolders(ctx, replaced)
}

// toHold returns, among the containers and the holders of a project, those of the
// services that have volumes without a name.
func (m *Manager) toHold(ctx context.Context, project string) ([]container.InspectResponse, error) {
	cs, _, err := m.placesOf(ctx, project)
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
		api.ConfigHashLabel: docker.HolderHash,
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

// moveBack undoes a Move that could not take the stack down: every container
// gets a holder under the name the stack keeps, also one that seems to be there:
// Docker may still be removing it. The next deployment drops those not needed.
func (m *Manager) moveBack(ctx context.Context, from string, old []container.InspectResponse, holders []string) error {
	held, err := m.held(ctx, from)
	if err != nil {
		return fmt.Errorf("the volumes of %s stay in the containers %s: %w", from, strings.Join(holders, ", "), err)
	}
	var errs []error
	for i, c := range old {
		var err error
		if !held[placeOf(c.Config.Labels)] {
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
		if _, err := m.engine.VolumeRemove(ctx, v, client.VolumeRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) && !errdefs.IsConflict(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
