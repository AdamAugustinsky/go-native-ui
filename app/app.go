// Package app owns the frame loop (DECISIONS D22). It ties platform, gpu,
// text and ui together so that an application only writes a Builder:
//
//	type myApp struct{ ... }
//	func (m *myApp) Build(c *ui.Context) { ...boxes... }
//	func main() { app.Run(app.Config{Title: "x", Width: 960, Height: 600}, &myApp{}) }
//
// # What Run does
//
//   - Content-first startup: the window opens hidden, the first frame is
//     built and drawn before the first Wait, and the window appears together
//     with it (gpu.Surface.RevealOnFirstFrame: macOS orders the window in,
//     Windows uncloaks it, X11 maps it with the frame; a Wayland window
//     appears with its first buffer). The first frame is built
//     twice so that layout-dependent builders (scrollbars sized from their
//     list) start from a settled layout.
//   - An event-driven loop: platform events become ui.Input (input.go), a
//     frame is drawn only when something is owed (input, resize,
//     visibility, ui.Context.Animating or RequestFrame, a Wake) and a frame
//     slot is free, and an idle app presents nothing (pacer.go has the
//     rules, including the occluded/asleep fallback and the repaint that
//     stays owed when no frame can be started).
//   - The frame handler for OS modal loops (macOS live resize, the Windows
//     size/move loop): it takes the pending events, resizes the surface and
//     draws in step with the window.
//   - Atlas sync, the cursor regions and window drag areas of the finished
//     frame handed to the window (regions.go), input-to-commit latency
//     sampling.
//
// # Threading
//
// Everything runs on the OS main thread (platform and this package lock the
// main goroutine to it in init). Build, Init and Script are called from it.
//
// # Memory
//
// The per-frame path allocates nothing once the builder's own state is warm:
// the Builder is an interface value (no closure per frame), events and input
// are fixed storage. Apps that shape unbounded numbers of new strings should
// call App.Text.ReserveRuns in Init so the run cache never grows.
package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"gonativeui/gpu"
	"gonativeui/internal/heaptrim"
	"gonativeui/internal/sysinfo"
	"gonativeui/menu"
	"gonativeui/platform"
	"gonativeui/text"
	"gonativeui/ui"
)

func init() { runtime.LockOSThread() }

// Builder builds the UI of one frame. It is called between ui.Context.Begin
// and End, so the Input of the frame is already applied and the builder only
// declares boxes and reads signals.
type Builder interface{ Build(c *ui.Context) }

// Initer is optionally implemented by a Builder. Init runs once after the
// window, surface, renderer, text system and ui context exist, before the
// first frame. In RenderOffscreen only UI, Text and R are set (Win and Surf
// are nil).
type Initer interface{ Init(a *App) error }

// Unseener is optionally implemented by a Builder. Unseen runs on the main
// thread, between frames, when the window owes a frame (a Wake, an event) and
// has none to draw into: it is minimised or covered, on another space, or the
// screen is locked or asleep. Build does not run until it shows again, so
// what an app does there for what is new in its model, and that somebody not
// looking at the window should know (a notification to post, the Dock's
// badge), it does here as well. Unseen may run again with nothing new; no
// frame follows it, and nobody is looking, whatever ui.Input.Focused last
// said.
type Unseener interface{ Unseen() }

// Scripter is optionally implemented by a Builder, for benchmarks and tests.
// Script runs before Build in every frame of RunBench and RenderOffscreen
// (never in Run, except for the steps of the agent bridge's "do", which a
// development build with GNUI_INSPECT set plays on a live window). It fills in with synthetic input exactly as translated
// platform events would (pointer position and Inside, SetButton, AddScroll,
// PushKey...); the pending per-frame parts are cleared after each frame.
// frame counts the frames drawn so far from 0. Returning false means the
// script is over: that frame is still drawn, without more input, and the
// run ends. It ends for good: RunBench finishes its window and the Offscreen
// never asks the Scripter again, so a test that plays one script after another
// returns true between them and false only when it is done, as
// widget/widgettest.Rig does for the window it drives.
type Scripter interface {
	Script(frame int, in *ui.Input) bool
}

