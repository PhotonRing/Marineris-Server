package docker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ErrNotRunning is what Usage gives for a container that does not run.
var ErrNotRunning = errors.New("docker: the container is not running")

// Usage is what a container has used up to now, as Docker counts it.
type Usage struct {
	At time.Time // when Docker counted
	// CPU is the processor time of the container since its start, and SystemCPU
	// that of the whole server, every processor included, in the same unit.
	CPU, SystemCPU uint64
	// Memory is in bytes, without the file cache that the kernel can take back:
	// the figure of `docker stats`. It is 0 when the kernel does not count it.
	Memory uint64
	// MemoryLimit is the server's memory for a container without a limit.
	MemoryLimit uint64
	// HasNetwork: Docker gives figures, those of the other container for one
	// in its namespace. NetIn and NetOut are
	// the bytes that went through all its networks since its start.
	HasNetwork    bool
	NetIn, NetOut uint64
}

// Usage asks what a running container uses, once: it answers at once, without
// the second that Docker takes to work out a percentage by itself.
func (c *Client) Usage(ctx context.Context, id string) (Usage, error) {
	if err := checkRef(id); err != nil {
		return Usage{}, err
	}
	res, err := c.api.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return Usage{}, err
	}
	defer res.Body.Close()
	var s container.StatsResponse
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return Usage{}, err
	}
	if s.CPUStats.SystemUsage == 0 {
		return Usage{}, ErrNotRunning
	}
	u := Usage{
		At:          s.Read,
		CPU:         s.CPUStats.CPUUsage.TotalUsage,
		SystemCPU:   s.CPUStats.SystemUsage,
		Memory:      memoryUsed(s.MemoryStats),
		MemoryLimit: s.MemoryStats.Limit,
		HasNetwork:  len(s.Networks) > 0,
	}
	for _, n := range s.Networks {
		u.NetIn += n.RxBytes
		u.NetOut += n.TxBytes
	}
	return u, nil
}

// memoryUsed takes the inactive file cache off, as the docker command does.
func memoryUsed(m container.MemoryStats) uint64 {
	inactive, ok := m.Stats["total_inactive_file"] // cgroup v1
	if !ok {
		inactive = m.Stats["inactive_file"] // cgroup v2
	}
	if inactive >= m.Usage {
		return m.Usage
	}
	return m.Usage - inactive
}
