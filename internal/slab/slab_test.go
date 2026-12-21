package slab

import (
	"runtime"
	"testing"
	"unsafe"
)

type rec struct {
	a uint32
	b float64
	c [3]uint16
}

func TestExtend(t *testing.T) {
	for name, a := range map[string]*Arena{"arena": new(Arena), "heap": nil} {
		t.Run(name, func(t *testing.T) {
			var s []rec
			Extend(a, &s, 10, 100_000)
			if len(s) != 0 || cap(s) != 10 {
				t.Fatalf("len %d cap %d", len(s), cap(s))
			}
			base := unsafe.SliceData(s)
			for i := range 10 {
				s = append(s, rec{a: uint32(i), b: float64(i), c: [3]uint16{uint16(i)}})
			}
			view := s[3:5:5]
			Extend(a, &s, 5, 100_000) // less than it has: nothing
			Extend(a, &s, 90_000, 100_000)
			if len(s) != 10 || cap(s) != 90_000 {
				t.Fatalf("len %d cap %d", len(s), cap(s))
			}
			if a != nil && unsafe.SliceData(s) != base {
				t.Error("growing within the limit moved the array")
			}
			s = s[:cap(s)]
			s[len(s)-1].a = 7
			if s[9] != (rec{9, 9, [3]uint16{9}}) || s[len(s)-2] != (rec{}) || view[1].a != 4 {
				t.Errorf("contents: %v %v %v", s[9], s[len(s)-2], view)
			}
			// Past the limit, and back from the Go heap: it moves, and keeps
			// what it holds.
			Extend(a, &s, 200_000, 100_000)
			s = append(s[:200_000], rec{a: 5})
			Extend(a, &s, 300_000, 300_000)
			if len(s) != 200_001 || s[9].a != 9 || s[89_999].a != 7 || s[200_000].a != 5 {
				t.Errorf("after moving: len %d, %v %v %v", len(s), s[9], s[89_999], s[200_000])
			}
			if a != nil {
				a.Free()
				a.Free()
			}
		})
	}
}

// TestReservedCostsNothing: 256 MiB reserved is no Go heap, and an array grown
// within its limit allocates nothing.
func TestReservedCostsNothing(t *testing.T) {
	var a Arena
	defer a.Free()
	var s []uint32
	Extend(&a, &s, 1<<20, 64<<20)
	n := 1 << 20
	if got := testing.AllocsPerRun(5, func() { n *= 2; Extend(&a, &s, n, 64<<20) }); got != 0 {
		t.Errorf("growing allocated %v times", got)
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if runtime.GOOS != "windows" && m.HeapSys > 64<<20 {
		t.Errorf("Go heap of %d MiB", m.HeapSys>>20)
	}
}

func TestPointersRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a slab of strings was made")
		}
	}()
	var a Arena
	defer a.Free()
	var s []struct {
		n int
		s string
	}
	Extend(&a, &s, 1, 1)
}