// Config describes the window and the frame.
type Config struct {
	// Title is the window title.
	Title         string
	Width, Height float32 // content size in points
	MinWidth      float32 // smallest content size the user can resize to, in points; 0: no limit
	MinHeight     float32
	Titlebar      float32    // custom titlebar height (pt): macOS; Windows, where the app draws the caption buttons too (ui.Decorations.Caption); ignored on Linux
	TrafficLights [2]float32 // macOS close-button centre (pt); ignored elsewhere
	PublicAPIOnly bool       // no private system interfaces at run time (a store build uses the gnui_publicapi tag); see platform.Options.PublicAPIOnly
	Clear         [4]float32 // clear colour, with the semantics of gpu.Renderer.Encode's clear

	// Backdrop and Buttons are the native shell of platform.Options (macOS;
	// experimental). When the window gets the backdrop
	// (platform.Window.Backdrop), frames clear to transparent instead of
	// Clear, so the material shows wherever the builder paints nothing.
	// Button clicks arrive as ui commands (ui.Context.TakeCommand) with the
	// buttons' ids; App.Win.SetButtonEnabled enables and disables them.
	Backdrop platform.Backdrop
	Buttons  []platform.NativeButton

	// Materials makes the window show material regions (macOS): the
	// builder marks boxes with ui.Context.Material and paints nothing in
	// them, and the frame clears to transparent instead of Clear, so the
	// system's window background shows wherever the builder paints nothing
	// and the materials show in their regions. Hosted native views
	// (App.Win.NewHost, ui.Context.Host) need nothing here.
	Materials bool

	// Panel makes the window a panel (platform.Panel, the phase 8 plan's
	// D69): borderless, out of the Dock, the taskbar and the app switcher,
	// floating, non-activating or hidden on deactivation as its fields say.
	// Win.Show and Win.Hide show and hide it, keeping its state; a hidden
	// panel builds nothing. OpenWindow fails with platform.ErrNoPanels where
	// the OS has no panels yet (platform.PanelsSupported).
	Panel *platform.Panel

	// ChildWindows: the window hosts Win32 controls that draw with GDI
	// (platform.Options.ChildWindows). Windows only; ignored elsewhere.
	ChildWindows bool

	// Place, when set, runs once the window exists and before its first
	// frame, while it is still hidden: it may move, size or zoom the window
	// (platform.Window's SetFrameRect and Zoom), as an app that puts its
	// window back where it was does, so that the window appears in its place
	// rather than showing at the default one and moving there.
	Place func(w *platform.Window)
}

// App is the running application as one window sees it: the window, the GPU
// objects and the ui context, for the Builder to use from Init and Build.
// Every window has its own App (Win.App); R and Text are the app's, shared by
// all of them (DECISIONS D30), and the methods of the application object
// (OpenWindow, Quit, AtSafePoint …) act for the whole app from any of them.
type App struct {
	Win  *platform.Window // nil in RenderOffscreen
	Surf *gpu.Surface     // nil in RenderOffscreen
	R    *gpu.Renderer    // the app's, shared by its windows
	Text *text.System     // the app's, shared by its windows
	UI   *ui.Context

	cfg    Config
	b      Builder
	script Scripter // set by RunBench and RenderOffscreen only
	clip   []byte   // what was copied, in an Offscreen

	tr   translator
	p    pacer
	list gpu.DrawList
	fr   gpu.Frame
	dmg  damage // partial frames (damage_darwin.go)

	w, h   int     // surface size in pixels
	scale  float32 // pixels per point (the backing scale; zoom.go has the zoom)
	zoom   float32 // the app zoom, 0 = 1 (zoom.go)
	tbZoom float32 // the zoom the window's titlebar metrics were last set for, 0 = 1 (zoom.go)

	dlg       []platform.DialogResult // dialog results not taken yet (dialogs.go)
	dlgQ      []pendingDialog         // dialogs queued for the end of the frame
	dlgShown  []shownDialog           // dialogs on screen
	dlgT      dialogTarget            // the window's dialogs; tests set a fake
	dragT     dragTarget              // the window's drags; tests set a fake (drag.go)
	dlgFailed []platform.DialogResult // results of dialogs that ended without being shown, to deliver

	cp colorPanelSync // the system colour panel (colorpanel.go)

	sh shellSync // material and host regions handed to the window (shell.go)
	ax axBridge  // the accessibility bridge's source (a11y.go)

	paste pasteSlot // the answer to RequestPaste for an image or files (paste.go)

	wakeAt      int64 // platform.Now at which the UI wants a frame although nothing animates (ui.Context.WakeAfter); 0 = none
	trimAt      int64 // one deadline per hidden interval, cancelled on show
	trimHidden  func()
	chromeDark  bool // the mode last given to Win.SetDarkChrome
	chromeSet   bool // SetDarkChrome was called
	resized     bool // a resize since the last build
	settle      bool // the frame being built is the first after a resize (see owed)
	more        bool // the last frame left a repaint owed (animation, input to settle)
	scriptFrame int
	scriptDone  bool

	shelved     bool  // a panel the app hid, or AppKit on deactivation: it builds and draws nothing until shown (shelve)
	frames      int   // frames presented
	inFrame     bool  // between BeginFrame and EndFrame (drawFrame)
	reentries   int   // frame handler calls refused because a frame was in progress
	frameEvents int   // EvFrame events received (frame-source ticks)
	lastStart   int64 // platform.Now of the last frame's start; 0 before the first
	fm          frameMeasure
	lat         sampler // input-to-commit in Run, ms

	execNs int64 // platform.Now at process start, -1 if unknown

	interval float32     // the display interval frameDT has learnt, in seconds; 0 before the first frame
	steps    [16]float32 // the last steps between frames of a running animation (frameDT)
	nSteps   int

	bench *benchRun
	hook  func() // runs after every iteration of the loop (RunLiveResizeTest)

	req frameRequester // where drawFrame asks for the next frame (the Win)
	// buttons is the Win's buttonsSource, nil where it has none: resolved
	// once in initUI, because the first type assertion of a frame would fill
	// the runtime's assertion cache (a 48 B allocation on a random frame).
	buttons buttonsSource

	// Native menus (menus.go).
	menu        *menu.Model
	menuDirty   bool // the bar is to be (re)built at the next safe point
	menuSpec    platform.MenuSpec
	menuStateFn platform.MenuState
	fieldKeysFn platform.FieldKeys
	listSpec    platform.MenuSpec // the options of a select, reused
	listItems   []platform.MenuItem
	ctxSpec     platform.MenuSpec // the menu a widget described (ui.Context.ContextMenu), reused
	demo        *menuDemo         // GNUI_MENU_DEMO (menudemo.go)

	*appObject // the application object, shared by the app's windows: Main's handler, app events, the quit policy, the windows (lifecycle.go)
	winState   // this window's part of it (window.go)

	// Diagnostics (diag.go).
	owedWhy     owedMask // why the last frame left another owed
	beginFails  int      // draw attempts that found no frame to draw into
	consecFails int      // ... in a row
	lastFrameEv int64    // platform.Now of the last EvFrame, 0 = none
	lastDrawT   int64    // platform.Now of the last frame drawn (of the start before the first)
	owedAt      int64    // since when a repaint is owed while the window shows (StallWatch; 0: none)
	stallAt     int64    // the owedAt of a StallFrames stall reported and not over (0: none)
	lastDumpT   int64
	verbose     bool
	diagBuf     []byte

	barOn bool        // the window has given the platform its menu bar (menus.go)
	dbg   *debugState // the debug overlay (debug.go); nil off
	step  stepState   // Offscreen.Step (debugstep.go)
	sim   *simWindow  // test-only headless event payloads
}

