package base

import (
	"unsafe"

	"gonativeui/icon"
	"gonativeui/img"
	"gonativeui/menu"
	"gonativeui/text"
	"gonativeui/theme"
	"gonativeui/ui"
)

// TextSystem is what a Kit needs from the text system: fonts and their metrics
// for the theme, shaping for the icon atlas and for measuring text.
// *text.System satisfies it.
type TextSystem = icon.TextSystem

// Look forces the visual state of the next component, for galleries and
// screenshots that show every state at once. See Kit.Force.
type Look uint8

const (
	// LookHover draws the next component as if the pointer were over it
	// (when it hovers: Kit.Hovers).
	LookHover Look = 1 << iota
	// LookPressed draws it as if the pointer button were down on it.
	LookPressed
	// LookFocused draws it as if it had keyboard focus, with the focus ring.
	LookFocused
	// LookInactive draws it as if its window were not the key window.
	LookInactive
)

// KeyRoot is the key the kit's own boxes (popups, dialogs, tooltips) derive
// from.
var KeyRoot = ui.HashString(0, "widget")

// Kit builds the components of one window. Make it with NewKit, call Begin at
// the start of every frame and End at its end. It holds what belongs to the
// window and not to one component: the resolved theme, the icon atlas, the
// light/dark follower, the disabled regions, the layout requests for the next
// component, the open popup chain and the tooltip timer.
type Kit struct {
	c     *ui.Context
	ts    TextSystem
	th    *theme.Theme
	r     theme.Resolved
	icons *icon.Atlas
	keep  []icon.ID // KeepIcons, until the atlas exists
	extra []icon.Spec
	named map[string]icon.ID // NamedIcon's

	scale  float32
	ready  bool
	newTh  bool // SetTheme: the next Begin resolves the new theme
	fol    theme.Follower
	target theme.Mode // what the follower aimed for in the last Begin

	menu  *menu.Model
	ctx   []ui.MenuItem // OnContextMenu's items, reused
	imgs  *img.Cache
	pend  [pendingCommands]menu.ID // commands drawn menus chose, delivered at the next Begin
	npend int
	force Look
	dis   [16]bool // the BeginDisabled regions
	nDis  int
	nOff  int // how many of them are on

	rowPt          float32 // NextRowHeight, in points; 0 when none
	scrollTop      float32 // NextScrollInset, pixels
	scrollMaxH     float32 // NextScrollMaxHeight, pixels
	scrollContentH float32 // known content height + 1, pixels (zero: use previous layout)
	nw, nh         ui.Size // Size for the next component (NextSize)
	hasW, hasH     bool
	passed         [2]bool     // the axes of NextSize also set on the context, for a box opened through it
	sizeMark       ui.SizeMark // the context's mark of them (syncSize)
	nextAlign      ui.Align
	hasAlign       bool
	nextMono       bool // NextMono

	mouse     [2]float32 // pointer position at the previous Begin
	mouseMove bool       // the pointer moved since then

	lay        layoutState
	pop        Popup
	popKept    bool // the open PopupItems menu was built this frame (KeepPopup)
	tip        tipState
	menuLabels [MaxMenuDepth][48]byte
	holdKey    ui.Key
	holdFrame  uint32
	holdStart  int64

	// ReduceMotion makes animations that loop (an indeterminate progress bar)
	// stand still and stop asking for frames, as the system setting for
	// reduced motion asks. Screenshots and tests that wait for a window to
	// settle set it as well.
	ReduceMotion bool

	// Materials says the window shows the system's materials behind its
	// layer (app.Config.Materials, and the window got them): components
	// whose theme material is native (theme.MaterialSpec.Native) then mark
	// their boxes as material regions (ui.Context.Material) and paint
	// nothing there, instead of drawing the material's fallback.
	Materials bool

	// TooltipDelayNs is how long the pointer rests on a component before its
	// tooltip shows (DefaultTooltipDelayNs when zero).
	TooltipDelayNs int64
}

// pendingCommands is how many menu choices wait for the next frame.
const pendingCommands = 8

// NewKit makes the kit of one window. c is the window's ui context, ts its text
// system (a *text.System), th the theme (theme/rex.Theme()). Fonts and icons
// are made at the first Begin, and again when the window's scale changes.
func NewKit(c *ui.Context, ts TextSystem, th *theme.Theme) *Kit {
	k := &Kit{c: c, ts: ts, th: th}
	k.pop.Reset()
	return k
}

