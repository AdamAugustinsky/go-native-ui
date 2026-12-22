package slab

import "syscall"

// advise asks for small pages: with transparent huge pages always on, the
// first byte written would cost 2 MiB.
func advise(mem []byte) { syscall.Madvise(mem, 15 /* MADV_NOHUGEPAGE */) }
