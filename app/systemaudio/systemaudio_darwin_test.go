//go:build darwin

package systemaudio

import (
	"slices"
	"testing"
	"unsafe"
)

// The AudioBufferList layout the I/O proc reads, built by hand: a count
// padded to 8 bytes, then {channels, bytes, data} of 16 bytes each.
func TestAudioBufferLayout(t *testing.T) {
	mic := []float32{9, 9}
	tap := []float32{0.5, -0.5, 0.25, -0.25}
	list := make([]uint64, 1+2*3)
	list[0] = 3
	put := func(i int, channels uint32, data []float32) {
		w := list[1+2*i:]
		w[0] = uint64(channels) | uint64(len(data)*4)<<32
		if len(data) > 0 {
			w[1] = uint64(uintptr(unsafe.Pointer(&data[0])))
		}
	}
	put(0, 1, mic)
	put(1, 2, nil) // a stream with no data
	put(2, 2, tap)
	base := unsafe.Pointer(&list[0])
	got, ch := audioBuffer(base, 2)
	if ch != 2 || !slices.Equal(got, tap) {
		t.Fatalf("tap: %v (%d channels)", got, ch)
	}
	if got, ch := audioBuffer(base, 1); got != nil || ch != 2 {
		t.Fatalf("empty stream: %v (%d channels)", got, ch)
	}
	if got, _ := audioBuffer(base, 0); !slices.Equal(got, mic) {
		t.Fatalf("first stream: %v", got)
	}
	if fourcc("glob") != 0x676c6f62 {
		t.Fatal("fourcc")
	}
}

// Supported only looks up symbols and classes; it builds no capture and asks
// for nothing.
func TestSupportedIsStable(t *testing.T) {
	a := Supported()
	if Supported() != a {
		t.Fatal("Supported changed")
	}
	t.Logf("process taps on this macOS: %v", a)
}
