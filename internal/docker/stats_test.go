package docker

import (
	"errors"
	"testing"
)

func TestWhatAContainerUsesIsRead(t *testing.T) {
	const cpu = `"cpu_stats": {"cpu_usage": {"total_usage": 5000}, "system_cpu_usage": 90000}`
	for what, c := range map[string]struct {
		body string
		want Usage
	}{
		"cgroup v2": {
			`{` + cpu + `, "memory_stats": {"usage": 1000, "limit": 4000, "stats": {"inactive_file": 300, "file": 700}}}`,
			Usage{CPU: 5000, SystemCPU: 90000, Memory: 700, MemoryLimit: 4000},
		},
		// Where both names are there, inactive_file is that of the group alone.
		"cgroup v1": {
			`{` + cpu + `, "memory_stats": {"usage": 1000, "limit": 4000, "stats": {"inactive_file": 10, "total_inactive_file": 400, "cache": 700}}}`,
			Usage{CPU: 5000, SystemCPU: 90000, Memory: 600, MemoryLimit: 4000},
		},
		"no detail of the memory": {
			`{` + cpu + `, "memory_stats": {"usage": 1000, "limit": 4000}}`,
			Usage{CPU: 5000, SystemCPU: 90000, Memory: 1000, MemoryLimit: 4000},
		},
		"a file cache above what is used": {
			`{` + cpu + `, "memory_stats": {"usage": 1000, "limit": 4000, "stats": {"inactive_file": 1001}}}`,
			Usage{CPU: 5000, SystemCPU: 90000, Memory: 1000, MemoryLimit: 4000},
		},
		// As on a Raspberry Pi, unless its owner turns it on.
		"a kernel that does not count the memory": {
			`{` + cpu + `, "memory_stats": {}}`,
			Usage{CPU: 5000, SystemCPU: 90000},
		},
	} {
		got, err := daemon(t, map[string]string{"/containers/f00d/stats": c.body}).Usage(t.Context(), "f00d")
		if err != nil || got != c.want {
			t.Errorf("%s: %+v %v, want %+v", what, got, err, c.want)
		}
	}
}

// Docker answers for a stopped container, with zeros.
func TestAStoppedContainerHasNoUsage(t *testing.T) {
	c := daemon(t, map[string]string{"/stats": `{"read": "0001-01-01T00:00:00Z", "cpu_stats": {"cpu_usage": {"total_usage": 0}}, "memory_stats": {}}`})
	if got, err := c.Usage(t.Context(), "f00d"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("%+v %v", got, err)
	}
}
