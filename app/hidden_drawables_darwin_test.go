//go:build darwin

package app

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gonativeui/platform"
	"gonativeui/ui"
)

// A window hidden while it animates gives back its drawables, as an idle one
// does: its display link never pauses (a hidden window gets no ticks, or its
// link is replaced), which is what an idle window's trim waits for. Shown
// again, it draws. One whose content goes on asking for frames while hidden
// draws a few a second, not as many as the GPU can. The child process counts
// its own drawables with vmmap.
func TestHiddenWindowGivesBackDrawables(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), nestedChild+"=hidden-drawables")
	out, err := cmd.CombinedOutput()
	s := string(out)
	if i := strings.Index(s, "SKIP:"); i >= 0 {
		t.Skip(strings.TrimSpace(s[i+5:]))
	}
	if err != nil || strings.Contains(s, "FAIL: ") || !strings.Contains(s, "hidden: done") {
		t.Fatalf("the child (%v):\n%s", err, s)
	}
	t.Log(strings.TrimSpace(s))
}

// alwaysAnimating asks for every frame while it shows, and hidden too if it
// is stubborn.
type alwaysAnimating struct {
	a        *App
	frames   atomic.Int32
	stubborn atomic.Bool
}

func (b *alwaysAnimating) Init(a *App) error { b.a = a; return nil }
func (b *alwaysAnimating) Build(c *ui.Context) {
	b.frames.Add(1)
	if !c.Input().Hidden || b.stubborn.Load() {
		c.RequestFrame()
	}
}

func runHiddenDrawablesChild() {
	const idle = 300 * time.Millisecond
	platform.DebugTrimAfter(idle)
	b := &alwaysAnimating{}
	var st StartupReport
	a, err := openWindowed(Config{Title: "hidden", Width: 400, Height: 300}, b, &st, false)
	if err != nil {
		fmt.Println("SKIP: cannot open a window here:", err)
		return
	}
	main := make(chan func(), 1)
	a.hook = func() {
		select {
		case f := <-main:
			f()
		default:
		}
	}
	onMain := func(f func()) {
		done := make(chan struct{})
		main <- func() { f(); close(done) }
		platform.WakeLoop()
		<-done
	}
	frames := func(n int32) bool {
		from := b.frames.Load()
		for limit := time.Now().Add(20 * time.Second); time.Now().Before(limit); time.Sleep(20 * time.Millisecond) {
			if b.frames.Load() >= from+n {
				return true
			}
		}
		return false
	}
	go func() {
		defer onMain(func() { a.done = true })
		if !frames(8) {
			fmt.Println("SKIP: no frames (display asleep)")
			return
		}
		var linked bool
		onMain(func() { linked = a.Win.DebugState().MetalLink })
		if !linked {
			fmt.Println("SKIP: no metal display link here")
			return
		}
		for _, w := range []struct {
			what       string
			hide, show func()
		}{
			{"Hide", func() { a.Win.Hide() }, func() { a.Win.Show() }},
		} {
			before, _, err := drawableSurfaces()
			if err != nil || len(before) == 0 {
				fmt.Println("SKIP: vmmap shows no CAMetalLayer drawables here", err)
				return
			}
			onMain(w.hide)
			time.Sleep(time.Duration(silenceNs) + idle + 700*time.Millisecond) // the frame it still owed comes after silenceNs
			after, _, _ := drawableSurfaces()
			var s platform.DebugState
			onMain(func() { s = a.Win.DebugState() })
			fmt.Printf("hidden: %s: %d drawables, %d once hidden; %s\n", w.what, len(before), len(after), s.Append(nil))
			if len(after) > 1 {
				fmt.Printf("FAIL: %s: a hidden window holds %d drawables\n", w.what, len(after))
			}
			b.stubborn.Store(true)
			platform.Wake()
			time.Sleep(200 * time.Millisecond)
			n := b.frames.Load()
			time.Sleep(time.Second)
			n = b.frames.Load() - n
			fmt.Printf("hidden: %s: %d frames a second asked for while hidden\n", w.what, n)
			if n > 15 {
				fmt.Printf("FAIL: %s: a hidden window drew %d frames in a second\n", w.what, n)
			}
			b.stubborn.Store(false)
			onMain(w.show)
			if !frames(3) {
				fmt.Printf("FAIL: %s: shown again, the window did not draw\n", w.what)
			}
		}
		fmt.Println("hidden: done")
	}()
	if err := a.loop(); err != nil {
		fmt.Println("FAIL:", err)
	}
	a.close()
}
