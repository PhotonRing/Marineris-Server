package stacks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
)

// Docker never changes a volume: a Network share whose declaration changed is
// deleted and made again. Its files are on another machine, those of an ordinary
// volume are not: what Docker has decides, never what the file or a request says,
// and it is asked again just before the deletion. When in doubt, nothing stops.
//
// Only a deployment and the recreation of a service do it, once confirmed. An
// Update, the return to a Previous image and a rename leave the share as it is.

// ShareChanges is what applying the changed Network shares of a stack does: the
// question that is asked, and what a confirmation sends back.
type ShareChanges struct {
	// Shares are the volumes made again, by their names in the file.
	Shares []string `json:"shares"`
	// Services are those that stop for a moment: they use one of the shares, or
	// follow a service that does.
	Services []string `json:"services"`
}

// Same tells whether a confirmation is about these changes.
func (c ShareChanges) Same(confirmed *ShareChanges) bool {
	return confirmed != nil && slices.Equal(c.Shares, confirmed.Shares) && slices.Equal(c.Services, confirmed.Services)
}

// ShareHeldError refuses to make a share again: something else uses it, or may.
type ShareHeldError struct{ Share, Why string }

func (e *ShareHeldError) Error() string {
	return fmt.Sprintf("the change of the Network share %q cannot be applied, and nothing was stopped: %s", e.Share, e.Why)
}

// SharesChangedError: what was confirmed is not what would be done now.
type SharesChangedError struct{ Now ShareChanges }

func (e *SharesChangedError) Error() string {
	return "what applying the changed Network shares does is not what was confirmed: nothing was stopped"
}

// RecreatedShares is what RecreateShares did.
type RecreatedShares struct {
	// Volumes are those deleted to be made again, by their names in Docker.
	Volumes []string
	// Services are those recreated besides the one asked for.
	Services []string
}

// shareWork is ShareChanges with what is needed to do it.
type shareWork struct {
	ShareChanges
	volumes []string // their names in Docker
	// users are the services that have a container with one of the shares, and
	// containers all those of these services that a deployment replaces.
	users      []string
	containers []container.Summary
}

// ShareChanges tells what deploying a stack, or recreating one of its services
// when one is given, does to its Network shares: nothing when none it uses
// changed, or when the file cannot be read, which the deployment then says.
func (m *Manager) ShareChanges(ctx context.Context, name string, composeYAML, env []byte, service string) (ShareChanges, error) {
	work, err := m.shareWork(ctx, name, composeYAML, env, service)
	return work.ShareChanges, err
}

func (m *Manager) shareWork(ctx context.Context, name string, composeYAML, env []byte, service string) (shareWork, error) {
	var work shareWork
	project, _, err := m.parse(ctx, name, composeYAML, env)
	if err != nil || project == nil {
		return work, nil //nolint:nilerr // the deployment refuses it
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	declared, err := m.DeclaredVolumes(ctx, name, composeYAML, env)
	if err != nil {
		return work, fmt.Errorf("the volumes of the stack could not be compared with those of Docker, and nothing was stopped: %w", err)
	}
	changed := changedShares(project, declared)
	if len(changed) == 0 {
		return work, nil
	}
	if _, err := m.compose(); err != nil {
		return work, err
	}
	res, err := m.engine.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return work, err
	}
	own := slices.DeleteFunc(res.Items, func(c container.Summary) bool { return c.Labels[api.ProjectLabel] != name || docker.IsHolder(c) })
	// Those of "docker compose run" are nobody's to replace.
	replaced := slices.DeleteFunc(slices.Clone(own), func(c container.Summary) bool { return !isReplaced(c) })
	if service != "" {
		changed = sharesWith(project, replaced, changed, service)
	}
	if len(changed) == 0 {
		return work, nil
	}
	work.Shares, work.Services = []string{}, []string{}
	for _, v := range changed {
		work.Shares = append(work.Shares, v.Key)
		if !slices.Contains(work.volumes, v.Name) {
			work.volumes = append(work.volumes, v.Name)
		}
	}
	if err := m.shareHeld(ctx, project, own, changed, service); err != nil {
		return shareWork{}, err
	}
	present := map[string]bool{}
	for _, c := range replaced {
		of := c.Labels[api.ServiceLabel]
		present[of] = true
		if !slices.Contains(work.users, of) && slices.ContainsFunc(work.volumes, func(v string) bool { return mounts(c, v) }) {
			work.users = append(work.users, of)
		}
	}
	slices.Sort(work.users)
	for _, c := range replaced {
		if slices.Contains(work.users, c.Labels[api.ServiceLabel]) {
			work.containers = append(work.containers, c)
		}
	}
	stops := slices.Clone(work.users)
	if service != "" && !slices.Contains(stops, service) {
		stops = append(stops, service)
	}
	concerned := WithFollowers(m.Images(ctx, name, composeYAML, env), stops)
	for _, c := range own {
		if of := c.Labels[api.ServiceLabel]; !isReplaced(c) && isUp(c) && slices.Contains(concerned, of) {
			return shareWork{}, &ShareHeldError{Share: changed[0].Key,
				Why: fmt.Sprintf("the container %q runs a command of the service %q: wait until it ends, or stop it", nameOf(c), of)}
		}
	}
	for _, s := range concerned {
		if present[s] {
			work.Services = append(work.Services, s)
		}
	}
	slices.Sort(work.Services)
	return work, nil
}