// frameRequester is the part of platform.Window that arms the next frame.
type frameRequester interface{ RequestFrame() }

// Quit ends the run after the current iteration. It wakes the loop, which
// may be waiting with no window open.
func (a *App) Quit() {
	a.done = true
	platform.Wake()
}

// Size is the surface size in pixels and the pixels per point.
func (a *App) Size() (w, h int, scale float32) { return a.w, a.h, a.scale }

// frameMeasure is what drawFrame measured about the frame it just drew.
type frameMeasure struct {
	start, commit    int64 // platform.Now: frame start (drawable acquired) and EndFrame returned
	evT              int64 // platform time of the oldest input event behind the frame, 0 if none
	cpu0, cpu1, cpu2 int64 // thread CPU ns: before BeginFrame, after BeginFrame, after ui.End
	cpu3             int64 // after EndFrame
}

// StartupReport is the startup timeline of Run (RunOptions.ExitFirst prints
// it). Times are milliseconds; -1 is unknown.
type StartupReport struct {
	ExecToMainMs         float64 // process start → Run entered
	OpenMs               float64 // platform.Open
	SurfaceMs            float64 // gpu surface and frame source
	RendererMs           float64
	TextMs               float64 // text.New
	InitMs               float64 // ui.New, atlas sync and Initer.Init
	FirstFrameMs         float64 // Open returned → first EndFrame returned
	ExecToFirstPresentMs float64
	ExecToOnGlassMs      float64 // first frame on the display, from the OS present feedback (macOS)
}

// RunOptions are the optional parts of RunWith.
type RunOptions struct {
	// Verbose prints a one-line state dump (see StateLine) to stderr every
	// second while a repaint is owed and no frame has been drawn for more than
	// a second.
	Verbose bool

	// ExitFirst ends the run once the first frame is on glass (macOS: the
	// presented feedback; elsewhere right after it is committed), for
	// startup measurement.
	ExitFirst bool
}

// RunResult is what RunWith learned.
type RunResult struct {
	// Startup is the start-up timeline.
	Startup StartupReport
	// Frames is the number of frames drawn.
	Frames int
	// InputToCommitMs: from the platform timestamp of the oldest input event
	// behind a frame to the return of that frame's EndFrame (the commit),
	// over the last 8192 input-driven frames.
	InputToCommitMs Stats
}

// Run opens the window and runs the application until it is closed. The
// app events (a web view's, a hotkey's, a dialog's answer: EvService and
// the rest) go to b's Event if it has one (EventHandler), as they go to
// Main's Handler, and to DefaultEvent otherwise.
func Run(cfg Config, b Builder) error {
	_, err := RunWith(cfg, b, RunOptions{})
	return err
}

