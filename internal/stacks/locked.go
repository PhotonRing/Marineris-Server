package stacks

import (
	"context"
	"fmt"
	"slices"

	"github.com/photonring/marineris-server/internal/docker"
)

// Once the Owner accepted a setting of a stack, only the Owner changes that
// stack (package api). What its containers run can also be in its volumes, so
// another stack uses one only if the Owner accepts it.

// LockedStack is a stack with at least one accepted setting.
type LockedStack struct {
	Name         string
	Compose, Env []byte
	Accepted     []Acceptance
}

// LockedVolume is a volume of a locked stack, existing or not.
type LockedVolume struct {
	// Name is its final name.
	Name  string
	Stack string
	// Project is the Compose project Docker files it under, "" when it does not
	// exist: the name its stack had when the volume was created.
	Project string
}

// SetLocked gives the source of the locked stacks, before the manager is used.
func (m *Manager) SetLocked(source func(context.Context) ([]LockedStack, error)) { m.locked = source }

// LockedVolumes lists the volumes of the locked stacks.
func (m *Manager) LockedVolumes(ctx context.Context) ([]LockedVolume, error) {
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	return m.lockedVolumes(ctx, vols)
}

func (m *Manager) lockedVolumes(ctx context.Context, existing []docker.Volume) ([]LockedVolume, error) {
	if m.locked == nil {
		return nil, nil
	}
	list, err := m.locked(ctx)
	if err != nil {
		return nil, err
	}
	var out []LockedVolume
	add := func(name, stack string) {
		if slices.ContainsFunc(out, func(v LockedVolume) bool { return v.Name == name }) {
			return
		}
		v := LockedVolume{Name: name, Stack: stack}
		if i := slices.IndexFunc(existing, func(e docker.Volume) bool { return e.Name == name }); i >= 0 {
			v.Project = existing[i].Stack
		}
		out = append(out, v)
	}
	var unread []string
	for _, st := range list {
		project, _, err := m.parse(ctx, st.Name, st.Compose, st.Env)
		if err != nil || project == nil {
			unread = append(unread, st.Name)
			continue
		}
		for key, v := range project.Volumes {
			// An external volume is not the stack's own, nor is one accepted as
			// another stack's.
			borrowed := slices.ContainsFunc(st.Accepted, func(a Acceptance) bool {
				return a.Setting == Setting{Setting: volumeNameSetting(key), Value: v.Name}
			})
			if !bool(v.External) && !borrowed {
				add(v.Name, st.Name)
			}
		}
	}
	// The file of these cannot be read: what Docker files under their name.
	for _, e := range existing {
		if slices.Contains(unread, e.Stack) {
			add(e.Name, e.Stack)
		}
	}
	return out, nil
}

func volumeNameSetting(key string) string { return "volumes." + key + ".name" }

// checkLockedVolume reports the use of a volume of another stack that is locked.
// The Owner can accept it.
func (c *checker) checkLockedVolume(setting, name string) (found bool) {
	i := slices.IndexFunc(c.pol.LockedVolumes, func(v LockedVolume) bool { return v.Name == name })
	if i < 0 || c.pol.LockedVolumes[i].Stack == c.project.Name {
		return false
	}
	owner := c.pol.LockedVolumes[i].Stack
	c.add(setting, name, verdict{level: Unsafe, volumeOf: owner,
		why: fmt.Sprintf("the volume %q belongs to the stack %q, whose unsafe settings the Owner accepted", name, owner)})
	return true
}