// AddIcon adds an icon of the app's own to the kit's atlas and returns its ID
// (the standard icons come first). Call it when the icon is wanted, not every
// frame: it costs a slice append, whenever it is called. The icon is
// rasterised when a frame first uses it (icon.Atlas.Add), in that frame.
// Main thread.
func (k *Kit) AddIcon(s icon.Spec) icon.ID {
	k.extra = append(k.extra, s)
	if k.icons != nil {
		k.icons.Add(s)
	}
	return icon.NumStandard + icon.ID(len(k.extra)-1)
}

// RegisterIcon makes an app's own symbol available to components that
// accept an icon name, such as a menu item. Register once during setup.
func (k *Kit) RegisterIcon(name string, spec icon.Spec) icon.ID {
	if k.named == nil {
		k.named = map[string]icon.ID{}
	}
	id := k.AddIcon(spec)
	k.named[name] = id
	return id
}

// NamedIcon is the ID of a registered icon or a Lucide icon at 16 pt (icon.Lucide),
// added to the kit the first time it is asked for: for the icons a component
// is given by name (ui.MenuItem.Icon). Later calls find it without
// allocating. Main thread.
func (k *Kit) NamedIcon(name string) icon.ID {
	if id, ok := k.named[name]; ok {
		return id
	}
	return k.RegisterIcon(name, icon.Lucide(name))
}

// KeepIcons has the atlas prepare icons ids ahead of use and again at every
// scale, instead of when a frame first draws them (icon.Atlas.Keep): for the
// icons a steady frame may first need at a moment the app does not choose.
// Before the first Begin it takes effect at the first Begin. Main thread.
func (k *Kit) KeepIcons(ids ...icon.ID) {
	k.keep = append(k.keep, ids...)
	if k.icons != nil {
		k.icons.Keep(ids...)
	}
}

// SetTheme replaces the theme the kit resolves (the one given to NewKit):
// the next Begin resolves th at the current scale, keeping the light/dark mix
// the window is at, and every later scale change resolves it again. It may be
// called before the first Begin or at any time after. The resolved theme
// (Theme) keeps its pointer. A nil th changes nothing.
func (k *Kit) SetTheme(th *theme.Theme) {
	if th != nil {
		k.th, k.newTh = th, true
	}
}

// Theme is the resolved theme of the window: pixel metrics, fonts and the
// palette at the current light/dark mix. Valid after the first Begin; the
// pointer stays the same for the kit's life.
func (k *Kit) Theme() *theme.Resolved { return &k.r }

// Icons is the window's icon atlas (nil before the first Begin).
func (k *Kit) Icons() *icon.Atlas { return k.icons }

// TextSystem is the text system the kit was made with.
func (k *Kit) TextSystem() TextSystem { return k.ts }

// Context is the ui context the kit builds in: the one it was made for and
// the one of its latest Begin. It stays valid after End, so that a driver, a
// test or a command handler can reach the window's context through the kit.
func (k *Kit) Context() *ui.Context { return k.c }

// MenuScratch is the kit's reusable buffer for the items of a context menu,
// emptied: append the items to it and pass it to ui.Context.ContextMenu. It
// is valid until the next call.
func (k *Kit) MenuScratch() *[]ui.MenuItem {
	k.ctx = k.ctx[:0]
	return &k.ctx
}

// MenuItems are the items last put in MenuScratch: those of the open drawn
// context menu (PopupItems), which shows them until it closes.
func (k *Kit) MenuItems() []ui.MenuItem { return k.ctx }

// Focus gives the keyboard focus to the box with the key, in the next frame
// that builds it: the key of a text field (FieldSignal.Key, FieldKey), of a
// list or table (TableKey), or of any focusable box. It is ui.Context.SetFocus
// through the kit.
func (k *Kit) Focus(key ui.Key) { k.c.SetFocus(key) }

// Scale is the window's pixels per point, as of the last Begin.
func (k *Kit) Scale() float32 { return k.scale }

// Pt converts points to pixels at the window's scale.
func (k *Kit) Pt(v float32) float32 { return v * k.scale }

