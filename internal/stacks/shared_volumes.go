package stacks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
)

// Two stacks can use one volume: because a file names it, or because a stack
// took the former name of another, under which Docker still files its volumes.
// Such a volume goes with neither, and a new stack does not open it by chance.

// KeptVolume is a volume that stays when a stack is deleted with its volumes.
type KeptVolume struct {
	Name string `json:"name"`
	// Stack is the one it stays for. Unread: its file cannot be read, so that
	// it may use the volume.
	Stack  string `json:"stack,omitempty"`
	Unread bool   `json:"unread,omitempty"`
	// Container is the one that uses it, when no stack does.
	Container string `json:"container,omitempty"`
}

// stackVolumes is what is known of the volumes of a stack, by final name.
type stackVolumes struct {
	stack string
	// used are those of its file and of the one last deployed: a stopped stack
	// has no container that tells Docker which ones it uses. True for its own,
	// false for those it only borrows (external).
	used map[string]bool
	// deployed are those of the file last deployed.
	deployed map[string]bool
	former   map[string]string // StoredStack.FormerVolumes
	unread   bool              // one of its files cannot be read
}

// storedStacks lists the stacks Marineris stores.
func (m *Manager) storedStacks(ctx context.Context) ([]StoredStack, error) {
	if m.stored == nil {
		return nil, nil
	}
	return m.stored(ctx)
}

func (m *Manager) volumesOf(ctx context.Context, st StoredStack) stackVolumes {
	out := stackVolumes{stack: st.Name, used: map[string]bool{}, deployed: map[string]bool{}, former: st.FormerVolumes}
	add := func(compose, env []byte, deployed bool) {
		project, _, err := m.parse(ctx, st.Name, compose, env)
		if err != nil || project == nil {
			out.unread = true
			return
		}
		for name, own := range volumesUsed(project) {
			out.used[name] = out.used[name] || own
			if deployed {
				out.deployed[name] = true
			}
		}
	}
	add(st.Compose, st.Env, false)
	switch compose, env, err := m.lastDeployed(st.Name); {
	case err == nil:
		add(compose, env, true)
	case !errors.Is(err, fs.ErrNotExist): // else it was never deployed
		out.unread = true
	}
	return out
}

// volumesUsed returns the volumes a file names: true for those it declares as
// its own.
func volumesUsed(project *types.Project) map[string]bool {
	out := map[string]bool{}
	for _, v := range project.Volumes {
		out[v.Name] = out[v.Name] || !bool(v.External)
	}
	return out
}