// RunWith is Run with options and a result.
func RunWith(cfg Config, b Builder, o RunOptions) (RunResult, error) {
	var res RunResult
	a, err := openWindowed(cfg, b, &res.Startup, true)
	if err != nil {
		return res, err
	}
	defer a.closeAll() // the windows OpenWindow opened too
	a.verbose = o.Verbose
	if !o.ExitFirst {
		a.Win.SetFrameHandler(a.frameHandler)
		a.demo = newMenuDemo()
	}
	if o.ExitFirst {
		a.waitOnGlass(&res.Startup)
	} else if err := a.loop(); err != nil {
		return res, err
	}
	res.Frames = a.frames
	res.InputToCommitMs = Summarize(a.lat.values())
	return res, nil
}

// openWindowed creates everything and draws the first frame. nativeMenus
// lets the widgets use the native menus where the OS has them (Run); scripted
// runs keep the drawn ones, which their scripts drive. Every windowed run gets
// the native menu bar.
func openWindowed(cfg Config, b Builder, st *StartupReport, nativeMenus bool) (*App, error) {
	tEntry, age := platform.Now(), sysinfo.ProcessAgeNs()
	gpu.Prewarm() // the renderer's shaders build while the window opens
	a := newApp()
	a.handler = runHandler(b)
	if err := a.bindApp(false); err != nil {
		return nil, err
	}
	if err := a.openWin(cfg, b, st, nativeMenus, tEntry, age); err != nil {
		a.unbindApp()
		return nil, err
	}
	a.started = true
	a.flushStartup()
	return a, nil
}

// openWin opens the window with builder b into a, and draws its first frame;
// tEntry is when the opening started (the startup report's origin) and age
// the process's age then (-1 unknown).
func (a *App) openWin(cfg Config, b Builder, st *StartupReport, nativeMenus bool, tEntry, age int64) error {
	gpu.Prewarm()
	pool := framePoolPush() // Init and the setup may create native views outside any frame
	defer framePoolPop(pool)
	execNs := int64(-1)
	st.ExecToMainMs, st.ExecToOnGlassMs, st.ExecToFirstPresentMs = -1, -1, -1
	if age >= 0 {
		execNs = tEntry - age
		st.ExecToMainMs = ms(age)
	}

	a.cfg, a.b = cfg, b
	a.held = true
	a.lastDrawT = tEntry
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return errors.New("app: Config.Width and Height must be positive")
	}
	win, err := platform.Open(platform.Options{
		AppID: a.appCfg.ID,
		Title: cfg.Title, Width: int(cfg.Width + 0.5), Height: int(cfg.Height + 0.5), Hidden: true,
		MinWidth: int(cfg.MinWidth + 0.5), MinHeight: int(cfg.MinHeight + 0.5),
		Titlebar: cfg.Titlebar, TrafficLights: cfg.TrafficLights, PublicAPIOnly: cfg.PublicAPIOnly,
		Backdrop: cfg.Backdrop, Buttons: cfg.Buttons, Materials: cfg.Materials,
		Panel: cfg.Panel, ChildWindows: cfg.ChildWindows,
	})
	if err != nil {
		return fmt.Errorf("app: open window: %w", err)
	}
	if win.HasMaterials() || cfg.Panel != nil && runtime.GOOS == "darwin" {
		// premultiplied transparent: the backdrop or the materials show, or
		// (a panel on macOS, whose window is transparent) the desktop where
		// the builder draws nothing: the builder draws the panel's shape
		a.cfg.Clear = [4]float32{}
	}
	if cfg.Place != nil {
		cfg.Place(win)
	}
	a.Win, a.req = win, win
	if a.handle != nil && a.handle.a == a && a.handle.id == a.winID {
		a.handle.pw.Store(win) // the handle OpenWindow gave the window, for Init and the first Build (Window)
	}
	t0 := platform.Now()
	st.OpenMs = ms(t0 - tEntry)

	w, h, scale := win.Size()
	a.w, a.h, a.scale = int(w), int(h), scale
	a.tr.scale = scale
	surf, err := a.newSurface(win.Native(), w, h, scale) // on the app's device (window.go)
	if err != nil {
		win.Close()
		a.Win, a.req = nil, nil
		a.releaseShared()
		return fmt.Errorf("app: surface: %w", err)
	}
	a.Surf = surf
	win.SetFrameSource(surf.FrameSource())
	if cfg.Panel == nil && (!a.startHidden || a.started) {
		surf.RevealOnFirstFrame(win.Show) // content-first: the window appears with its first frame
	}
	t1 := platform.Now()
	st.SurfaceMs = ms(t1 - t0)

	if a.R, err = a.sharedRenderer(surf); err != nil { // the app's, made with its first window
		a.closeWin()
		return fmt.Errorf("app: renderer: %w", err)
	}
	t2 := platform.Now()
	st.RendererMs = ms(t2 - t1)

	if a.Text, err = a.sharedText(); err != nil {
		a.closeWin()
		return fmt.Errorf("app: text: %w", err)
	}
	t3 := platform.Now()
	st.TextMs = ms(t3 - t2)

	if err := a.initUI(); err != nil {
		a.closeWin()
		return err
	}
	a.UI.SetNativeMenus(nativeMenus && platform.HasNativeMenus())
	a.initAX()
	t4 := platform.Now()
	st.InitMs = ms(t4 - t3)

	// The first frame's focus is AppKit's (after Init, which may opt a test's
	// window in to platform.DebugAssumeKey), not an assumption: a window
	// opened in the background is not key.
	a.tr.in.Focused = win.Focused()
	// Draw-first: before the first Wait, which runs AppKit's deferred launch work.
	if !a.present(false, 2) {
		a.closeWin()
		return errors.New("app: no frame available for the first frame")
	}
	t5 := platform.Now()
	st.FirstFrameMs = ms(t5 - t0)
	if execNs >= 0 {
		st.ExecToFirstPresentMs = ms(t5 - execNs)
	}
	a.execNs = execNs
	if cfg.Panel != nil {
		a.shelve(true) // a panel opens hidden, its first frame drawn: Win.Show shows it
	}
	a.wins = append(a.wins, a) // open: the loop serves it from now on
	return nil
}

