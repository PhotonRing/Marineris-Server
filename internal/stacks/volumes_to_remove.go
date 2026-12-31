package stacks

import (
	"context"

	"github.com/photonring/marineris-server/internal/docker"
)

// VolumesToRemove returns the volumes that would go now if a stack were deleted
// with them, so that one can be told what is lost before.
func (m *Manager) VolumesToRemove(ctx context.Context, name string) ([]docker.Volume, error) {
	names, _, err := m.volumesToRemove(ctx, name)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]docker.Volume{}
	for _, v := range vols {
		known[v.Name] = v
	}
	var out []docker.Volume
	for _, name := range names {
		v := known[name]
		v.Name = name // also of one that Docker no longer lists
		out = append(out, v)
	}
	return out, nil
}
