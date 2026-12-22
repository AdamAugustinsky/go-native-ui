//go:build darwin

package sysinfo

import "unsafe"

// ProcessUsage is what the kernel counts for a process, this one or another
// of the same user's.
type ProcessUsage struct {
	// Footprint and PeakFootprint are phys_footprint now and the most it has
	// ever been.
	Footprint, PeakFootprint uint64
	// CPUNs is user+system CPU time; Instructions and Cycles are what those
	// threads retired and spent.
	CPUNs                int64
	Instructions, Cycles uint64
	// Wakeups are the package-idle wakeups, InterruptWakeups all of them.
	Wakeups, InterruptWakeups uint64
}

// Places in rusageInfo.rest, the fields of rusage_info_v4 after
// ri_child_elapsed_abstime.
const (
	restPeakFootprint = 12
	restInstructions  = 13
	restCycles        = 14
)

// OfProcess reads the usage of process pid; ok is false when it is gone or
// not the user's.
func OfProcess(pid int) (u ProcessUsage, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	if fnRusage == 0 {
		return u, false
	}
	other := new(rusageInfo)
	if fr.Call3(fnRusage, uintptr(pid), 4 /* RUSAGE_INFO_V4 */, uintptr(unsafe.Pointer(other))) != 0 {
		return u, false
	}
	return ProcessUsage{
		Footprint: other.physFootprint, PeakFootprint: other.rest[restPeakFootprint],
		CPUNs:        absToNs(other.userTime + other.systemTime),
		Instructions: other.rest[restInstructions], Cycles: other.rest[restCycles],
		Wakeups: other.pkgIdleWkups, InterruptWakeups: other.interruptWkups,
	}, true
}
