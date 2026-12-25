// Package heaptrim fits Go's collector to an app with a window.
//
// Go collects when the heap has doubled and keeps what it freed for the next
// time, which suits a server. An app allocates in bursts (a conversation
// opens, pictures decode) and then draws frames that allocate nothing (D11):
// no further collection comes for two minutes, and even then the runtime
// keeps room for the heap to double again. Everything the burst touched stays
// in the process's footprint. Two things change that:
//
//   - Headroom is a number of bytes, not a percentage. The garbage allowed
//     between two collections is half the live heap, and at least 8 MB: a
//     small heap is collected less often than Go would, since a collection
//     has a fixed cost, and a big one may not double.
//   - Quiet memory goes back. A cleanup on an unreachable object runs after
//     every collection and (re)starts a timer. When it fires, no collection
//     has run for quiet, and if at least worth can come back, the heap is
//     collected and its free pages go back to the system at once. That is one
//     collection on background threads per burst, about 0.5 ms for 20 MB. An
//     app that does not allocate has no collections, so no timer: idle windows
//     stay at zero wakeups.
//
// GOGC in the environment, or an app that sets the percentage itself, keeps
// the first from doing anything.
package heaptrim

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"
)

const (
	quiet = 2 * time.Second
	worth = 4 << 20 // less is left alone: the pages would be faulted in again for nothing

	minHeadroom = 8 << 20
)

var start sync.Once

// Start fits the collector to the app, once per process. Call it when the
// first window is up: starting is not a burst to clean up after.
func Start() {
	start.Do(func() {
		percent := 100
		if os.Getenv("GOGC") != "" {
			percent = 0
		}
		watch(quiet, percent)
	})
}

type trimmer struct {
	quiet   time.Duration
	timer   *time.Timer
	percent int              // what GOGC is; 0: tune leaves it alone
	live    []metrics.Sample // tune's
	heap    []metrics.Sample // fire's
	trims   atomic.Int32     // for tests
}

const liveHeap = "/gc/heap/live:bytes" // what the last collection found in use

func watch(quiet time.Duration, percent int) *trimmer {
	t := &trimmer{quiet: quiet, percent: percent,
		live: []metrics.Sample{{Name: liveHeap}},
		heap: heapSamples()}
	t.timer = time.AfterFunc(time.Hour, t.fire)
	t.timer.Stop()
	t.collected()
	return t
}

// heapSamples are what reclaimable reads, in its order.
func heapSamples() []metrics.Sample {
	return []metrics.Sample{
		{Name: "/memory/classes/heap/free:bytes"},    // free, and not returned
		{Name: "/memory/classes/heap/objects:bytes"}, // in use, and garbage since the last collection
		{Name: liveHeap},
	}
}

// sentinel is not a tiny object, which could share its block with a
// reachable one and never be collected.
type sentinel struct {
	_ [2]*int
}

// collected runs once at the start and then after every collection: each call
// ends by making the object whose cleanup is the next, so no two overlap.
func (t *trimmer) collected() {
	t.tune()
	t.timer.Reset(t.quiet)
	runtime.AddCleanup(new(sentinel), (*trimmer).collected, t)
}

// tune sets GOGC for the heap the last collection found, when it is more than
// a tenth off: setting it stops the world for some 20 µs.
func (t *trimmer) tune() {
	if t.percent == 0 {
		return
	}
	metrics.Read(t.live)
	want := percentFor(t.live[0].Value.Uint64())
	if d := want - t.percent; -t.percent/10 <= d && d <= t.percent/10 {
		return
	}
	if old := debug.SetGCPercent(want); old != t.percent {
		debug.SetGCPercent(old) // the app set its own: it stays
		want = 0
	}
	t.percent = want
}

// percentFor is the GOGC that gives a heap of live bytes its headroom.
func percentFor(live uint64) int {
	live = max(live, 1<<20)
	return int(max(minHeadroom, live/2) * 100 / live)
}

// fire runs on the timer's goroutine when there has been no collection for
// quiet. The one it makes arms the timer again, which then finds nothing.
func (t *trimmer) fire() {
	if t.reclaimable() >= worth {
		t.trims.Add(1)
		debug.FreeOSMemory()
	}
}

// reclaimable is what a collection could return at most: the free pages, and
// all that was allocated since the last one, as if none of it were in use.
func (t *trimmer) reclaimable() uint64 {
	metrics.Read(t.heap)
	free, objects, live := t.heap[0].Value.Uint64(), t.heap[1].Value.Uint64(), t.heap[2].Value.Uint64()
	return free + max(objects, live) - live
}
