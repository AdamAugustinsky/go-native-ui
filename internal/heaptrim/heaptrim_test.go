package heaptrim

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"

	"gonativeui/internal/sysinfo"
)

var keep [][]byte

// burst does what opening something big does: it leaves live MB in use and
// four times as much garbage, in objects of many sizes.
func burst(live int) {
	keep = nil
	for n := 0; n < live<<20; {
		size := 100 << (len(keep) % 10)
		for range 4 {
			g := make([]byte, size)
			g[0], g[size-1] = 1, 1
		}
		b := make([]byte, size)
		for i := range b {
			b[i] = 1
		}
		keep, n = append(keep, b), n+size
	}
}

// tr is the tests' one trimmer: a watch has no end, and a second one would
// trim before the first noticed.
var tr = watch(100*time.Millisecond, 0)

// probe measures what is left to give back, with samples of its own: tr's
// belong to its timer.
var probe = &trimmer{heap: heapSamples()}

// TestTrimsAfterABurst: what a burst leaves behind goes back once it is
// quiet, once, and nothing runs after that.
func TestTrimsAfterABurst(t *testing.T) {
	before := tr.trims.Load()
	burst(20)
	// On a slow machine the burst itself has quiet stretches, each with a trim
	// of its own. What came after the burst is at most one.
	n := tr.trims.Load()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	footprint := sysinfo.Read().Footprint
	for end := time.Now().Add(10 * time.Second); tr.trims.Load() == before || probe.reclaimable() >= worth; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d trims within 10 s of a burst, %d MB still to give back", tr.trims.Load()-before, probe.reclaimable()>>20)
		}
	}
	t.Logf("held %d MB, in use after the trim %d; footprint %d -> %d MB", (m.HeapSys-m.HeapReleased)>>20, inUse()>>20, footprint>>20, sysinfo.Read().Footprint>>20)
	time.Sleep(300 * time.Millisecond) // the trim's own collection arms the timer once more
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	time.Sleep(500 * time.Millisecond)
	runtime.ReadMemStats(&b)
	if got := tr.trims.Load() - n; got > 1 || a.NumGC != b.NumGC {
		t.Errorf("%d trims after the burst and %d collections while quiet; want at most 1 and 0", got, b.NumGC-a.NumGC)
	}
	runtime.KeepAlive(keep)
}

func inUse() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse
}

// TestLeavesASmallHeapAlone: a collection that leaves little to give back is
// not followed by a trim.
func TestLeavesASmallHeapAlone(t *testing.T) {
	keep = nil
	debug.FreeOSMemory()
	time.Sleep(250 * time.Millisecond)
	n := tr.trims.Load()
	runtime.GC()
	time.Sleep(400 * time.Millisecond)
	if got := tr.trims.Load() - n; got != 0 {
		t.Errorf("%d trims of a heap that has nothing to give back", got)
	}
}

// TestHeadroom: GOGC follows the live heap, and one the app sets stays.
func TestHeadroom(t *testing.T) {
	for live, want := range map[uint64]int{0: 800, 2 << 20: 400, 8 << 20: 100, 16 << 20: 50, 100 << 20: 50} {
		if got := percentFor(live); got != want {
			t.Errorf("percentFor(%d MB) = %d, want %d", live>>20, got, want)
		}
	}
	old := debug.SetGCPercent(100)
	defer debug.SetGCPercent(old)
	keep = nil
	burst(20)
	runtime.GC()
	tu := &trimmer{percent: 100, live: []metrics.Sample{{Name: liveHeap}}}
	tu.tune()
	if tu.percent >= 100 || tu.percent < 50 {
		t.Errorf("GOGC is %d for a heap of about 25 MB", tu.percent)
	}
	debug.SetGCPercent(77)
	keep = nil
	runtime.GC()
	tu.tune()
	if got := debug.SetGCPercent(77); got != 77 || tu.percent != 0 {
		t.Errorf("the app's GOGC of 77 became %d (tuning: %d)", got, tu.percent)
	}
}

// BenchmarkTrim is what a trim costs with 20 MB in use.
func BenchmarkTrim(b *testing.B) {
	burst(20)
	for b.Loop() {
		runtime.GC()
	}
	runtime.KeepAlive(keep)
}