// initUI creates the ui context and runs the Initer.
func (a *App) initUI() error {
	a.UI = ui.New(a.Text)
	uiDefaults(a.UI)
	a.UI.ClipboardSet = platform.SetClipboardText
	switch {
	case a.sim != nil:
		a.UI.ClipboardSet = a.sim.s.setClipboard
	case a.Win == nil: // a render in memory, often a test, leaves the user's clipboard alone
		a.UI.ClipboardSet = func(b []byte) { a.clip = append(a.clip[:0], b...) }
	}
	if a.appObject != nil && a.atlas != nil {
		a.UI.ShareAtlas(a.atlas) // the app's glyph pages, uploaded once for every window (D30)
		a.ownTex = &winUploader{r: a.R}
		a.UI.SetWidgetUploader(a.ownTex) // what the window's widgets make goes with it (window.go)
	} else {
		a.UI.AtlasSync(a.R)
	}
	a.debugInit()
	if a.Win != nil { // a window shows tooltips for the regions it is given; offscreen renders draw them
		a.UI.SetNativeTooltips(platform.NativeTooltips)
		a.Win.SetTooltipText(a.UI.TooltipText)
		a.buttons, _ = windowSource(a.Win).(buttonsSource)
		a.initDrag()
	}
	if in, ok := a.b.(Initer); ok {
		if err := in.Init(a); err != nil {
			return fmt.Errorf("app: init: %w", err)
		}
	}
	return nil
}

func ms(ns int64) float64 { return float64(ns) / 1e6 }

// uiDefaults sets what the platform decides in a new ui context: on macOS a
// wheel jumps to where it scrolls, as AppKit's does; elsewhere it glides.
func uiDefaults(c *ui.Context) { c.WheelJumps = runtime.GOOS == "darwin" }

// close releases everything in reverse order of creation and, for a Run, the
// application object. It is safe on a partially built App and when called
// again.
func (a *App) close() {
	a.closeWin()
	a.releaseRetired()
	if !a.mainApp {
		a.unbindApp()
	}
}

// closeWin closes the window for the app: it is out of the app's windows, and
// its App holds none of its resources, at once. They are released now, unless
// the loop is inside AppKit's own wait for a quit answer, which the pump is
// suspended in and still uses the platform window below it: the platform
// window is then retired (platform.Window.Retire: off the screen, out of the
// app's reach) and its resources wait in the application object for
// releaseRetired, at the first safe point after the pump. The renderer, the text system and the GPU device are the app's: they
// go with its last window (releaseShared), the renderer before that window's
// surface, as it waits for the frames in flight.
func (a *App) closeWin() {
	a.forget() // out of the app's windows (window.go)
	a.trimAt, a.trimHidden = 0, nil
	r := retiredWin{a.Win, a.Surf, a.ownTex}
	a.ownTex = nil
	if a.R != nil {
		a.releaseDamage()
	}
	a.R, a.Surf, a.Win, a.Text = nil, nil, nil, nil
	a.buttons = nil
	s := a.appObject
	if s != nil && s.pumping && platform.QuitWaitNative() && r.win != nil {
		r.win.Retire()
		s.retired = append(s.retired, r)
		return
	}
	a.releaseWin(r)
}

// retiredWin is a closed window's platform window, surface and textures.
type retiredWin struct {
	win  *platform.Window
	surf *gpu.Surface
	tex  *winUploader
}

// releaseWin releases a closed window's resources, and the shared ones with
// the last window.
func (a *App) releaseWin(r retiredWin) {
	pool := framePoolPush() // what releasing the window's objects autoreleases
	defer framePoolPop(pool)
	last := len(a.wins) == 0
	if r.tex != nil && !last {
		r.tex.free() // the last window's go with the renderer
	}
	if last && a.r != nil {
		a.r.Destroy()
		a.r = nil
	}
	if r.surf != nil {
		r.surf.Destroy()
	}
	if r.win != nil {
		r.win.Close()
	}
	if last {
		a.releaseShared()
	}
}

