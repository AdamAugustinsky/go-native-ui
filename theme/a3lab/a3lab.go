// Package a3lab is A3 Lab's web look: the tokens of the A3 web app, A3OS
// (a3-app ui/src/tokens.css, :root and its dark block), for the apps that
// draw natively what the web app draws in a browser. Paper and ink are the
// brand's neutrals, rust its one colour: the accent, the links, the focus
// ring and the attention a row asks for.
//
// The web app is the reference (D98): a flat sidebar on paper with a
// hairline at its edge, the main column a step lighter, white cards. The
// text's greys are opaque, so each role keeps its contrast (4.5:1 or more)
// on paper, cards and selected rows; lines and the rows' states are the ink
// at an opacity.
// Apply puts the tokens into a theme's roles; rexui.FlatPane draws the flat
// regions.
package a3lab

import "gonativeui/theme"

// The brand's colours, 0xRRGGBB: paper, ink, rust and carbon.
const (
	Paper  = 0xEEEEEF
	Ink    = 0x0C0C12
	Rust   = 0xAD5424
	Carbon = 0x626276
)

// Tokens are one mode's colours, 0xRRGGBB, with the text's and the lines'
// opacities over Fg (the stylesheet's rgba(ink, a) and rgba(paper, a)).
type Tokens struct {
	// Bg is the main column's colour, Sidebar the sidebar's, Card a card's
	// (the composer, a menu, a dialog), CodeBg a code block's.
	Bg, Sidebar, Card, CodeBg uint32
	// Fg is the text's colour; Fg70, Fg50 and Fg35 the secondary, muted and
	// faint text, opaque (--fg-70, --fg-50, --fg-35).
	Fg, Fg70, Fg50, Fg35 uint32
	FieldEdge            uint32  // a text field's outline, 3:1 on what it sits on (--field-edge)
	Line, LineStrong     float32 // a hairline's and a control's outline, over Fg
	Hover, Active        float32 // a row under the pointer, a chosen row, over Fg
	RustText             uint32  // rust that reads as text (links)
	Focus                uint32  // the keyboard focus ring (--focus-ring): rust, rust's text colour in dark
	RustSoft, RustLine   float32 // rust's wash (attention) and outline
	RustLineOf           uint32  // the colour RustLine is of: rust, or rust's text colour in dark
	OK, Danger           uint32
	DangerSoft           float32
	Warn, WarnText       uint32  // a warning's mark and its text (--warn, --warn-text)
	WarnSoft             float32 // a warning's wash, over Warn
}

// Light and Dark are the stylesheet's two modes.
var (
	Light = Tokens{
		Bg: 0xF7F7F8, Sidebar: Paper, Card: 0xFFFFFF, CodeBg: 0xF1F1F3,
		Fg: Ink, Fg70: 0x414149, Fg50: 0x565662, Fg35: 0x626272, FieldEdge: 0x83838E,
		Line: 0.09, LineStrong: 0.16, Hover: 0.045, Active: 0.08,
		RustText: 0x964818, Focus: Rust, RustSoft: 0.09, RustLine: 0.45, RustLineOf: Rust,
		OK: 0x236D42, Danger: 0xB4372F, DangerSoft: 0.08,
		Warn: 0xC98A1B, WarnText: 0x8F5F0A, WarnSoft: 0.13,
	}
	Dark = Tokens{
		Bg: 0x111117, Sidebar: Ink, Card: 0x1A1A21, CodeBg: Ink,
		Fg: Paper, Fg70: 0xC9C9CF, Fg50: 0xA8A8B4, Fg35: 0x9393A3, FieldEdge: 0x767684,
		Line: 0.08, LineStrong: 0.15, Hover: 0.05, Active: 0.09,
		RustText: 0xD98E57, Focus: 0xD98E57, RustSoft: 0.16, RustLine: 0.5, RustLineOf: 0xD98E57,
		OK: 0x5CC68A, Danger: 0xE0756C, DangerSoft: 0.1,
		Warn: 0xE0A645, WarnText: 0xE8B766, WarnSoft: 0.15,
	}
)

