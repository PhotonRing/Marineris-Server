package stacks

import (
	"context"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/cli/command"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
)

// up creates or recreates, then starts, containers of a project. Every change
// that replaces containers goes through it or createOnly: the new ones keep the volumes
// without a name of those they replace.
//
// Compose does it with Inherit, but takes whatever the previous container
// mounts where the file or the image asks for a volume without a name: a folder
// of the host or a named volume too, which the policy, reading the file, would
// not see. keepingClient leaves it only what may be kept.
func (m *Manager) up(ctx context.Context, svc api.Compose, project *types.Project, create api.CreateOptions) error {
	ctx, create, err := m.keepingVolumes(ctx, project, create)
	if err != nil {
		return err
	}
	return svc.Up(ctx, project, api.UpOptions{Create: create, Start: api.StartOptions{Project: project}})
}

// createOnly is up without the start.
func (m *Manager) createOnly(ctx context.Context, svc api.Compose, project *types.Project, create api.CreateOptions) error {
	ctx, create, err := m.keepingVolumes(ctx, project, create)
	if err != nil {
		return err
	}
	return svc.Create(ctx, project, create)
}

// keepingVolumes leaves the project as Compose has to find it, and returns what
// makes Compose keep the volumes without a name.
func (m *Manager) keepingVolumes(ctx context.Context, project *types.Project, create api.CreateOptions) (context.Context, api.CreateOptions, error) {
	if err := m.finishReplacements(ctx, project); err != nil {
		return ctx, create, err
	}
	if err := m.dropReplaced(ctx, project.Name); err != nil {
		return ctx, create, err
	}
	create.Inherit = true
	create.QuietPull = true
	return context.WithValue(ctx, fileMountsKey{}, mountsOfFile(project)), create, nil
}

type fileMountsKey struct{}

// fileMounts tells, by service and target, what the file mounts there: true for a
// source it names, false for a tmpfs. Volumes without a name are left out.
type fileMounts map[string]map[string]bool

func mountsOfFile(project *types.Project) fileMounts {
	out := fileMounts{}
	for name, s := range project.Services {
		at := map[string]bool{}
		for _, t := range s.Tmpfs {
			target, _, _ := strings.Cut(t, ":")
			at[target] = false
		}
		for _, v := range s.Volumes {
			if v.Source != "" || v.Type != types.VolumeTypeVolume {
				at[v.Target] = v.Source != ""
			}
		}
		out[name] = at
	}
	return out
}

// keeps tells whether Compose may see a mount of the previous container of a
// service. Where the file names a source, Compose uses that one, and compares
// the mount with it to know whether the container is up to date.
func (f fileMounts) keeps(service string, m container.MountPoint) bool {
	if named, found := f[service][m.Destination]; found {
		return named
	}
	return m.Type == mount.TypeVolume && unnamed(m.Name)
}

// unnamed tells the names Docker gives to volumes that have none.
func unnamed(volume string) bool {
	return len(volume) == 64 && strings.Trim(volume, "0123456789abcdef") == ""
}

// keepingCli gives Compose a keepingClient.
type keepingCli struct{ command.Cli }

func (c keepingCli) Client() client.APIClient { return keepingClient{c.Cli.Client()} }

// holdersStayKey marks the context of a Down that leaves the holders (Stop).
type holdersStayKey struct{}

// keepingClient hides, during up, the mounts that must not pass from a
// container to the one that replaces it; and during Stop, the holders.
type keepingClient struct{ client.APIClient }

func (c keepingClient) ContainerList(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
	res, err := c.APIClient.ContainerList(ctx, options)
	if err == nil && ctx.Value(holdersStayKey{}) != nil {
		res.Items = slices.DeleteFunc(res.Items, docker.IsHolder)
	}
	file, during := ctx.Value(fileMountsKey{}).(fileMounts)
	if err != nil || !during {
		return res, err
	}
	for i, ctr := range res.Items {
		res.Items[i].Mounts = slices.DeleteFunc(ctr.Mounts, func(m container.MountPoint) bool {
			return !file.keeps(ctr.Labels[api.ServiceLabel], m)
		})
	}
	return res, nil
}
