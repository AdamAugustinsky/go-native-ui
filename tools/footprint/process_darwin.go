package main

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"gonativeui/internal/sysinfo"
)

// finish reads what the whole run cost.
func (r *result) finish() error {
	u, ok := sysinfo.OfProcess(r.pid)
	if !ok {
		return errors.New("the app is gone")
	}
	r.Peak, r.CPUms = u.PeakFootprint, float64(u.CPUNs)/1e6
	return nil
}

func footprintOf(pid int) uint64 {
	u, _ := sysinfo.OfProcess(pid)
	return u.Footprint
}

// webKitHelpers are the WebKit processes there are now. launchd starts them,
// so nothing ties them to the app: those that appear during a run are taken
// for its own, which is wrong if another app opens a web view meanwhile.
func webKitHelpers() map[int]bool {
	out, _ := exec.Command("/usr/bin/pgrep", "-U", "", "-f", "com.apple.WebKit").Output()
	m := map[int]bool{}
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			m[n] = true
		}
	}
	return m
}
