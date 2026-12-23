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

// formerVolumesToRemove returns the volumes a stack made under its former names
// that go with it: its file still declares them as its own, Docker still files
// them under that name, and no other stack uses them.
func (m *Manager) formerVolumesToRemove(ctx context.Context, name string) ([]string, error) {
	if m.stored == nil {
		return nil, nil
	}
	list, err := m.stored(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(st StoredStack) bool { return st.Name == name })
	if i < 0 || len(list[i].FormerVolumes) == 0 {
		return nil, nil
	}
	st := list[i]
	project, _, err := m.parse(ctx, name, st.Compose, st.Env)
	if err != nil || project == nil {
		return nil, nil //nolint:nilerr // what it declares is unknown: no reason to refuse to delete the stack
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range vols {
		made, recorded := st.FormerVolumes[v.Name]
		if !recorded || v.Stack != made || v.System {
			continue
		}
		for _, declared := range project.Volumes {
			if declared.Name == v.Name && !bool(declared.External) {
				out = append(out, v.Name)
				break
			}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	used, known := m.volumesDeclared(ctx, slices.Delete(list, i, i+1))
	if !known {
		return nil, nil
	}
	return slices.DeleteFunc(out, func(v string) bool { return used[v] }), nil
}

// volumesDeclared returns the volumes stacks declare, external or not, in their
// file and in the one last deployed: a stopped stack has no container that tells
// Docker which ones it uses. known is false when a file cannot be read.
func (m *Manager) volumesDeclared(ctx context.Context, list []StoredStack) (used map[string]bool, known bool) {
	used = map[string]bool{}
	add := func(name string, compose, env []byte) bool {
		project, _, err := m.parse(ctx, name, compose, env)
		if err != nil || project == nil {
			return false
		}
		for _, v := range project.Volumes {
			used[v.Name] = true
		}
		return true
	}
	for _, st := range list {
		if !add(st.Name, st.Compose, st.Env) {
			return nil, false
		}
		compose, err := os.ReadFile(filepath.Join(m.Dir(st.Name), "compose.yaml"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, false
		}
		env, err := os.ReadFile(filepath.Join(m.Dir(st.Name), ".env"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) || !add(st.Name, compose, env) {
			return nil, false
		}
	}
	return used, true
}
