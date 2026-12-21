//go:build darwin || linux

package slab

import "syscall"

// reserve maps n bytes of private memory, which cost nothing until written;
// nil if the system refuses.
func reserve(n int) []byte {
	mem, err := syscall.Mmap(-1, 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE|syscall.MAP_NORESERVE)
	if err != nil {
		return nil
	}
	advise(mem)
	return mem
}

func release(mem []byte) { syscall.Munmap(mem) }

func (m *mapping) commit(n int) bool { return true }
