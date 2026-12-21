package a3lab_test

import (
	"testing"

	"gonativeui/internal/fakeui"
	"gonativeui/theme"
	"gonativeui/theme/a3lab"
	"gonativeui/theme/rex"
)

// Apply's colours hold once the theme is resolved: rust as the accent, and the selections the
// ink's wash rather than the accent (the sidebar's follows the accent unless the theme owns it).
func TestApply(t *testing.T) {
	th := rex.Theme()
	a3lab.Apply(th)
	for _, m := range []theme.Mode{theme.Light, theme.Dark} {
		r := th.Resolve(fakeui.New(), 2, m)
		tk := a3lab.Mode(m == theme.Dark)
		want := map[theme.Role]uint32{
			theme.Accent:       a3lab.Rust<<8 | 0xFF,
			theme.Field:        tk.Sidebar<<8 | 0xFF,
			theme.Pane:         tk.Pane<<8 | 0xFF,
			theme.Raised:       tk.Card<<8 | 0xFF,
			theme.Link:         tk.RustText<<8 | 0xFF,
			theme.SidebarSel:   theme.ColA(tk.Fg, tk.Active),
			theme.RowSelected:  theme.ColA(tk.Fg, tk.Active),
			theme.FocusRing:    tk.Focus<<8 | 0xFF, // --focus-ring: rust's text colour in dark
			theme.PaneButton:   tk.Fg50<<8 | 0xFF,
			theme.Label2:       tk.Fg70<<8 | 0xFF, // opaque greys (tokens.css)
			theme.Placeholder:  tk.Fg35<<8 | 0xFF,
			theme.FieldOutline: tk.FieldEdge<<8 | 0xFF,
			theme.Warning:      tk.Warn<<8 | 0xFF,
			theme.Green:        tk.OK<<8 | 0xFF,
		}
		for role, c := range want {
			if got := r.Colors[role]; got != c {
				t.Errorf("mode %d role %d: %08X, want %08X", m, role, got, c)
			}
		}
	}
}

// Apply gives the web app's text and line look: text without the system's
// font smoothing, the :focus-visible outline (2 pt, 1 pt off the control),
// 1 px borders (2 device pixels at 2×, still 1 at 1×) and --r-xl dialogs.
func TestApplyTextAndLines(t *testing.T) {
	th := rex.Theme()
	a3lab.Apply(th)
	for _, sc := range []float32{1, 2} {
		r := th.Resolve(fakeui.New(), sc, theme.Light)
		if !r.Antialiased || !r.UITheme().NoFontSmoothing {
			t.Errorf("scale %v: text is drawn with font smoothing", sc)
		}
		if r.Lines.Hairline != sc || r.Lines.FocusWidth != 2*sc || r.Lines.FocusOutset != 3*sc {
			t.Errorf("scale %v: hairline %v, focus ring %v wide %v out; want %v, %v, %v", sc, r.Lines.Hairline, r.Lines.FocusWidth, r.Lines.FocusOutset, sc, 2*sc, 3*sc)
		}
		if r.Radii.Sheet != 12*sc {
			t.Errorf("scale %v: sheet radius %v, want %v", sc, r.Radii.Sheet, 12*sc)
		}
	}
	// Rex alone keeps AppKit's: smoothing on, a hairline of one device pixel.
	r := rex.Theme().Resolve(fakeui.New(), 2, theme.Light)
	if r.Antialiased || r.Lines.Hairline != 1 {
		t.Errorf("Rex: antialiased %v, hairline %v px; want false, 1", r.Antialiased, r.Lines.Hairline)
	}
}

// The text's greys and the warning's text read at 4.5:1 or more on every surface they sit on
// (the sidebar's paper, the main column, a card), the secondary and muted greys on a chosen row
// too, and a text field's outline at 3:1, in both modes: what tokens.css made them opaque for.
// tokens.css's faint grey and warning text dip under 4.5:1 on a light chosen row (4.0 to 4.4:1);
// they follow the stylesheet, so that case is not held here.
func TestTextContrast(t *testing.T) {
	for _, tk := range []*a3lab.Tokens{&a3lab.Light, &a3lab.Dark} {
		op := func(c uint32) uint32 { return c<<8 | 0xFF }
		chosen := theme.ColA(tk.Fg, tk.Active)
		for _, bg := range []uint32{tk.Sidebar, tk.Bg, tk.Pane, tk.Card} {
			check := func(name string, fg, under uint32) {
				if c := theme.Contrast(op(fg), under); c < 4.5 {
					t.Errorf("%s #%06X on #%08X: %.2f:1, want 4.5:1", name, fg, under, c)
				}
			}
			for name, fg := range map[string]uint32{"fg-70": tk.Fg70, "fg-50": tk.Fg50, "fg-35": tk.Fg35, "warn-text": tk.WarnText} {
				check(name, fg, op(bg))
			}
			check("fg-70 chosen", tk.Fg70, theme.Over(chosen, op(bg)))
			check("fg-50 chosen", tk.Fg50, theme.Over(chosen, op(bg)))
			if c := theme.Contrast(op(tk.FieldEdge), op(bg)); c < 3 {
				t.Errorf("field edge #%06X on #%06X: %.2f:1, want 3:1", tk.FieldEdge, bg, c)
			}
		}
	}
}

// No role keeps an AppKit grey: the brand's neutrals are tinted, so a pure
// grey beside them reads as a stain (a group box did, and the source list in
// a settings sheet). Black and white, which shadows, scrims and text on the
// accent use, are not greys here.
func TestNoSystemGreys(t *testing.T) {
	th := rex.Theme()
	a3lab.Apply(th)
	// the caret (AppKit's own), the grey named for what it is, and the ink's
	// wash on white, which rounds to #ECECEC
	keep := map[theme.Role]bool{theme.Caret: true, theme.Gray: true, theme.SelectionUnemph: true, theme.TextSelectionUnemph: true}
	for _, m := range []theme.Mode{theme.Light, theme.Dark} {
		r := th.Resolve(fakeui.New(), 2, m)
		for i, c := range r.Colors {
			red, green, blue := c>>24, c>>16&0xFF, c>>8&0xFF
			if keep[theme.Role(i)] || red != green || green != blue || red == 0 || red == 0xFF {
				continue
			}
			t.Errorf("mode %d %s is a pure grey: #%08X", m, theme.Role(i), c)
		}
	}
}
