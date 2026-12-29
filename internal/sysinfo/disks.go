package sysinfo

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// diskLimit is how long the disks have to answer: a network disk may hang.
const diskLimit = 2 * time.Second

// Space is the size of a disk and what is used on it, in bytes; nil when it did
// not answer in time.
type Space struct{ Used, Total *uint64 }

// Disk is one of the other disks to follow.
type Disk struct {
	Name string
	Space
	// WithData: its folder is on the same filesystem as the data, as when the
	// disk was not mounted on the host and Docker made the folder. Not measured.
	WithData bool
}

// probe asks one disk for its space, once at a time.
type probe struct {
	name     string
	path     string
	withData bool
	busy     chan struct{} // holds one while the disk is asked
}

func newProbe(name, path string, withData bool) *probe {
	return &probe{name: name, path: path, withData: withData, busy: make(chan struct{}, 1)}
}

// ask gives a channel with the answer. It is closed, without one, while an
// earlier question waits.
func (p *probe) ask(statfs func(path string) (total, used uint64)) <-chan Space {
	answer := make(chan Space, 1)
	select {
	case p.busy <- struct{}{}:
	default:
		close(answer)
		return answer
	}
	go func() {
		var s Space
		if total, used := statfs(p.path); total > 0 {
			s = Space{Used: &used, Total: &total}
		}
		<-p.busy
		answer <- s
	}()
	return answer
}

// findDisks finds what to measure, once: a container sees no disk mounted after
// its start. It lists DisksDir, never the folder of a disk.
func (m *Meter) findDisks() {
	if m.data != nil {
		return
	}
	m.data = newProbe("", m.DataDir, false)
	if m.DisksDir == "" {
		return
	}
	entries, err := os.ReadDir(m.DisksDir)
	if err != nil { // there is none
		return
	}
	// Two subvolumes of one filesystem have different devices for stat, and the
	// same one here. Nor does reading this wait for a disk.
	mounts, _ := os.ReadFile(filepath.Join(m.Proc, "self", "mountinfo"))
	device := deviceOf(string(mounts), m.DataDir)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(m.DisksDir, e.Name())
		m.disks = append(m.disks, newProbe(e.Name(), path, device != "" && deviceOf(string(mounts), path) == device))
	}
}

// readDisks asks every disk at the same time.
func (m *Meter) readDisks() (data Space, others []Disk) {
	m.findDisks()
	statfs := m.statfs
	if statfs == nil {
		statfs = readDisk
	}
	over := time.NewTimer(diskLimit)
	defer over.Stop()
	timeIsUp := false
	wait := func(answer <-chan Space) Space {
		if timeIsUp {
			select {
			case s := <-answer:
				return s
			default:
				return Space{}
			}
		}
		select {
		case s := <-answer:
			return s
		case <-over.C:
			timeIsUp = true
			return Space{}
		}
	}
	answers := make([]<-chan Space, len(m.disks))
	ofData := m.data.ask(statfs)
	for i, p := range m.disks {
		if !p.withData {
			answers[i] = p.ask(statfs)
		}
	}
	data = wait(ofData)
	for i, p := range m.disks {
		d := Disk{Name: p.name, WithData: p.withData}
		if !p.withData {
			d.Space = wait(answers[i])
		}
		others = append(others, d)
	}
	return data, others
}

// deviceOf is the device, as "major:minor", of the filesystem that holds path,
// from what /proc/self/mountinfo says; "" when it does not.
func deviceOf(mountinfo, path string) string {
	device, longest := "", 0
	for _, line := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		at := strings.TrimSuffix(unescape.Replace(f[4]), "/")
		// The last of the mounts at one place hides the others.
		if (path == at || strings.HasPrefix(path, at+"/")) && len(at) >= longest {
			device, longest = f[2], len(at)
		}
	}
	return device
}

// unescape undoes how the kernel writes the paths of mountinfo.
var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