// SetPreference sets which mode the window shows: theme.System (the default,
// the system's light or dark mode, which the window follows while it runs and
// shows already in its first frame), theme.ForceLight or theme.ForceDark. A
// change crossfades over about a third of a second (the theme's Motion.Mode);
// only the first Begin takes the mode at once. Kit uses a theme.Follower.
func (k *Kit) SetPreference(p theme.Preference) { k.fol.SetPreference(p) }

// Preference is the preference set with SetPreference.
func (k *Kit) Preference() theme.Preference { return k.fol.Preference() }

// SetMode forces the light or the dark mode: SetPreference(theme.PreferenceOf(m)).
// Return to following the system with SetPreference(theme.System).
func (k *Kit) SetMode(m theme.Mode) { k.fol.SetPreference(theme.PreferenceOf(m)) }

// Mode is the mode the window shows or is fading to, as of the last Begin
// (before the first, the forced mode, or light).
func (k *Kit) Mode() theme.Mode {
	if !k.ready {
		switch k.fol.Preference() {
		case theme.ForceDark:
			return theme.Dark
		}
		return theme.Light
	}
	return k.target
}

// SetAccent makes the accent colour (0xRRGGBBAA) the app's own, whatever the
// system's is, for themes that take the system accent; 0 hands the choice back
// to the system, whose accent the kit applies when it knows one.
func (k *Kit) SetAccent(rgba uint32) { k.fol.SetAccent(rgba) }

// PinSystem fixes the system's colours and settings the window shows to s,
// whatever the platform says (theme.Follower.PinSystem): for tests, and for
// offscreen renders that reproduce a machine's appearance. nil returns to the
// platform's.
func (k *Kit) PinSystem(s *theme.SystemValues) { k.fol.PinSystem(s) }

// SetMenu sets the command model: its shortcuts are matched in Begin, and
// the drawn menus and Command use it.
func (k *Kit) SetMenu(m *menu.Model) { k.menu = m }

// Menu is the model set with SetMenu, nil if none.
func (k *Kit) Menu() *menu.Model { return k.menu }

// Begin starts a frame on c (the context the kit was made for, between its
// Begin and End). It resolves the theme when the scale changed, steps the
// light/dark crossfade, hands the theme's overlay colours and rates to ui, and
// matches the shortcuts of the menu model, claiming the keys that fire commands.
func (k *Kit) Begin(c *ui.Context) {
	k.c = c
	if s := c.Scale(); !k.ready || s != k.scale || k.newTh {
		k.resolve(s)
	}
	k.nDis, k.nOff, k.force = 0, 0, 0
	k.hasW, k.hasH, k.hasAlign, k.nextMono, k.passed = false, false, false, false, [2]bool{}

	k.target = k.fol.Update(c, &k.r)
	k.ready = true
	c.Theme = k.r.UITheme()
	c.Rates = k.r.Motion.Rates()
	c.TextEdit.Selection = k.r.Colors[theme.TextSelection]
	c.TextEdit.SelectionInactive = k.r.Colors[theme.TextSelectionUnemph]
	c.TextEdit.Caret = k.r.Colors[theme.Caret]

	in := c.Input()
	k.mouseMove = in.MouseX != k.mouse[0] || in.MouseY != k.mouse[1]
	k.mouse = [2]float32{in.MouseX, in.MouseY}

	for i := 0; i < k.npend; i++ { // the menu choices of the last frame
		in.PushCommand(uint16(k.pend[i]))
	}
	k.npend = 0
	if k.pop.Kind == PopupItems && !k.popKept {
		k.pop.Reset()
	}
	k.popKept = false
	if k.menu != nil {
		k.menu.Match(c)
	}
}

// resolve makes the theme, the fonts and the icons for scale s.
func (k *Kit) resolve(s float32) {
	k.scale, k.newTh = s, false
	mode := k.fol.Target(k.c)
	if k.ready { // a new scale: keep the mix the window is at
		mode = theme.Light
		if k.r.Dark() {
			mode = theme.Dark
		}
	}
	t := k.r.T
	k.r = k.th.Resolve(k.ts, s, mode)
	k.fol.Invalidate()
	if k.icons == nil {
		k.icons = icon.New(k.ts, k.extra...)
		k.icons.Keep(k.keep...)
	}
	k.icons.Raster(s)
	k.icons.Attach(k.c.Uploader())
	if k.ready {
		k.r.Mix(t)
	}
}

