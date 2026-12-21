package slab

import (
	"syscall"
	"unsafe"
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	virtualAlloc = kernel32.NewProc("VirtualAlloc")
	virtualFree  = kernel32.NewProc("VirtualFree")
)

const (
	memCommit     = 0x1000
	memReserve    = 0x2000
	memRelease    = 0x8000
	pageReadWrite = 4
)

// reserve sets n bytes of address space aside; nil if the system refuses.
func reserve(n int) []byte {
	r, _, _ := virtualAlloc.Call(0, uintptr(n), memReserve, pageReadWrite)
	if r == 0 {
		return nil
	}
	// An address outside the Go heap, not a pointer the garbage collector knows.
	return unsafe.Slice(*(**byte)(unsafe.Pointer(&r)), n)
}

func release(mem []byte) {
	virtualFree.Call(uintptr(unsafe.Pointer(&mem[0])), 0, memRelease)
}

// commit makes the first n bytes usable: they count against the system's
// commit limit from now on, and cost memory when written.
func (m *mapping) commit(n int) bool {
	if n <= m.use {
		return true
	}
	if r, _, _ := virtualAlloc.Call(uintptr(unsafe.Pointer(&m.mem[0])), uintptr(n), memCommit, pageReadWrite); r == 0 {
		return false
	}
	m.use = n
	return true
}
