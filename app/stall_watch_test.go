//go:build darwin || windows

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gonativeui/platform"
)

// The watchdog itself, without a window: the main thread "stuck" in a Build
// writes a report with the phase and the goroutines while it is stuck, and the
// stall's length once it is over; only the newest Keep reports stay.
func TestStallWatchWritesReports(t *testing.T) {
	sampled := make(chan string, 4)
	old := nativeSample
	nativeSample = func(p string) { sampled <- p }
	t.Cleanup(func() { nativeSample = old })

	dir := t.TempDir()
	for i := 0; i < 3; i++ { // older reports, beyond Keep
		os.WriteFile(filepath.Join(dir, "stall-20000101-00000"+string(rune('0'+i))+".000.log"), []byte("old"), 0o644)
	}
	got := make(chan StallReport, 4)
	s := newStallWatch(StallWatch{After: 100 * time.Millisecond, Dir: dir, Keep: 2, Report: func(r StallReport) { got <- r }}, "dev.test")
	defer s.close()

	s.present.Store(platform.Now() - int64(time.Second))
	s.mark(phaseBuild, 0)
	var r StallReport
	select {
	case r = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no report for a Build stuck past After")
	}
	if r.Kind != StallPhase || r.Phase != "build" || r.Path == "" {
		t.Fatalf("report %+v", r)
	}
	b, _ := os.ReadFile(r.Path)
	if txt := string(b); !strings.Contains(txt, "phase: build") || !strings.Contains(txt, "goroutine ") || !strings.Contains(txt, "TestStallWatchWritesReports") {
		t.Fatalf("the report lacks the phase or the stacks:\n%.400s", txt)
	}
	select {
	case p := <-sampled:
		if p != strings.TrimSuffix(r.Path, ".log")+"-sample.txt" {
			t.Errorf("sampled to %s", p)
		}
	case <-time.After(2 * time.Second):
		t.Error("no native sample was asked for")
	}

	// The main thread moves on, to a phase that may last: in a watched one the
	// rest of this test is a second stall, whose report the count of the files
	// kept at the end could meet written and not yet pruned.
	s.mark(phaseIdle, 0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ = os.ReadFile(r.Path)
		if strings.Contains(string(b), "resumed after ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the report never got the stall's length")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The next phase stalls and is reported before the first one's end arrives:
	// each end goes into its own report.
	first, second := filepath.Join(dir, "stall-29990101-000000.000.log"), filepath.Join(dir, "stall-29990101-000001.000.log")
	os.WriteFile(first, nil, 0o644)
	os.WriteFile(second, nil, 0o644)
	s.resumed <- stallEnd{first, 3 * time.Second}
	s.resumed <- stallEnd{second, 7 * time.Second}
	for path, want := range map[string]string{first: "\nresumed after 3.0s\n", second: "\nresumed after 7.0s\n"} {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if b, _ = os.ReadFile(path); string(b) == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s holds %q, want %q", filepath.Base(path), b, want)
			}
		}
		os.Remove(path)
	}
	logs, _ := filepath.Glob(filepath.Join(dir, "stall-*.log"))
	if len(logs) != 2 {
		t.Errorf("%d reports kept, want 2: %v", len(logs), logs)
	}
}