// releaseRetired releases the resources of the windows closeWin held back.
func (a *App) releaseRetired() {
	for len(a.retired) > 0 {
		r := a.retired[0]
		a.retired = a.retired[1:]
		a.releaseWin(r)
	}
	a.retired = nil
}

// FitCollector fits Go's collector to an app with a window: the garbage
// allowed between two collections is half the live heap, not all of it, and a
// burst's memory goes back to the system once the app is quiet (GOGC in the
// environment keeps the first from it). Run calls it; a program that measures
// an app in an Offscreen calls it itself.
func FitCollector() { heaptrim.Start() }

// loop is the event loop of the app and all its windows (D30). See pacer for
// the frame rules, which each window follows on its own: one pump waits on
// all of them, each window's events are dispatched to it, and each draws
// only when it owes a frame. With no window open it is the application
// object's pump (idleTurn).
func (a *App) loop() error {
	a.launch()
	if a.bench == nil {
		FitCollector() // a benchmark counts its own collections
	}
	os.Unsetenv("MallocLargeCache") // gnui package's, for this process alone: not for the programs it starts
	defer a.inspectStart()()        // the agent bridge, with GNUI_INSPECT set in a development build (bridge_dev.go)
	for !a.done {
		if err := a.loopTurn(); err != nil {
			return err
		}
	}
	return nil
}

// loopTurn gives native objects created outside the pump or a draw their
// own autorelease lifetime, including turns with no windows open.
func (a *App) loopTurn() error {
	pool := framePoolPush()
	defer framePoolPop(pool)

	if len(a.wins) == 0 {
		a.idleTurn()
		return nil
	}
	for _, w := range a.wins {
		w.syncMenuBar()
	}
	now := platform.Now()
	if a.bench != nil {
		a.bench.loopTurn(now, a.lastDrawT)
		if now > a.bench.deadline {
			return a.benchTimeout(now)
		}
	}
	timeout := a.waitTimeout(now)
	a.stall.mark(phasePump, timeout)
	a.pumping = true
	a.pump(timeout) // pump_*.go
	a.pumping = false
	a.stall.mark(phaseEvents, 0)
	for _, w := range a.wins {
		if a.done {
			break
		}
		w.tr.wheelStep = w.UI.WheelStep
		evs := w.windowEvents()
		for i := range evs {
			w.dispatch(&evs[i])
		}
	}
	if a.done {
		return nil
	}
	a.stall.mark(phaseLoop, 0)
	for _, w := range a.wins {
		if w.turn(platform.Now()) {
			w.present(false, 1)
		}
	}
	a.stall.mark(phaseMenus, 0) // a menu's own loop may last
	a.pumping = true
	for _, w := range a.wins {
		w.popUpMenus()
	}
	a.pumping = false
	a.stall.mark(phaseLoop, 0)
	for _, w := range a.wins {
		if w.dbg != nil {
			w.debugSweep(CauseMenu)
		}
	}
	if a.demo != nil {
		a.demo.run(a)
	}
	a.stall.mark(phaseDialogs, 0) // a dialog's own loop may last
	for _, w := range a.wins {
		w.flushDialogs() // dialogs asked for outside a frame (an event handler, a hook)
	}
	a.stall.mark(phaseApp, 0)
	if a.hook != nil {
		a.hook()
	}
	a.appTurn()
	for _, w := range a.wins {
		if w.dbg != nil {
			w.debugSweep(CauseUnknown)
		}
	}
	return nil
}

// waitTimeout is the pump's timeout: the soonest any window wants to wake.
func (a *App) waitTimeout(now int64) int64 {
	t := int64(-1)
	for _, w := range a.wins {
		if d := w.timeout(now); d >= 0 && (t < 0 || d < t) {
			t = d
		}
	}
	if a.bench != nil && a.Win == nil { // (a bench's window is the root's: its timeout has the deadline)
		if d := max(a.bench.deadline-now, 0); t < 0 || d < t {
			t = d
		}
	}
	return t
}

// SetHiddenTrim opts this window into returning unused memory after five
// seconds continuously hidden. The loop releases its back buffer and calls
// f once on the UI thread between frames. Register in Init, or pass nil
// to disable. Losing focus alone does not schedule a trim.
func (a *App) SetHiddenTrim(f func()) {
	a.trimHidden = f
	if f == nil {
		a.trimAt = 0
	}
}

func (a *App) hide(hidden bool, now int64) {
	if hidden != a.p.hidden {
		a.trimAt = 0
		if hidden && a.trimHidden != nil && a.bench == nil {
			a.trimAt = now + 5e9
		}
	}
	a.p.hide(hidden)
}