// Mode is the tokens of light (false) or dark (true).
func Mode(dark bool) *Tokens {
	if dark {
		return &Dark
	}
	return &Light
}

// Apply gives th A3 Lab's web colours and the stylesheet's text and focus
// look, owned whatever the system's are: the
// field (what a flat sidebar shows) paper, the panes the main column's
// colour, what is raised the cards' white; the labels the stylesheet's
// opaque greys, the lines and the rows' states the ink at an opacity, text
// fields outlined in --field-edge; rust as the accent, the selection and
// the focus ring, rust's text colour on the links; the stylesheet's green,
// red and warning (Orange). Text is drawn as the web
// app's body (-webkit-font-smoothing: antialiased), the focus ring is its
// :focus-visible outline, 2 pt wide and 1 pt off the control, and lines are
// its 1 px borders: a point, not a device pixel. Dialogs take its --r-xl.
func Apply(th *theme.Theme) {
	th.SetAccent(Rust<<8|0xFF, Rust<<8|0xFF)
	th.Antialiased = true
	if th.Lines == (theme.Lines{}) {
		th.Lines = theme.MacLines
	}
	th.Lines.FocusOutset, th.Lines.FocusWidth = 3, 2
	th.Lines.Hairline = 1 // border: 1px
	if th.Radii == (theme.Radii{}) {
		th.Radii = theme.MacRadii
	}
	th.Radii.Sheet = 12 // .dialog, .settings: --r-xl
	pals := [2]*theme.Palette{&th.Light, &th.Dark}
	for m, t := range [2]*Tokens{&Light, &Dark} {
		op := func(c uint32) uint32 { return c<<8 | 0xFF }
		fg := func(a float32) uint32 { return theme.ColA(t.Fg, a) }
		p := pals[m]
		p.Background, p.Surface, p.SurfaceRaised = op(t.Sidebar), op(t.Bg), op(t.Card)
		c := &th.Roles[m]
		set := func(r theme.Role, v uint32) { c[r], th.Own[r] = v, true }
		set(theme.Field, op(t.Sidebar))
		set(theme.Pane, op(t.Bg))
		set(theme.Raised, op(t.Card))
		set(theme.Label, op(t.Fg))
		set(theme.Text, op(t.Fg))
		set(theme.Label2, op(t.Fg70))
		set(theme.Label3, op(t.Fg50))
		set(theme.Label4, op(t.Fg35))
		set(theme.Placeholder, op(t.Fg35))
		set(theme.FieldOutline, op(t.FieldEdge))
		set(theme.Separator, fg(t.Line))
		set(theme.Grid, fg(t.Line))
		set(theme.PaneHairline, fg(t.Line))
		set(theme.RowHover, fg(t.Hover))
		set(theme.RowPressed, fg(t.Active))
		set(theme.RowSelected, fg(t.Active))
		set(theme.RowSelectedInactive, fg(t.Hover))
		set(theme.RowSelectedRing, 0)
		set(theme.SidebarSel, fg(t.Active))
		set(theme.SidebarSelUnemph, fg(t.Active))
		set(theme.SidebarSelInactive, fg(t.Hover))
		set(theme.PaneButton, op(t.Fg50)) // .icon-btn, .tb-btn: --fg-50, --fg under the pointer
		set(theme.PaneButtonHover, op(t.Fg))
		set(theme.PaneButtonChip, op(t.Fg))
		set(theme.Link, op(t.RustText))
		set(theme.FocusRing, op(t.Focus))
		set(theme.TextSelection, theme.ColA(Rust, t.RustSoft*2))
		set(theme.Green, op(t.OK))
		set(theme.Red, op(t.Danger))
		set(theme.Orange, op(t.Warn))
	}
}