// End finishes the frame. The kit keeps its context (Context). A styled kit
// that draws popups at the end of the frame (a context menu) does so before
// calling it.
func (k *Kit) End() {}

// Command reports whether menu command id fired this frame, once: a shortcut,
// a native menu item, or a choice in a drawn menu (which arrives in the frame
// after the menu closed). It is false without a model (SetMenu).
func (k *Kit) Command(id menu.ID) bool {
	return k.menu != nil && k.menu.Fired(id)
}

// Force makes the next component draw in the given visual states, whatever
// the pointer, the keyboard and the window do. It is for showing every state
// of a component at once, as the gallery does; the component still behaves
// normally. The next state read (PressState, VisualOf and the others)
// consumes it.
func (k *Kit) Force(l Look) { k.force = l }

// TakeForce returns the forced look set with Force and clears it.
func (k *Kit) TakeForce() Look {
	f := k.force
	k.force = 0
	return f
}

// BeginDisabled starts a region in which the components are disabled when on
// is true: out of the tab order, deaf to the pointer, the keyboard and any
// activation already queued, and drawn in their disabled look. Regions nest (up
// to 16 deep); every call is paired with EndDisabled, whatever on was, so the
// pair can wrap a component conditionally.
func (k *Kit) BeginDisabled(on bool) {
	if k.nDis < len(k.dis) {
		k.dis[k.nDis] = on
		if on {
			k.nOff++
		}
	}
	k.nDis++
}

// EndDisabled ends the region BeginDisabled started.
func (k *Kit) EndDisabled() {
	if k.nDis == 0 {
		return
	}
	k.nDis--
	if k.nDis < len(k.dis) && k.dis[k.nDis] {
		k.nOff--
	}
}

// Disabled reports whether components built now are disabled (inside a
// BeginDisabled region that is on).
func (k *Kit) Disabled() bool { return k.nOff > 0 }

// Inactive reports whether the window is not the key window (it does not have
// the keyboard focus): components draw their unemphasised look then, as an
// inactive window's selection, default button and titlebar do.
func (k *Kit) Inactive() bool { return !k.c.Input().Focused }

// MouseMoved reports whether the pointer moved since the previous frame: a
// popup list moves its highlight to the row under the pointer only then, so
// that the keyboard's highlight is not taken by a pointer standing still.
func (k *Kit) MouseMoved() bool { return k.mouseMove }

// TextWidth is the advance in pixels of s in font f.
func (k *Kit) TextWidth(f text.FontKey, s string) float32 { return k.TextWidthBytes(f, StrBytes(s)) }

// TextWidthBytes is TextWidth for bytes.
func (k *Kit) TextWidthBytes(f text.FontKey, b []byte) float32 {
	if len(b) == 0 {
		return 0
	}
	return k.ts.Run(k.ts.Shape(f, b)).Advance
}

// StrBytes views s as bytes without copying; the bytes must not be changed.
func StrBytes(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// BytesStr is b as a string without a copy: b must not change while the
// string is in use.
func BytesStr(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

// Visible reports whether the rectangle r (x0, y0, x1, y1, window pixels)
// shows in the window.
func (k *Kit) Visible(r [4]float32) bool {
	w, h := k.c.Size()
	return r[2] > r[0] && r[3] > r[1] && r[2] > 0 && r[3] > 0 && r[0] < float32(w) && r[1] < float32(h)
}

// MenuLabelScratch is stable shortcut-label storage at one popup depth.
func (k *Kit) MenuLabelScratch(depth int) []byte { return k.menuLabels[depth][:0] }

// HeldMillis is the elapsed time in milliseconds of a control requested in
// consecutive frames. Missing a frame or changing the key starts a new hold.
func (k *Kit) HeldMillis(key ui.Key) int64 {
	frame := k.c.Frame()
	now := k.c.Input().Time / 1e6
	if k.holdKey != key || (frame != k.holdFrame && frame != k.holdFrame+1) {
		k.holdKey, k.holdStart = key, now
	}
	k.holdFrame = frame
	return now - k.holdStart
}