// turn is the loop's step after Wait's events were handled, at now: a due
// wake (held while the window is hidden), then the pacer's verdict. It requests a frame if the pacer says so
// and reports whether to draw now.
func (a *App) turn(now int64) (draw bool) {
	if a.trimAt != 0 && now >= a.trimAt {
		a.trimAt = 0
		a.releaseDamage()
		a.trimHidden()
	}
	if a.shelved {
		return false // a hidden panel builds nothing (shelve)
	}
	if a.wakeAt != 0 && now >= a.wakeAt && !a.p.hidden {
		a.wakeAt = 0
		a.p.invalidate() // a text field's caret blink is due
		if a.dbg != nil {
			a.debugTimer()
		}
	}
	if a.verbose {
		a.dumpIfStalled(now)
	}
	a.checkFrames(now)
	draw, request := a.p.poll(now)
	if request {
		a.req.RequestFrame()
		a.p.requested(now)
	}
	return draw
}

// timeout is the Wait timeout; a bench also wakes in time for its deadline.
// A hidden window does not wake for the UI's timed requests (a caret blink,
// a spinner's next step): nothing would be drawn.
func (a *App) timeout(now int64) int64 {
	t := int64(-1)
	if a.trimAt != 0 {
		t = max(a.trimAt-now, 0)
	}
	if a.shelved && a.bench == nil {
		return t // nothing to draw until Show
	}
	if d := a.p.timeout(now); d >= 0 && (t < 0 || d < t) {
		t = d
	}
	if a.wakeAt != 0 && !a.p.hidden { // the UI asked for a frame at a time (WakeAfter)
		if d := max(a.wakeAt-now, 0); t < 0 || d < t {
			t = d
		}
	}
	if a.bench != nil {
		if d := max(a.bench.deadline-now, 0); t < 0 || d < t {
			t = d
		}
	}
	return t
}

// onEvent handles one platform event.
func (a *App) onEvent(e *platform.Event) {
	switch e.Kind {
	case platform.EvClose:
		a.closeRequested()
	case platform.EvResize:
		if e.W > 0 && e.H > 0 {
			a.w, a.h, a.scale = int(e.W), int(e.H), e.Scale
			a.tr.scale = e.Scale
			if a.Surf != nil {
				a.Surf.Resize(e.W, e.H, e.Scale)
			}
			a.resized = true
			a.tr.dirty = true // repaint (and settle the hover), but a resize is not input latency
			a.p.invalidate()
		}
	case platform.EvVisible:
		a.tr.in.Hidden = e.Flags&platform.FlagDown == 0
		if a.cfg.Panel != nil && a.Win != nil {
			// AppKit hides a HideOnDeactivate panel when the app deactivates
			// and shows it again when the app comes back. A panel off the
			// screen stays shelved whatever the occlusion state says, and so
			// does one whose Hide waits for the safe point.
			a.shelved = !a.Win.Visible() || a.cmd&cmdHide != 0
		}
		// Hidden, timed wakes wait and a failed attempt parks the loop
		// (pacer); shown again, what was skipped is owed. A bench draws
		// regardless: it measures frames, and a machine with its display
		// asleep reports the window covered.
		a.hide(a.tr.in.Hidden && a.bench == nil, e.Time)
		if !a.tr.in.Hidden {
			a.p.invalidate()
		}
	case platform.EvWake:
		a.p.invalidate() // a worker published something
	case platform.EvFrame:
		a.frameEvents++
		a.lastFrameEv = platform.Now()
		a.p.frameEvent()
	case platform.EvHostFocus:
		a.hostFocus(uint32(e.Tag))
		a.p.invalidate()
	case platform.EvHostCommand:
		if a.hostCommand(e) {
			a.p.invalidate()
		}
	case platform.EvHostEdit: // the editor holds what changed; its widget takes it in the frame
		a.p.invalidate()
	case platform.EvDragEnter, platform.EvDragMove, platform.EvDragLeave, platform.EvDrop, platform.EvDragEnd:
		var txt []byte
		if e.Kind == platform.EvDrop && e.Text.Len > 0 {
			txt = a.eventText(e.Text)
		}
		a.onDrag(e, txt)
	case platform.EvAccessibility:
		if a.axAction(e) {
			a.tr.dirty = true
			a.p.invalidate()
		}
	case platform.EvColor:
		a.onColor(e)
		if a.tr.event(e, nil) {
			a.p.invalidate()
		}
	default:
		if e.Kind == platform.EvPaste && a.paste.isMedia(e) { // the answer to RequestPaste (paste.go)
			a.onMediaPaste(e, a.eventText(e.Text))
			return
		}
		if a.bench != nil && a.script != nil && !a.scriptDone && personInput(e.Kind) {
			return // the bench's scripted session is the window's only input (personInput)
		}
		var txt []byte
		if e.Kind == platform.EvText || e.Kind == platform.EvPreedit || e.Kind == platform.EvPaste {
			txt = a.eventText(e.Text)
		}
		if a.tr.event(e, txt) {
			a.p.invalidate()
		}
	}
}