// changedShares keeps the volumes that may be made again: Docker has a Network
// share that is not as the file says. One that the file also declares external is
// not the stack's.
func changedShares(project *types.Project, declared []DeclaredVolume) []DeclaredVolume {
	var out []DeclaredVolume
	for _, v := range declared {
		external := false
		for _, other := range project.Volumes {
			external = external || bool(other.External) && other.Name == v.Name
		}
		if v.Exists && v.Differs && v.Is != "" && !external {
			out = append(out, v)
		}
	}
	return out
}

// isReplaced tells the containers that a deployment replaces (containersOf) from
// those of one-off commands and hooks.
func isReplaced(c container.Summary) bool {
	return c.Labels[api.ConfigHashLabel] != "" && c.Labels[api.OneoffLabel] == "False"
}

func isUp(c container.Summary) bool {
	return c.State != container.StateCreated && c.State != container.StateExited && c.State != container.StateDead
}

func nameOf(c container.Summary) string {
	return strings.TrimPrefix(strings.Join(c.Names, ", "), "/")
}

func mounts(c container.Summary, volume string) bool {
	return slices.ContainsFunc(c.Mounts, func(m container.MountPoint) bool { return m.Name == volume })
}

// sharesWith keeps the changed shares that recreating a service applies: those it
// uses, in the file or by its container, and those of the services recreated with
// it because they have one of these.
func sharesWith(project *types.Project, own []container.Summary, changed []DeclaredVolume, service string) []DeclaredVolume {
	services, chosen := map[string]bool{service: true}, map[string]bool{}
	uses := func(v DeclaredVolume) bool {
		return slices.ContainsFunc(own, func(c container.Summary) bool { return services[c.Labels[api.ServiceLabel]] && mounts(c, v.Name) }) ||
			slices.ContainsFunc(slices.Collect(maps.Keys(services)), func(s string) bool {
				return slices.ContainsFunc(project.Services[s].Volumes, func(m types.ServiceVolumeConfig) bool {
					return m.Type == types.VolumeTypeVolume && m.Source == v.Key
				})
			})
	}
	for grown := true; grown; {
		grown = false
		for _, v := range changed {
			if chosen[v.Key] || !uses(v) {
				continue
			}
			chosen[v.Key], grown = true, true
			for _, c := range own {
				if mounts(c, v.Name) {
					services[c.Labels[api.ServiceLabel]] = true
				}
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(changed), func(v DeclaredVolume) bool { return !chosen[v.Key] })
}

// shareHeld refuses when another stack or a container that is not replaced uses
// one of the shares, or may: by the rules of the deletion of a stack.
func (m *Manager) shareHeld(ctx context.Context, project *types.Project, own []container.Summary, shares []DeclaredVolume, service string) error {
	list, err := m.storedStacks(ctx)
	if err != nil {
		return err
	}
	var volumes []string
	for _, v := range shares {
		volumes = append(volumes, v.Name)
	}
	kept, err := m.keptForOthers(ctx, project.Name, list, volumes)
	if err != nil {
		return err
	}
	for _, v := range shares {
		if i := slices.IndexFunc(kept, func(k KeptVolume) bool { return k.Name == v.Name }); i >= 0 {
			why := fmt.Sprintf("the container %q uses it", kept[i].Container)
			switch {
			case kept[i].Unread:
				why = fmt.Sprintf("the file of the stack %q cannot be read, so it may use it", kept[i].Stack)
			case kept[i].Stack != "":
				why = fmt.Sprintf("the stack %q uses it too", kept[i].Stack)
			}
			return &ShareHeldError{Share: v.Key, Why: why}
		}
		for _, c := range own {
			if !mounts(c, v.Name) {
				continue
			}
			who := nameOf(c)
			if !isReplaced(c) {
				return &ShareHeldError{Share: v.Key, Why: fmt.Sprintf("the container %q uses it, which no deployment replaces", who)}
			}
			if _, found := project.Services[c.Labels[api.ServiceLabel]]; !found && service != "" {
				return &ShareHeldError{Share: v.Key, Why: fmt.Sprintf("the container %q uses it, whose service is no longer in the file: apply the changes of the whole stack", who)}
			}
		}
	}
	return nil
}

// RecreateShares deploys a stack, or recreates one of its services when one is
// given, and makes the changed Network shares again: confirmed is what
// ShareChanges said, and nothing is done when it would say otherwise now.
//
// The containers that have a share go before it does. Those with volumes without a
// name leave holders until the new ones exist (Stop), so that a failure, wherever
// it comes, loses none and the next deployment finds them. After one, what can
// start starts all the same.
func (m *Manager) RecreateShares(ctx context.Context, d Definition, service string, confirmed ShareChanges) (RecreatedShares, error) {
	var out RecreatedShares
	whole, err := m.Deployable(ctx, d.Name, d.Compose, d.Env, d.Accepted)
	if err != nil {
		return out, err
	}
	if _, found := whole.Services[service]; service != "" && !found {
		return out, fmt.Errorf("stack %s has no service %q", d.Name, service)
	}
	work, err := m.shareWork(ctx, d.Name, d.Compose, d.Env, service)
	if err != nil {
		return out, err
	}
	if len(work.Shares) == 0 || !work.Same(&confirmed) {
		return out, &SharesChangedError{Now: work.ShareChanges}
	}
	svc, err := m.compose()
	if err != nil {
		return out, err
	}
	project, options, stopped := whole, deployOptions(), []string(nil)
	if service != "" {
		var starting []string
		if starting, stopped, err = m.startingAndStopped(ctx, work, service); err != nil {
			return out, err
		}
		options = recreateOptions(starting)
		if project, err = whole.WithSelectedServices(slices.Concat(starting, stopped)); err != nil {
			return out, err
		}
	}
	if err := m.keepImagesLeft(ctx, project); err != nil {
		return out, err
	}
	if err := m.bringImages(ctx, svc, project); err != nil {
		return out, err
	}
	if err := m.Write(d.Name, d.Compose, d.Env); err != nil {
		return out, err
	}
	if err := m.finishReplacements(ctx, whole); err != nil {
		return out, err
	}
	if err := m.holdServices(ctx, d.Name, work.users); err != nil {
		return out, err
	}
	// From here on, containers are gone: whatever fails, the others are started.
	out.Volumes, err = m.removeShares(ctx, m.Images(ctx, d.Name, d.Compose, d.Env), work)
	if service == "" {
		return out, errors.Join(err, m.up(ctx, svc, project, options))
	}
	out.Services = slices.DeleteFunc(slices.Clone(work.users), func(s string) bool { return s == service })
	running, uerr := project.WithSelectedServices(options.Services)
	if uerr == nil {
		uerr = m.up(ctx, svc, running, options)
	}
	err = errors.Join(err, uerr)
	if len(stopped) == 0 {
		return out, err
	}
	still, serr := project.WithSelectedServices(stopped, types.IgnoreDependencies)
	if serr == nil {
		// One that another service needs was just started: it is left so.
		serr = m.createOnly(ctx, svc, still, api.CreateOptions{Services: stopped, Recreate: api.RecreateDiverged, RecreateDependencies: api.RecreateNever})
	}
	return out, errors.Join(err, serr)
}

// startingAndStopped parts the services recreated with one: those that someone
// stopped are not started. One that Docker could not start, because of the share
// that is being corrected, is.
func (m *Manager) startingAndStopped(ctx context.Context, work shareWork, service string) (starting, stopped []string, err error) {
	up := map[string]bool{service: true}
	for _, c := range work.containers {
		of := c.Labels[api.ServiceLabel]
		if up[of] {
			continue
		}
		if c.State != container.StateExited {
			up[of] = true
			continue
		}
		res, err := m.engine.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if err != nil {
			return nil, nil, err
		}
		up[of] = res.Container.State != nil && res.Container.State.Error != ""
	}
	starting = []string{service}
	for _, s := range work.users {
		switch {
		case s == service:
		case up[s]:
			starting = append(starting, s)
		default:
			stopped = append(stopped, s)
		}
	}
	return starting, stopped, nil
}

// bringImages downloads the images a project lacks, or always asks for, while its
// containers still run: a registry that does not answer stops nothing.
func (m *Manager) bringImages(ctx context.Context, svc api.Compose, project *types.Project) error {
	var wanted []string
	for name, s := range project.Services {
		if s.Image == "" {
			continue
		}
		_, err := m.engine.ImageInspect(ctx, s.Image)
		if err != nil && !errdefs.IsNotFound(err) {
			return err
		}
		switch s.PullPolicy {
		case types.PullPolicyNever, types.PullPolicyBuild:
			if err != nil {
				return fmt.Errorf("the image %s of %s is not on this server, and the file says not to download it", s.Image, name)
			}
		case "", types.PullPolicyMissing, types.PullPolicyIfNotPresent:
			if err != nil {
				wanted = append(wanted, name)
			}
		default:
			wanted = append(wanted, name)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	missing, err := project.WithSelectedServices(wanted, types.IgnoreDependencies)
	if err != nil {
		return err
	}
	for name, s := range missing.Services {
		s.PullPolicy = types.PullPolicyAlways
		missing.Services[name] = s
	}
	if err := svc.Pull(ctx, missing, api.PullOptions{Quiet: true}); err != nil {
		return err
	}
	for _, name := range wanted {
		s := project.Services[name]
		s.PullPolicy = types.PullPolicyMissing // not a second time
		project.Services[name] = s
	}
	return ctx.Err()
}

// holdServices makes holders for the containers of services that have volumes
// without a name: all of them, or none and an error.
func (m *Manager) holdServices(ctx context.Context, name string, services []string) error {
	// Those of a deployment cut short, whose containers are there.
	if err := m.dropReplaced(ctx, name); err != nil {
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
	old = slices.DeleteFunc(old, func(c container.InspectResponse) bool {
		return held[placeOf(c.Config.Labels)] || !slices.Contains(services, c.Config.Labels[api.ServiceLabel])
	})
	_, err = m.holdAll(ctx, old, name)
	return err
}

// removeShares removes the containers of the services that have a share, each
// after those that need it, then the shares. It stops at the first failure, and
// returns the volumes deleted.
func (m *Manager) removeShares(ctx context.Context, images []ServiceImage, work shareWork) ([]string, error) {
	order := InOrder(images)
	place := func(c container.Summary) int {
		return slices.IndexFunc(order, func(i ServiceImage) bool { return i.Service == c.Labels[api.ServiceLabel] })
	}
	containers := slices.Clone(work.containers)
	slices.SortStableFunc(containers, func(a, b container.Summary) int { return place(b) - place(a) })
	for _, c := range containers {
		if _, err := m.engine.ContainerStop(ctx, c.ID, client.ContainerStopOptions{}); err != nil && !errdefs.IsNotFound(err) {
			return nil, err
		}
		if _, err := m.engine.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
			return nil, err
		}
	}
	var removed []string
	for _, v := range work.volumes {
		gone, err := m.removeShare(ctx, v)
		if err != nil {
			return removed, err
		}
		if gone {
			removed = append(removed, v)
		}
	}
	return removed, nil
}

// removeShare deletes a volume that Docker says, at this moment, is a Network
// share. It is the only deletion of a volume by a deployment. Docker refuses it
// while a container has the volume.
func (m *Manager) removeShare(ctx context.Context, name string) (removed bool, err error) {
	res, err := m.engine.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if errdefs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the volume %s was not deleted, Docker does not say what it is: %w", name, err)
	}
	v := res.Volume
	if v.Name != name || shareOfDriver(v.Driver, v.Options) == "" || v.Labels[docker.SystemLabel] == "true" {
		return false, fmt.Errorf("the volume %s was not deleted: it is not a Network share", name)
	}
	if _, err := m.engine.VolumeRemove(ctx, name, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return false, err
	}
	return true, nil
}
