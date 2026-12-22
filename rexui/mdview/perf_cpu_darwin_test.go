//go:build darwin

package mdview_test

import "syscall"

// cpuNs is the process's CPU time, all threads.
func cpuNs() int64 {
	var ru syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return ru.Utime.Nano() + ru.Stime.Nano()
}