// personInput reports whether events of kind k are what a person does with
// the pointer, the keyboard and the window's focus. A bench whose Builder is
// a Scripter takes none of them while its session plays: the script is the
// window's input, and the desk's would change what it means. A window under
// a cursor that never moves still gets pointer moves at that cursor, and
// focus changes, whenever other windows come and go: on windows-11-arm,
// once the shell surfaces that covered the desktop are cleared, the bench's
// window loses and regains the foreground about every 30 s. A move that
// lands between a scripted press and its release moves the release off the
// target, and a focus loss there cancels the press: the click is lost, and
// the step that waits for its effect fails. The answers the app asked for
// (EvPaste, EvColor) and the window's own events still arrive.
func personInput(k platform.EventKind) bool {
	switch k {
	case platform.EvPointerMove, platform.EvPointerButton, platform.EvPointerLeave, platform.EvScroll,
		platform.EvKey, platform.EvText, platform.EvPreedit, platform.EvModifiers, platform.EvEdit,
		platform.EvFocus, platform.EvMagnify, platform.EvSmartMagnify, platform.EvRotate:
		return true
	}
	return false
}

// frameHandler runs inside OS modal loops (live resize), where Wait does not
// return: it handles what is pending and draws at once, in step with the
// window.
//
// It does nothing while a frame is being drawn. AppKit calls it
// synchronously from inside calls the app makes during a frame: anything
// that animates the window as a live resize (toggleFullScreen:, an animated
// zoom:), directly or in a nested run loop (a modal session, menu
// tracking). A frame drawn there would run Build inside Build and draw into
// the frame in progress (once a crash: the outer EndFrame found the frame
// cleared by the inner one). What it would have handled stays queued, and
// the next Wait delivers it.
func (a *App) frameHandler() {
	if a.Win == nil { // closed for the app: the wait of a quit answer it was closed in has not ended
		return
	}
	if a.inFrame || a.framing > 0 { // this window's frame, or another's (D30: Build is never re-entered)
		a.reentries++
		return
	}
	a.tr.wheelStep = a.UI.WheelStep
	evs := a.Win.Pending()
	for i := range evs {
		a.dispatch(&evs[i])
	}
	if a.p.needDraw && !a.done {
		a.present(true, 1)
	}
}

// present attempts one frame: it reports false (and leaves the repaint owed)
// when no frame could be started. passes > 1 builds that many times and
// draws the last (the first frame).
func (a *App) present(inHandler bool, passes int) bool {
	if bn := a.bench; bn != nil {
		bn.before(a)
	}
	ok := a.drawFrame(inHandler, passes)
	a.flushDialogs() // dialogs asked for in Build: shown now that the frame is over
	a.flushDrag()    // drop kinds for the window, drags out asked for in Build (drag.go)
	now := platform.Now()
	if a.deviceLost() { // the frame was not shown: new device, then every window repaints (devloss.go)
		a.recoverFromLoss(now)
		return false
	}
	if ok {
		a.consecFails, a.lastDrawT = 0, now
		a.drewFrame(now)
		a.p.drawn(a.more)
		a.p.restHidden(now)
		if bn := a.bench; bn != nil {
			bn.after(a)
		} else if r := a.root; r != nil && r != a && r.bench != nil && r.bench.measuring {
			r.bench.companion++ // a companion window drew while the bench's measured (BenchOptions.Companions)
		}
		return true
	}
	a.beginFails++
	a.consecFails++
	a.noFrame(now)
	return false
}

// noFrame follows a draw attempt that found no frame to draw into, at now.
// Nothing was painted: the repaint is still owed, and so is the frame request
// that will bring the slot to draw it in. A window that cannot draw at all,
// not one that waits for its next slot, tells its Unseener.
func (a *App) noFrame(now int64) {
	a.p.failed(now)
	a.req.RequestFrame()
	a.p.requested(now)
	if a.p.hidden || !a.p.paced {
		if u, ok := a.b.(Unseener); ok {
			u.Unseen()
		}
	}
}

// waitOnGlass pumps events until the first frame is on the display (macOS) or
// two seconds passed, then fills in the on-glass time.
func (a *App) waitOnGlass(st *StartupReport) {
	start := platform.Now()
	for {
		for _, e := range a.Win.Wait(int64(5e6)) {
			if e.Kind == platform.EvClose {
				return
			}
		}
		if t := a.Surf.Trace.OnGlass.Load(); t != 0 {
			if a.execNs >= 0 {
				st.ExecToOnGlassMs = ms(t - a.execNs)
			}
			return
		}
		if runtime.GOOS != "darwin" || platform.Now()-start > int64(2e9) {
			return // no present feedback on this backend, or it did not come
		}
	}
}