// volumesToRemove returns the volumes that go with a stack deleted with them,
// and those that stay for another one or for a container. Nothing is lost by a
// volume that stays: when in doubt, it does.
func (m *Manager) volumesToRemove(ctx context.Context, name string) (remove []string, kept []KeptVolume, err error) {
	list, err := m.storedStacks(ctx)
	if err != nil {
		return nil, nil, err
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range vols {
		if v.Stack == name && !v.System {
			remove = append(remove, v.Name)
		}
	}
	unnamed, err := m.unnamedVolumes(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	remove = append(remove, unnamed...)
	for _, st := range list {
		if st.Name == name {
			remove = append(remove, m.formerVolumesOf(ctx, st, vols)...)
		}
	}
	slices.Sort(remove)
	remove = slices.Compact(remove)
	if len(remove) == 0 {
		return nil, nil, nil
	}
	if kept, err = m.keptForOthers(ctx, name, list, remove); err != nil {
		return nil, nil, err
	}
	remove = slices.DeleteFunc(remove, func(v string) bool {
		return slices.ContainsFunc(kept, func(k KeptVolume) bool { return k.Name == v })
	})
	return remove, kept, nil
}

// keptForOthers returns those of the volumes of a stack that another one or a
// container of others uses, or may use.
func (m *Manager) keptForOthers(ctx context.Context, name string, list []StoredStack, volumes []string) ([]KeptVolume, error) {
	var others []stackVolumes
	for _, st := range list {
		if st.Name != name {
			others = append(others, m.volumesOf(ctx, st))
		}
	}
	held, err := m.volumesHeld(ctx, name, list)
	if err != nil {
		return nil, err
	}
	var kept []KeptVolume
	for _, v := range volumes {
		k, stays := keptFor(v, others)
		if h, found := held[v]; found && (!stays || k.Unread) {
			k, stays = h, true
		}
		if stays {
			kept = append(kept, k)
		}
	}
	return kept, nil
}

// keptFor tells which of the other stacks a volume stays for, if any.
func keptFor(volume string, others []stackVolumes) (KeptVolume, bool) {
	i := slices.IndexFunc(others, func(o stackVolumes) bool {
		_, used := o.used[volume]
		_, made := o.former[volume]
		return used || made
	})
	if i >= 0 {
		return KeptVolume{Name: volume, Stack: others[i].stack}, true
	}
	if i = slices.IndexFunc(others, func(o stackVolumes) bool { return o.unread }); i >= 0 {
		return KeptVolume{Name: volume, Stack: others[i].stack, Unread: true}, true
	}
	return KeptVolume{}, false
}

// volumesHeld returns the volumes that containers of others mount, running or
// not, holders included.
func (m *Manager) volumesHeld(ctx context.Context, name string, list []StoredStack) (map[string]KeptVolume, error) {
	res, err := m.engine.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	out := map[string]KeptVolume{}
	for _, c := range res.Items {
		project := c.Labels[api.ProjectLabel]
		if project == name {
			continue // goes down with the stack
		}
		k := KeptVolume{Container: strings.Join(c.Names, ", ")}
		if len(c.Names) > 0 {
			k.Container = strings.TrimPrefix(c.Names[0], "/")
		}
		if slices.ContainsFunc(list, func(st StoredStack) bool { return st.Name == project }) {
			k = KeptVolume{Stack: project}
		}
		for _, mt := range c.Mounts {
			if mt.Name != "" {
				k.Name = mt.Name
				out[mt.Name] = k
			}
		}
	}
	return out, nil
}

// VolumeOwners tells whose the volumes of the server are.
type VolumeOwners struct {
	// owners are the stacks that call a volume their own, or took it along when
	// they were renamed.
	owners map[string][]string
	// opened are the volumes each stack was already deployed with.
	opened map[string]map[string]bool
}

func (m *Manager) volumeOwners(ctx context.Context, existing []docker.Volume) (VolumeOwners, error) {
	out := VolumeOwners{owners: map[string][]string{}, opened: map[string]map[string]bool{}}
	list, err := m.storedStacks(ctx)
	if err != nil {
		return out, err
	}
	for _, st := range list {
		known := m.volumesOf(ctx, st)
		out.opened[st.Name] = known.deployed
		for _, v := range existing {
			made, recorded := known.former[v.Name]
			if known.used[v.Name] || recorded && made == v.Stack {
				out.owners[v.Name] = append(out.owners[v.Name], st.Name)
			}
		}
	}
	return out, nil
}

// checkVolumeOwner refuses a volume of another stack that this one would open
// only because Compose gives its own that name. A name written in the file, or
// an external volume, is a choice; and a stack that was already deployed with
// the volume keeps running.
func (c *checker) checkVolumeOwner(key string, v types.VolumeConfig) {
	name := c.project.Name
	if bool(v.External) || v.Name != name+"_"+key || c.pol.VolumeOwners.opened[name][v.Name] {
		return
	}
	owners := c.pol.VolumeOwners.owners[v.Name]
	i := slices.IndexFunc(owners, func(stack string) bool { return stack != name })
	if i < 0 {
		return
	}
	c.add(volumeNameSetting(key), v.Name, verdict{level: Refused, volumeOf: owners[i],
		why: fmt.Sprintf("the volume %q holds the data of the stack %q: call this one something else, or declare it with 'external: true' and 'name: %s' to share it", v.Name, owners[i], v.Name)})
}
