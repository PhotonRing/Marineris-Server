package sysinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// newDisks is a Meter of a data folder and these other disks, given with the
// device each is on; the data's is 0:1. Its counters are missing.
func newDisks(t *testing.T, disks map[string]string) *Meter {
	t.Helper()
	root := t.TempDir()
	m := &Meter{Proc: filepath.Join(root, "proc"), DataDir: filepath.Join(root, "data", "marineris"), DisksDir: filepath.Join(root, "disks")}
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mounts := []string{"1 0 0:9 / / ro - overlay overlay rw", fmt.Sprintf("2 1 0:1 /a %s rw - btrfs /dev/sda rw", filepath.Join(root, "data"))}
	for name, device := range disks {
		path := filepath.Join(m.DisksDir, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		mounts = append(mounts, fmt.Sprintf("3 1 %s /b %s ro master:1 - ext4 /dev/sdb rw", device, strings.ReplaceAll(path, " ", `\040`)))
	}
	write(t, m.Proc, "self/mountinfo", strings.Join(mounts, "\n")+"\n")
	return m
}

// sizes makes the Meter read these sizes, by the name of the folder, instead of
// the real ones; 1 is used on each.
func sizes(m *Meter, total map[string]uint64) {
	m.statfs = func(path string) (uint64, uint64) { return total[filepath.Base(path)], 1 }
}

// written is the disks of a reading, that of the data first.
func written(r Reading) string {
	out := []string{"data " + writtenSpace(r.Data)}
	for _, d := range r.Disks {
		if d.WithData {
			out = append(out, d.Name+" with the data")
			if d.Used != nil || d.Total != nil {
				out = append(out, "but measured")
			}
			continue
		}
		out = append(out, d.Name+" "+writtenSpace(d.Space))
	}
	return strings.Join(out, ", ")
}

func writtenSpace(s Space) string {
	if s.Used == nil || s.Total == nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", *s.Used, *s.Total)
}

func TestTheOtherDisks(t *testing.T) {
	m := newDisks(t, map[string]string{"films": "8:17", "not mounted": "0:1", "my backups": "8:33"})
	write(t, m.DisksDir, "a file", "")
	sizes(m, map[string]uint64{"marineris": 100, "films": 200, "my backups": 300, "not mounted": 100})
	const want = "data 1/100, films 1/200, my backups 1/300, not mounted with the data"
	if got := written(m.Read(time.Now())); got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// They are found at start.
	if err := os.Mkdir(filepath.Join(m.DisksDir, "later"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := written(m.Read(time.Now())); got != want {
		t.Errorf("later: %s, want %s", got, want)
	}
}

// The size is asked of the system, for a folder that cannot be listed.
func TestTheSizeOfADiskWhoseFolderIsClosed(t *testing.T) {
	m := newDisks(t, map[string]string{"films": "8:17"})
	if err := os.Chmod(filepath.Join(m.DisksDir, "films"), 0); err != nil {
		t.Fatal(err)
	}
	r := m.Read(time.Now())
	if len(r.Disks) != 1 || r.Disks[0].Total == nil || *r.Disks[0].Total == 0 || *r.Disks[0].Used > *r.Disks[0].Total {
		t.Errorf("%s", written(r))
	}
}

func TestNoOtherDisk(t *testing.T) {
	m := newDisks(t, nil)
	sizes(m, map[string]uint64{"marineris": 100})
	if got := written(m.Read(time.Now())); got != "data 1/100" {
		t.Error(got)
	}
}

func TestADiskThatHangs(t *testing.T) {
	for _, hangs := range []string{"nas", "marineris"} {
		t.Run(hangs, func(t *testing.T) {
			m := newDisks(t, map[string]string{"films": "8:17", "nas": "0:50"})
			synctest.Test(t, func(t *testing.T) {
				var asked atomic.Int64
				answer := make(chan struct{})
				m.statfs = func(path string) (uint64, uint64) {
					if filepath.Base(path) == hangs {
						asked.Add(1)
						<-answer
					}
					return 200, 1
				}
				gap := strings.NewReplacer(map[string]string{"nas": "nas 1/200", "marineris": "data 1/200"}[hangs], map[string]string{"nas": "nas -", "marineris": "data -"}[hangs])
				const all = "data 1/200, films 1/200, nas 1/200"
				for i := range 4 {
					start := time.Now()
					if got := written(m.Read(start)); got != gap.Replace(all) {
						t.Errorf("reading %d: %s", i, got)
					}
					if took := time.Since(start); took > 2*time.Second || i > 0 && took > 0 {
						t.Errorf("reading %d took %s", i, took)
					}
					time.Sleep(10 * time.Second)
				}
				if asked.Load() != 1 {
					t.Errorf("asked %d times while it hangs", asked.Load())
				}
				close(answer) // what it says at last is about a time that has passed
				synctest.Wait()
				if got := written(m.Read(time.Now())); got != all || asked.Load() != 2 {
					t.Errorf("once it answers: %s, asked %d times", got, asked.Load())
				}
			})
		})
	}
}
