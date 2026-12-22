// Package slab holds large arrays without pointers outside the Go heap.
//
// The collector lets the heap grow by about as much as is live before it runs
// again. Storage a cache reserves in the heap therefore costs its size in
// garbage left lying, whether or not a byte of it was ever used. An Arena's
// arrays are not heap: each has address space of its own for the most it may
// hold, a page of it costs memory when it is first written, and an array
// never moves as it grows, so slices of it taken before stay valid.
package slab

import (
	"reflect"
	"unsafe"
)

// Arena owns arrays; Free releases them all. The zero value is ready for use,
// and a nil *Arena puts arrays in the Go heap, where growing one moves it and
// the collector frees it: for owners that nobody closes.
type Arena struct {
	maps []mapping
}

type mapping struct {
	mem []byte // the address space
	use int    // bytes of it that may be used (Windows commits them; elsewhere all)
}

// Extend gives s a capacity of at least n (exactly n when it had less),
// keeping its elements. limit is the most elements s is ever to hold: address
// space for that many is set aside the first time. s must be nil, or a slice
// Extend made that starts where it did then; one that append moved to the Go
// heap comes back. The elements past len(s) are zero only if they were never
// written.
func Extend[T any](a *Arena, s *[]T, n, limit int) {
	if cap(*s) >= n {
		return
	}
	old := *s
	var t T
	size := int(unsafe.Sizeof(t))
	if a != nil && size > 0 {
		if m := a.find(unsafe.Pointer(unsafe.SliceData(old))); m != nil && n*size <= len(m.mem) && m.commit(n*size) {
			*s = unsafe.Slice((*T)(unsafe.Pointer(&m.mem[0])), n)[:len(old)]
			return
		}
		if hasPointers(reflect.TypeFor[T]()) {
			panic("slab: elements with pointers") // the collector does not look here
		}
		if mem := reserve(max(n, limit) * size); mem != nil {
			a.maps = append(a.maps, mapping{mem: mem})
			if m := &a.maps[len(a.maps)-1]; m.commit(n * size) {
				*s = unsafe.Slice((*T)(unsafe.Pointer(&mem[0])), n)[:len(old)]
				copy(*s, old)
				return
			}
		}
	}
	*s = make([]T, len(old), n) // no arena, or the system refused
	copy(*s, old)
}

// Free gives the memory of every array back to the system: no slice of one may
// be used again.
func (a *Arena) Free() {
	for _, m := range a.maps {
		release(m.mem)
	}
	a.maps = nil
}

// find is the mapping that starts at p.
func (a *Arena) find(p unsafe.Pointer) *mapping {
	for i := range a.maps {
		if m := &a.maps[i]; unsafe.Pointer(&m.mem[0]) == p {
			return m
		}
	}
	return nil
}

func hasPointers(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return false
	case reflect.Array:
		return t.Len() > 0 && hasPointers(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if hasPointers(t.Field(i).Type) {
				return true
			}
		}
		return false
	}
	return true
}
