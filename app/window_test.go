package app

import (
	"errors"
	"testing"

	"gonativeui/platform"
	"gonativeui/ui"
)

type fakeWindow struct {
	client, max bool
	calls       []string
}

func (f *fakeWindow) ClientDecorations() bool { return f.client }
func (f *fakeWindow) Maximized() bool         { return f.max }
func (f *fakeWindow) Minimize()               { f.calls = append(f.calls, "minimise") }
func (f *fakeWindow) ToggleMaximize()         { f.calls = append(f.calls, "maximise") }
func (f *fakeWindow) RequestClose()           { f.calls = append(f.calls, "close") }

type fakeMacWindow struct {
	fakeWindow
	buttons [4]float32
}

func (f *fakeMacWindow) SystemButtons() [4]float32 { return f.buttons }

func (f *fakeMacWindow) StartWindowDrag() bool {
	f.calls = append(f.calls, "drag")
	return true
}

func TestTitlebarDragHandsOffOnlyTheOriginalPress(t *testing.T) {
	a := &App{appObject: &appObject{}, UI: ui.New(nil), tr: newTranslator()}
	w := &fakeMacWindow{}
	in := &a.tr.in
	request := func() {
		a.UI.RequestWindowAction(ui.ActionDrag)
		a.syncWindowFrom(w, w)
	}
	request() // the press ended between frames
	in.SetButton(ui.ButtonLeft, true, 1)
	request() // a new press
	if len(w.calls) != 0 || !in.Down[ui.ButtonLeft] {
		t.Fatal("started a drag without the original press")
	}
	in.ClearFrame()
	request()
	a.syncWindowFrom(w, w)
	if len(w.calls) != 1 || w.calls[0] != "drag" || !in.Cancelled[ui.ButtonLeft] || in.Down[ui.ButtonLeft] {
		t.Fatalf("handoff %v, down %v, cancelled %v", w.calls, in.Down, in.Cancelled)
	}
}

// The window's state reaches the UI before each frame, and what a titlebar
// asked for in the last one is carried out once.
func TestWindowStateReachesTheUIAndRequestsReachTheWindow(t *testing.T) {
	a := &App{appObject: &appObject{}, UI: ui.New(nil), cfg: Config{Title: "Notes"}, scale: 2}
	w := &fakeWindow{client: true, max: true}
	a.syncWindowFrom(w, nil)
	if d := a.UI.Decorations(); !d.Client || !d.Maximized {
		t.Errorf("decorations %+v, want client-side and maximized", d)
	}
	if got := a.UI.WindowTitle(); got != "Notes" {
		t.Errorf("title %q", got)
	}
	if r := a.UI.SystemButtons(); r != [4]float32{} {
		t.Errorf("a window that reports no buttons has %v", r)
	}

	for _, act := range []ui.WindowAction{ui.ActionClose, ui.ActionMinimise, ui.ActionToggleMaximise} {
		a.UI.RequestWindowAction(act)
		a.syncWindowFrom(w, nil)
		a.syncWindowFrom(w, nil) // the request is not carried out twice
	}
	if want := []string{"close", "minimise", "maximise"}; len(w.calls) != 3 || w.calls[0] != want[0] || w.calls[1] != want[1] || w.calls[2] != want[2] {
		t.Errorf("window calls %v, want %v", w.calls, want)
	}

	w.client = false
	a.syncWindowFrom(w, nil)
	if a.UI.Decorations().Client {
		t.Error("the compositor draws the decorations now, the UI still thinks it must")
	}
}

// The system's window buttons arrive in pixels (the platform reports points),
// and change with the window.
func TestSystemButtonsAreScaledToPixels(t *testing.T) {
	a := &App{appObject: &appObject{}, UI: ui.New(nil), scale: 2}
	w := &fakeMacWindow{buttons: [4]float32{16, 16, 76, 30}}
	a.syncWindowFrom(w, w)
	if got, want := a.UI.SystemButtons(), [4]float32{32, 32, 152, 60}; got != want {
		t.Errorf("buttons %v px, want %v", got, want)
	}
	w.buttons = [4]float32{} // full screen
	a.syncWindowFrom(w, w)
	if got := a.UI.SystemButtons(); got != [4]float32{} {
		t.Errorf("buttons %v px after they left the content", got)
	}
	if n := testing.AllocsPerRun(100, func() { a.syncWindowFrom(w, w) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}

// TestPanelUnsupported is the contract of Config.Panel where the OS has no
// panels (Windows until W2's Windows half, Linux): a panel is refused with
// platform.ErrNoPanels, before any window is made.
func TestPanelUnsupported(t *testing.T) {
	if platform.PanelsSupported() {
		t.Skip("panels are implemented here")
	}
	if err := checkPanelConfig(Config{Panel: &platform.Panel{Floating: true}}); !errors.Is(err, platform.ErrNoPanels) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("a panel where there are none: %v", err)
	}
	if err := checkPanelConfig(Config{}); err != nil {
		t.Fatalf("an ordinary window: %v", err)
	}
}
