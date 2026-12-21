//go:build !darwin && !linux && !windows

package slab

// Without a way to reserve address space, arrays go in the Go heap.
func reserve(n int) []byte { return nil }

func release([]byte) {}

func (m *mapping) commit(n int) bool { return true }
