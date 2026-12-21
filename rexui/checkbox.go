package rexui

import (
	"gonativeui/icon"
	"gonativeui/theme"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// CheckboxOpts are a checkbox's options, passed by value.
type CheckboxOpts struct {
	// Size is the control size.
	Size theme.Size
	// Wrap lets a long label break into lines beside the box instead of
	// running on in one: the checkbox then fills the width it is given
	// (the parent's, or the kit's NextSize) and is as high as the label's
	// lines, with the box beside the first. It stays one control: the box
	// is named by the label, a click on any line of it toggles it, and the
	// box shows the hover and the press while the pointer is over the
	// label.
	Wrap bool
	// Detail is a second paragraph under the label, in the callout size and
	// the second grey, part of the same control (a click on it toggles). It
	// makes the checkbox a Wrap one.
	Detail string
	// Row makes the control a row of a list of choices: it wraps, has room
	// round it (CheckboxLook.RowPadX and RowPadY) and lays the rows' hover
	// and press under the whole of it rather than the box alone.
	Row bool
	// Radio draws the box as a radio button's circle and dot, with a radio
	// button's role: one choice of a list whose rows hold more than a label
	// (RadioGroup's are labels alone). The app keeps the others off.
	Radio bool
}

// CheckboxRecipe is the look of checkboxes (and of radio buttons' circles).
// The box's side and corner radius are the theme's (theme.SizeSpec's Check
// and CheckRadius: 16, 14 and 18 pt with circular radii of 5.5, 4.5 and 6.25
// at regular, small and large, as macOS 27.2 draws them).
type CheckboxRecipe struct {
	// Off, OffPressed and OffDisabled fill an unchecked box: systemFill,
	// #00000030 measured pressed (FillPressed), tertiarySystemFill disabled;
	// OffHover under the pointer (FillHover, D107).
	Off, OffHover, OffPressed, OffDisabled Tint
	// On, OnPressed and OnDisabled fill a checked or mixed box: the accent,
	// darker pressed, and secondarySystemFill disabled; OnHover under the
	// pointer (AccentHover).
	On, OnHover, OnPressed, OnDisabled Tint
	// Rim is the one-point rim inside an unchecked box's edge, enabled or
	// not (ControlRim: 3:1 on the surface, D107). A theme that is strict
	// AppKit draws none: AppKit's box is borderless. RimDisabled is the rim
	// of a disabled box (quaternaryLabelColor: the box stays findable).
	Rim, RimDisabled Tint
	// OnInactive and MarkInactive replace On and Mark in a window that is
	// not the key window: AppKit greys the checked box (labelColor at 14 %,
	// #DBDBDB over white and #3E3E3E over #1E1E1E measured) and draws the
	// check in labelColor over it. An unchecked box does not change.
	OnInactive, MarkInactive Tint
	// Mark and MarkDisabled colour the check and the dash.
	Mark, MarkDisabled Tint
	// Label and LabelDisabled colour the label.
	Label, LabelDisabled Tint
	// DashW and DashH are the mixed state's dash at the regular size, in
	// points (7 × 1.75 measured); other sizes scale it with the box.
	DashW, DashH float32
	// Dot is the diameter of a chosen radio button's dot per size, in points
	// (5 measured at regular size, in a 16 pt circle).
	Dot [theme.NumSizes]float32
	// RowPadX, RowPadY and RowRadius are a row's (CheckboxOpts.Row) padding
	// and corners, in points; RowHover and RowPressed fill it.
	RowPadX, RowPadY, RowRadius float32
	RowHover, RowPressed        Tint
	// Detail colours the paragraph under the label.
	Detail Tint
}

// CheckboxLook is the checkboxes' recipe.
var CheckboxLook = CheckboxRecipe{
	Off: Of(theme.Fill1), OffHover: Of(theme.FillHover), OffPressed: Of(theme.FillPressed), OffDisabled: Of(theme.Fill3),
	On: Of(theme.Accent), OnHover: Of(theme.AccentHover), OnPressed: Of(theme.AccentPressed), OnDisabled: Of(theme.Fill2),
	Rim: Of(theme.ControlRim), RimDisabled: Of(theme.Label4),
	Mark: Of(theme.OnAccent), MarkDisabled: Of(theme.Label3),
	OnInactive: OfAlpha(theme.Label, 0.141, 0.142), MarkInactive: Of(theme.Label),
	Label: Of(theme.ControlText), LabelDisabled: Of(theme.TextDisabled),
	DashW: 7, DashH: 1.75,
	Dot:     [theme.NumSizes]float32{theme.SizeRegular: 5, theme.SizeMini: 4, theme.SizeSmall: 4.5, theme.SizeLarge: 6, theme.SizeXLarge: 6},
	RowPadX: theme.Space2, RowPadY: 6, RowRadius: 8,
	RowHover: Of(theme.RowHover), RowPressed: Of(theme.RowPressed), Detail: Of(theme.Label2),
}

// rim is the rim of a box that is on or off and disabled or not: none on,
// and none under strict AppKit.
func (rc *CheckboxRecipe) rim(k *base.Kit, on, disabled bool) uint32 {
	switch {
	case on || strict(k):
		return 0
	case disabled:
		return rc.RimDisabled.RGBA(k.Theme())
	}
	return rc.Rim.RGBA(k.Theme())
}

// Checkbox builds a checkbox that edits *v: a box and its label, which both
// toggle it; Space and Enter toggle it with the focus. Changed is set in the
// frame *v changed.
//
//	rexui.Checkbox(k, "Show hidden files", &v.hidden, rexui.CheckboxOpts{})
func Checkbox(k *base.Kit, label string, v *bool, o CheckboxOpts) base.Signal {
	st := base.Unchecked
	if *v {
		st = base.Checked
	}
	s := CheckboxTri(k, label, &st, o)
	*v = st == base.Checked
	return s
}

// CheckboxTri builds a tri-state checkbox that edits *st; clicking a mixed
// box checks it. The mark fades in over the theme's Micro duration when the
// user checks it (at once under strict AppKit and Reduce Motion).
func CheckboxTri(k *base.Kit, label string, st *base.CheckState, o CheckboxOpts) base.Signal {
	c, r := k.Context(), k.Theme()
	rc := &CheckboxLook
	size := o.Size % theme.NumSizes
	s := &r.Sizes[size]
	t := k.ToggleState(label, st, base.HoverAuto)
	on := t.State != base.Unchecked
	box := theme.Snap(s.Check)
	radius := s.CheckRadius
	role := ui.RoleCheckbox
	if o.Radio {
		radius, role = box/2, ui.RoleRadio
	}
	wrap := o.Wrap || o.Row || o.Detail != ""

	fill, mark, lc := rc.Off.RGBA(r), rc.Mark.RGBA(r), rc.Label.RGBA(r)
	switch {
	case t.Disabled && on:
		fill, mark, lc = rc.OnDisabled.RGBA(r), rc.MarkDisabled.RGBA(r), rc.LabelDisabled.RGBA(r)
	case t.Disabled:
		fill, lc = rc.OffDisabled.RGBA(r), rc.LabelDisabled.RGBA(r)
	case on && t.Inactive:
		fill, mark = rc.OnInactive.RGBA(r), rc.MarkInactive.RGBA(r)
	case on:
		fill = stateFill(rc.On.RGBA(r), rc.OnHover.RGBA(r), rc.OnPressed.RGBA(r), t.Visual)
	default:
		fill = stateFill(fill, rc.OffHover.RGBA(r), rc.OffPressed.RGBA(r), t.Visual)
	}
	bkey := ui.KeyN(t.Key, 1)
	mark = theme.WithAlpha(mark, stateEase(k, bkey, on, r.Motion.Micro))
	rim := rc.rim(k, on, t.Disabled)

	c.NextAxis(ui.AxisX)
	c.NextGap(s.CheckGap)
	switch {
	case wrap:
		rflags := ui.Flags(0)
		if o.Row {
			px, py := k.Pt(rc.RowPadX), k.Pt(rc.RowPadY)
			c.NextPadding(px, py, px, py)
			if !t.Disabled {
				if rf := stateFill(0, rc.RowHover.RGBA(r), rc.RowPressed.RGBA(r), t.Visual); rf&0xFF != 0 {
					c.NextBG(rf)
					c.NextRadius(k.Pt(rc.RowRadius))
					rflags = ui.DrawBackground
				}
			}
		}
		k.BeginToggle(&t, role, ui.Pct(1), ui.Children(1), rflags)
	default:
		c.NextCross(ui.CrossCenter)
		k.BeginToggle(&t, role, ui.Children(1), ui.Px(box), 0)
	}
	c.NextSize(ui.Px(box), ui.Px(box))
	c.NextBG(fill)
	c.NextRadius(radius)
	bflags := ui.DrawBackground
	if rim&0xFF != 0 {
		c.NextBorder(rim, r.Lines.Rim)
		bflags |= ui.DrawBorder
	}
	bx := c.BoxKeyed(bflags, bkey, nil)
	c.Push(bx)
	switch {
	case o.Radio && on:
		dot := pt(k.Scale(), rc.Dot[size])
		theme.At(c, theme.Snap((box-dot)/2), theme.Snap((box-dot)/2), dot, dot)
		c.NextBG(mark)
		c.NextRadius(dot / 2)
		c.BoxKeyed(ui.DrawBackground|base.Floating, ui.KeyN(t.Key, 2), nil)
	case t.State == base.Checked:
		if f, disp := k.Icons().Prepare(c, icon.CheckMark, mark); f != 0 {
			c.NextSize(ui.Px(box), ui.Px(box)) // DrawImage centres the check in the box
			c.BoxKeyed(f, ui.KeyN(t.Key, 2), disp)
		}
	case t.State == base.Mixed:
		f := box / theme.Snap(r.Sizes[theme.SizeRegular].Check)
		dw, dh := theme.Snap(k.Pt(rc.DashW)*f), theme.Snap(k.Pt(rc.DashH)*f)
		theme.At(c, theme.Snap((box-dw)/2), theme.Snap((box-dh)/2), dw, dh)
		c.NextBG(mark)
		c.NextRadius(dh / 2)
		c.BoxKeyed(ui.DrawBackground|base.Floating, ui.KeyN(t.Key, 3), nil)
	}
	c.Pop()
	switch {
	case o.Detail != "":
		// the label and the detail, a column beside the box
		c.NextSize(ui.Pct(1), ui.Children(1))
		c.NextPadding(0, max(0, theme.Snap((box-s.Font.Line)/2)), 0, 0)
		c.NextAxis(ui.AxisY)
		c.NextGap(k.Pt(theme.GridMicro))
		c.Push(c.BoxKeyed(0, ui.KeyN(t.Key, 9025), nil))
		c.NextSize(ui.Pct(1), ui.TextSize(0))
		c.NextFont(s.Font.Font)
		c.NextTextColor(lc)
		c.BoxKeyed(ui.DrawText|ui.WrapText, ui.KeyN(t.Key, 9024), base.StrBytes(t.Name))
		dc := rc.Detail.RGBA(r)
		if t.Disabled {
			dc = lc
		}
		c.NextSize(ui.Pct(1), ui.TextSize(0))
		c.NextFont(r.Styles[theme.StyleCallout].Font)
		c.NextTextColor(dc)
		c.BoxKeyed(ui.DrawText|ui.WrapText, ui.KeyN(t.Key, 9026), base.StrBytes(o.Detail))
		c.Pop()
	case wrap && t.Name != "":
		// the label takes the room the box leaves; its first line is
		// centred on the box
		c.NextSize(ui.Pct(1), ui.TextSize(0))
		c.NextPadding(0, max(0, theme.Snap((box-s.Font.Line)/2)), 0, 0)
		c.NextFont(s.Font.Font)
		c.NextTextColor(lc)
		c.BoxKeyed(ui.DrawText|ui.WrapText, ui.KeyN(t.Key, 9024), base.StrBytes(t.Name))
	default:
		k.Text(4, t.Name, s.Font.Font, lc, ui.AlignLeft, box)
	}
	k.FocusRing(bx, t.Visual, radius)
	return k.EndToggle(&t)
}
