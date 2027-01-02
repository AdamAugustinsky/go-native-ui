package rexui

import (
	"gonativeui/icon"
	"gonativeui/text"
	"gonativeui/theme"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// FieldVariant selects a text field's look.
type FieldVariant uint8

const (
	// FieldDefault is a bezeled field: textBackgroundColor at 98 % with a
	// one-point outline just outside its frame.
	FieldDefault FieldVariant = iota
	// FieldMono is FieldDefault in the monospaced text style, for paths and
	// commands (also what the kit's NextMono asks for).
	FieldMono
	// FieldBorderless has no fill and no outline: inline editing (a rename in
	// a list).
	FieldBorderless

	// NumFieldVariants is the number of variants.
	NumFieldVariants
)

// FieldOpts are a text field's options, passed by value.
type FieldOpts struct {
	// Variant is the look.
	Variant FieldVariant
	// Size is the control size (theme.SizeSpec's FieldHeight and FieldRadius).
	Size theme.Size
	// Secure makes a password field (NSSecureTextField): it shows a bullet for
	// each character and never the text, copies and cuts nothing, keeps no
	// undo history, takes Roman input only with the system's secure keyboard
	// entry on while it has the focus, and reports the secure-text-field role
	// with bullets for a value (ui.Context.NextSecureField). The text is in
	// the buffer as ever; TextBuffer.Wipe zeroes it once used. Turning it off
	// shows the text (a show-password toggle).
	Secure bool
	// Search is a search field's recipe in place of SearchLook.
	Search *SearchRecipe
	// NoRing leaves out the focus ring, where the field is the only control
	// (a palette's query) or its container shows the focus.
	NoRing bool
}

// FieldRecipe is the look of text and search fields (NSTextField and
// NSSearchField on macOS 27.2).
type FieldRecipe struct {
	// Fill is the body (InputFill: textBackgroundColor at 98 %).
	Fill Tint
	// Border is the outline, BorderW wide in points, drawn just outside the
	// frame as AppKit does (theme.FieldOutline: black at 15 % in light,
	// white at 9 % in dark, #D9D9D9 over white and #323232 over #1E1E1E
	// measured).
	Border  Tint
	BorderW float32
	// BorderHover is the outline under the pointer (D107): the label's
	// colour at 25 % in light and 16 % in dark, a step stronger than Border,
	// as a web or Fluent field's border strengthens; the fill does not
	// change, and a focused field keeps Border under its ring. AppKit's
	// fields do not react, so strict AppKit themes show Border.
	BorderHover Tint
	// Text, Placeholder and TextDisabled colour the text. An editable
	// field's text is controlTextColor (theme.ControlText, which equals
	// labelColor on 27.2: #212121 over white and #E1E1E1 over the dark field
	// measured live), not textColor.
	Text, Placeholder, TextDisabled Tint
	// InsetX is the distance from the frame's edges to the text, in points.
	InsetX float32
}

// FieldLook is the text fields' recipe.
var FieldLook = FieldRecipe{
	Fill:   Of(theme.InputFill),
	Border: Of(theme.FieldOutline), BorderW: 1, BorderHover: OfAlpha(theme.Label, 0.25, 0.16),
	Text: Of(theme.ControlText), Placeholder: Of(theme.Placeholder), TextDisabled: Of(theme.TextDisabled),
	InsetX: 6,
}

// border is the outline of the field ti, hovered or not this frame: Border,
// toward BorderHover while the pointer is over an enabled field that does
// not have the focus.
func (rc *FieldRecipe) border(k *base.Kit, ti *base.TextInput, hovering bool) uint32 {
	r := k.Theme()
	h := hoverT(k, ti.WrapKey, hovering && !ti.Disabled && ti.Focus < 1, base.HoverAuto)
	return tintToward(rc.Border.RGBA(r), rc.BorderHover.RGBA(r), h)
}

// TextField builds a single-line text field editing buf, with the placeholder
// shown while it is empty and no input method is composing. It is
// ui.Context.TextField (caret, selection, mouse, copy, cut, paste, undo and
// input methods) in macOS's bezel; its focus ring shows whenever it has the
// focus, as AppKit's does. It fills the parent's width unless the kit's
// NextWidth says otherwise. FieldOpts.Secure makes it a password field.
//
//	if rexui.TextField(k, "Name", &v.name, "Untitled", rexui.FieldOpts{}).Submitted {
//		v.rename()
//	}
//	if rexui.TextField(k, "Password", &v.pw, "", rexui.FieldOpts{Secure: true}).Submitted {
//		v.unlock(v.pw.Bytes())
//		v.pw.Wipe()
//	}
func TextField(k *base.Kit, label string, buf *ui.TextBuffer, placeholder string, o FieldOpts) base.FieldSignal {
	return field(k, label, buf, placeholder, o, false)
}

// field builds a text field, or with search a search field (SearchLook).
func field(k *base.Kit, label string, buf *ui.TextBuffer, placeholder string, o FieldOpts, search bool) base.FieldSignal {
	c, r := k.Context(), k.Theme()
	rc, sr := &FieldLook, &SearchLook
	if o.Search != nil {
		sr = o.Search
	}
	s := &r.Sizes[o.Size%theme.NumSizes]
	ti := k.BeginTextInput(label, theme.Snap(s.FieldHeight), base.HoverOff)
	h := ti.H
	font := s.Font.Font
	if ti.Mono || o.Variant == FieldMono {
		font = r.Styles[theme.StyleMono].Font
	}
	radius := s.FieldRadius
	padL := pt(k.Scale(), rc.InsetX)
	padR := padL
	var clearW float32
	if search && !sr.Square {
		// AppKit's outline is 26 pt tall outside with corners of about
		// 12.4 pt, between a capsule of the frame (12) and one of the
		// outline (13): half an outline's width less than the outline's
		radius = h/2 - pt(k.Scale(), rc.BorderW)/2
		if r.Continuous {
			// Keep both the field and its bezel circular at the ends.
			// A sub-capsule radius would enable continuous corner smoothing.
			radius = h / 2
		}
	}
	if search {
		padL = pt(k.Scale(), sr.TextX)
		cw, _ := k.IconSize(icon.ClearField)
		clearW = theme.Snap(k.Pt(sr.ClearRight) + cw/2)
		if buf.Len() > 0 {
			padR = clearW + r.Space.S4
		}
	}
	tc := rc.Text.RGBA(r)
	if ti.Disabled {
		tc = rc.TextDisabled.RGBA(r)
	}
	if o.Variant != FieldBorderless {
		c.NextBG(rc.Fill.RGBA(r))
	} else {
		c.NextBG(0)
	}
	c.NextSize(ui.Pct(1), ui.Px(h))
	c.NextRadius(radius)
	c.NextPadding(padL, 0, padR, 0)
	c.NextFont(font)
	c.NextTextColor(tc)
	role := ui.RoleTextField
	if search {
		role = ui.RoleSearchField
	}
	if o.Secure {
		c.NextSecureField()
	}
	res := k.TextInput(&ti, buf, role, search)

	if o.Variant != FieldBorderless {
		if w := k.FieldWidth(&ti); w > 0 {
			bw := pt(k.Scale(), rc.BorderW)
			theme.At(c, -bw, -bw, w+2*bw, h+2*bw)
			c.NextBorder(rc.border(k, &ti, res.Hovering), bw)
			c.NextRadius(radius + bw)
			c.BoxKeyed(ui.DrawBorder|base.Floating, ui.KeyN(ti.WrapKey, 5), nil)
		}
	}
	if search {
		searchDecor(k, &ti, sr, buf, h, clearW, &res)
	}
	if buf.Len() == 0 && placeholder != "" && !k.Composing(res) {
		pc := rc.Placeholder.RGBA(r)
		if ti.Disabled {
			pc = rc.TextDisabled.RGBA(r)
		}
		drawPlaceholder(c, ui.KeyN(ti.WrapKey, 2), placeholder, font, pc, padL, 0, padR, h)
	}
	ring := ti.Visual.TextEntry() // a text-entry control rings however it got the focus
	ringR := radius
	if search { // AppKit rings a search field's frame as a capsule
		ringR = h / 2
	}
	if !o.NoRing {
		k.FocusRing(res.ID, ring, ringR)
	}
	k.EndTextInput(&ti)
	return res
}

// drawPlaceholder draws a field's placeholder in the current parent, the
// field's holder: one line h high, top from the holder's top, between padL
// and padR from its sides. The box is as wide as the holder, never as its
// text, so a placeholder longer than the field ends in "…" inside it (D105)
// from the first frame and at every width. Every drawn placeholder goes
// through here.
func drawPlaceholder(c *ui.Context, key ui.Key, s string, font text.FontKey, col uint32, padL, top, padR, h float32) {
	c.NextPos(0, top)
	c.NextSize(ui.Pct(1), ui.Px(h))
	c.NextPadding(padL, 0, padR, 0)
	c.NextFont(font)
	c.NextTextColor(col)
	c.BoxKeyed(ui.DrawText|base.Floating, key, base.StrBytes(s))
}
