package stacks

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
)

// Docker never changes a volume: once created, it keeps its driver and options
// whatever the file says later. Compose tells by a prompt, which has no one to
// answer here, and only for the volumes it filed under the stack's present name.
// Marineris therefore compares by itself, at each reading: nothing is stored.

// DeclaredVolume is a volume that a file declares as its own, next to the one
// Docker has. It holds no option: they can hold a password.
type DeclaredVolume struct {
	// Key is its name in the file, Name its name in Docker.
	Key, Name string
	// Exists: Docker has it. Without it, there is nothing to compare.
	Exists bool
	// Differs: its driver or its options are not those of the file.
	Differs bool
	// Is is the kind of Network share of Docker's volume, "" for an ordinary one:
	// it decides what may be done with it. Wants is that of the file.
	Is, Wants ShareKind
}

// DeclaredVolumes compares the volumes a file declares, by order of their names in
// it, with those of Docker. External ones are left out. It is an error when the file
// cannot be read, or when Docker does not answer: then nothing is known.
func (m *Manager) DeclaredVolumes(ctx context.Context, name string, composeYAML, env []byte) ([]DeclaredVolume, error) {
	project, _, err := m.parse(ctx, name, composeYAML, env)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, errors.New("the compose file cannot be read")
	}
	var out []DeclaredVolume
	for _, key := range slices.Sorted(maps.Keys(project.Volumes)) {
		if v := project.Volumes[key]; !bool(v.External) {
			out = append(out, DeclaredVolume{Key: key, Name: v.Name, Wants: shareOfDriver(v.Driver, v.DriverOpts)})
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	existing, err := m.docker.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		d := &out[i]
		at := slices.IndexFunc(existing, func(v docker.Volume) bool { return v.Name == d.Name })
		if at < 0 {
			continue
		}
		has, said := existing[at], project.Volumes[d.Key]
		d.Exists, d.Is = true, shareOfDriver(has.Driver, has.Options)
		d.Differs = driverName(has.Driver) != driverName(said.Driver) || !sameOptions(has.Options, said.DriverOpts)
	}
	// Two keys can name one volume: being as one of them says is all it can do.
	asSaid := map[string]bool{}
	for _, d := range out {
		asSaid[d.Name] = asSaid[d.Name] || !d.Differs
	}
	for i := range out {
		out[i].Differs = out[i].Differs && !asSaid[out[i].Name]
	}
	return out, nil
}

// shareOfDriver is ShareOf for a volume of any driver: only Docker's own mounts
// what the options say.
func shareOfDriver(driver string, options map[string]string) ShareKind {
	if driverName(driver) != "local" {
		return ""
	}
	return ShareOf(options)
}

// driverName writes a driver as Docker reports it: "local" for none, and a plugin
// with its tag.
func driverName(driver string) string {
	if driver == "" {
		return "local"
	}
	return strings.TrimSuffix(driver, ":latest")
}

func sameOptions(a, b map[string]string) bool {
	return maps.Equal(a, b) ||
		len(a) == len(b) && slices.Equal(optionsInOrder(a), optionsInOrder(b))
}

// optionsInOrder writes options so that two that mean the same are equal: the
// order of the list "o" does not count, but between options of the same setting,
// of which the last one wins.
func optionsInOrder(options map[string]string) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(options)) {
		value := options[key]
		if key != "o" || strings.Contains(value, `\`) { // a comma can be part of a path
			out = append(out, key, value)
			continue
		}
		// A password can hold commas: it is compared whole, apart from the list.
		masked, passwords := maskOption(options, key, value)
		list := slices.DeleteFunc(strings.Split(masked, ","), func(option string) bool { return option == "" })
		slices.SortStableFunc(list, func(a, b string) int { return strings.Compare(settingOf(a), settingOf(b)) })
		out = append(append(out, key), list...)
		for _, p := range passwords {
			out = append(out, p.whole)
		}
	}
	return out
}

// settingOf names what a mount option sets: "ro" and "rw" set the same.
func settingOf(option string) string {
	name, _, _ := strings.Cut(option, "=")
	switch name {
	case "rw":
		return "ro"
	case "nfsvers":
		return "vers"
	}
	return strings.TrimPrefix(name, "no")
}
