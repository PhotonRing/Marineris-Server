package sysinfo

import "path/filepath"

// Meter reads the host's figures each time it is asked, with counters of its
// own: a rate covers the time since its last reading, whatever a Sampler does.
// One reading at a time.
type Meter struct {
	Proc string // usually /proc

	prevCPU cpuTime
}

// Reading is what a Meter read; nil is what is not known.
type Reading struct {
	// CPUPercent is the busy share of all the processors since the last reading.
	// A first reading, or a counter that went down, gives none.
	CPUPercent *float64
	MemUsed    *uint64
	MemTotal   *uint64
}

func (m *Meter) Read() Reading {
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
	return r
}
