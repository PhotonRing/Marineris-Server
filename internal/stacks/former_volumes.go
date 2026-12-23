package stacks

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/photonring/marineris-server/internal/docker"
)

// Docker files a volume under the name its stack had when it was created, for
// good, and Compose only removes those filed under the name the stack has now.
// Neither Docker nor the file tells a volume the stack brought from a former
// name from another stack's that someone wrote in the file: each rename
// therefore records those the stack made (FormerVolumes), and nothing else is
// removed. When in doubt, a volume stays.

// StoredStack is a stack as Marineris stores it.
type StoredStack struct {
	Name string
	// Compose is nil when the stack cannot be read.
	Compose, Env []byte
	// FormerVolumes are the volumes it made under its former names, with the
	// name Docker files each one under.
	FormerVolumes map[string]string
}

// SetStored gives the source of all the stacks, before the manager is used.
func (m *Manager) SetStored(source func(context.Context) ([]StoredStack, error)) { m.stored = source }

// FormerVolumes returns the FormerVolumes of a stack about to be renamed: those
// it has, and the volumes of its file that Compose would remove with it today.
// deployed: as for PinVolumes.
func (m *Manager) FormerVolumes(ctx context.Context, st StoredStack, deployed bool) (map[string]string, error) {
	out := maps.Clone(st.FormerVolumes)
	if has, err := m.mayHaveVolumes(st.Name, deployed); err != nil || !has {
		return out, err
	}
	project, _, err := m.parse(ctx, st.Name, st.Compose, st.Env)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return out, nil
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	for _, declared := range project.Volumes {
		if !bool(declared.External) && slices.ContainsFunc(vols, func(v docker.Volume) bool {
			return v.Name == declared.Name && v.Stack == st.Name
		}) {
			if out == nil {
				out = map[string]string{}
			}
			out[declared.Name] = st.Name
		}
	}
	return out, nil
}

// mayHaveVolumes tells whether a stack can have created volumes. deployed: it
// has containers, or a deployment of it succeeded. One that failed can have
// created some too: it left its file in the stack's folder. A stack never
// deployed has none, and a volume with such a name is what a deleted stack left.
func (m *Manager) mayHaveVolumes(name string, deployed bool) (bool, error) {
	if deployed {
		return true, nil
	}
	_, err := os.Stat(filepath.Join(m.Dir(name), "compose.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// formerVolumesOf returns the volumes a stack made under its former names that
// are still its own: its file declares them as such, and Docker files them under
// that name.
func (m *Manager) formerVolumesOf(ctx context.Context, st StoredStack, vols []docker.Volume) []string {
	if len(st.FormerVolumes) == 0 {
		return nil
	}
	project, _, err := m.parse(ctx, st.Name, st.Compose, st.Env)
	if err != nil || project == nil {
		return nil // what it declares is unknown: no reason to refuse to delete the stack
	}
	used := volumesUsed(project)
	var out []string
	for _, v := range vols {
		if made, recorded := st.FormerVolumes[v.Name]; recorded && v.Stack == made && !v.System && used[v.Name] {
			out = append(out, v.Name)
		}
	}
	return out
}
