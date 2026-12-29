package sysinfo

import (
	"path/filepath"
	"time"
)

// Meter reads the host's figures each time it is asked, with counters of its
// own: a rate covers the time since its last reading, whatever a Sampler does.
// One reading at a time.
type Meter struct {
	Proc    string // usually /proc
	NetDev  string // host /proc/1/net/dev bind mount, optional
	DataDir string // the data directory, whose disk is measured
	// DisksDir holds a folder of each other disk to follow, under its name;
	// optional.
	DisksDir string

	// Statfs gives the size of the filesystem at path and what is used on it, 0
	// when it cannot be read; the system's answer when nil, as but in the tests.
	Statfs func(path string) (total, used uint64)

	data  *probe // nil until the first reading
	disks []*probe

	prevCPU cpuTime
	prevNet netCount
}

// Reading is what a Meter read; nil is what is not known.
type Reading struct {
	// CPUPercent is the busy share of all the processors since the last reading.
	// A first reading, or a counter that went down, gives none.
	CPUPercent *float64
	MemUsed    *uint64
	MemTotal   *uint64
	// NetIn and NetOut are in bytes per second since the last reading, and
	// missing in the same cases as CPUPercent.
	NetIn  *float64
	NetOut *float64
	// NetHost: the network figures are the host's, not this container's alone.
	NetHost bool
	// Data is the disk of the data directory.
	Data Space
	// Disks are the others, by name: always the same, answering or not.
	Disks []Disk
}

// netCount is what the network has carried up to a reading.
type netCount struct {
	at     time.Time // zero when nothing was read
	rx, tx uint64
	host   bool
}

// Read reads everything, as of the time given.
func (m *Meter) Read(at time.Time) Reading {
	var r Reading
	cpu, _ := readCPU(filepath.Join(m.Proc, "stat"))
	if prev := m.prevCPU; prev.total > 0 && cpu.total > prev.total && cpu.idle >= prev.idle {
		busy := cpu.busySince(prev)
		r.CPUPercent = &busy
	}
	m.prevCPU = cpu
	if total, used := readMem(filepath.Join(m.Proc, "meminfo")); total > 0 {
		r.MemTotal, r.MemUsed = &total, &used
	}
	r.NetIn, r.NetOut, r.NetHost = m.readNetRates(at)
	r.Data, r.Disks = m.readDisks()
	return r
}

func (m *Meter) readNetRates(at time.Time) (in, out *float64, isHost bool) {
	path, isHost := netCounters(m.Proc, m.NetDev)
	prev := m.prevNet
	m.prevNet = netCount{}
	rx, tx, ok := readNet(path)
	if !ok {
		return nil, nil, isHost
	}
	m.prevNet = netCount{at: at, rx: rx, tx: tx, host: isHost}
	secs := at.Sub(prev.at).Seconds()
	// One counter that went down means that both started again.
	if prev.at.IsZero() || prev.host != isHost || secs <= 0 || rx < prev.rx || tx < prev.tx {
		return nil, nil, isHost
	}
	i, o := float64(rx-prev.rx)/secs, float64(tx-prev.tx)/secs
	return &i, &o, isHost
}
