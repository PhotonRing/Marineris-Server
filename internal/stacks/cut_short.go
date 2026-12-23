package stacks

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// finishReplacements ends what a deployment cut short left. Compose creates the
// container that replaces another as "<ID of the other>_<name>", removes the
// other, then renames the new one. Cut short in between, by an error elsewhere or
// a restart, the next deployment would take the new container as it is: the app
// would run under that name, where no route finds it.
//
// While the other container is there, the new one never ran and goes: the
// deployment makes it again. Otherwise it gets its name.
func (m *Manager) finishReplacements(ctx context.Context, project *types.Project) error {
	cs, err := m.containersOf(ctx, project.Name)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range cs {
		replaced, name := replacementOf(project, c)
		if name == "" {
			continue
		}
		there := false
		for _, other := range cs {
			there = there || strings.HasPrefix(other.ID, replaced)
		}
		switch {
		case !there:
			_, err = m.engine.ContainerRename(ctx, c.ID, client.ContainerRenameOptions{NewName: name})
		case c.State == container.StateCreated:
			_, err = m.engine.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{})
		default:
			err = nil
		}
		if err != nil && !errdefs.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("ending the replacement of %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// replacementOf returns the start of the ID of the container that c was made to
// replace, and the name c should get; nothing when c has its name.
func replacementOf(project *types.Project, c container.Summary) (replaced, name string) {
	if len(c.Names) == 0 {
		return "", ""
	}
	service := c.Labels[api.ServiceLabel]
	name = project.Services[service].ContainerName
	if name == "" {
		name = strings.Join([]string{project.Name, service, c.Labels[api.ContainerNumberLabel]}, api.Separator)
	}
	id, isOne := strings.CutSuffix(strings.TrimPrefix(c.Names[0], "/"), "_"+name)
	if !isOne || len(id) != 12 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", ""
	}
	return id, name
}
