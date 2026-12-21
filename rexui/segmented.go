package rexui

import (
	"gonativeui/theme"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// SegmentedRole is what a segmented control is to the accessibility tree.
type SegmentedRole uint8

const (
	// SegmentedChoice is a select-one control: a radio group.
	SegmentedChoice SegmentedRole = iota
	// SegmentedTabs switches the content below it: a tab list of tabs.
	SegmentedTabs
)

// SegmentedOpts are a segmented control's options, passed by value.
type SegmentedOpts struct {
	// Size is the control size.
	Size theme.Size
	// Role is the accessibility role.
	Role SegmentedRole
}

// SegmentedRecipe is the look of select-one segmented controls (macOS 27.2:
// segments as wide as their labels on a secondarySystemFill track, the chosen
// one an accent pill with a white label, a one-point divider between two
// segments that are not chosen).
type SegmentedRecipe struct {
	// Track fills the control, TrackDisabled when disabled.
	Track, TrackDisabled Tint
	// Selected fills the chosen segment, SelectedDisabled when disabled;
	// SelectedLabel colours its label.
	Selected, SelectedDisabled, SelectedLabel Tint
	// SelectedInactive replaces Selected in a window that is not the key
	// window: labelColor at 12.8 % over the track (#CDCDCD, #4A4A4A
	// measured), with the label in Label, as the others.
	SelectedInactive Tint
	// Label, LabelDisabled colour the other segments' labels; Hover fills a
	// segment that is not chosen under the pointer (D107), Pressed a pressed
	// one. The chosen segment does not hover: choosing it again does
	// nothing.
	Label, LabelDisabled, Hover, Pressed Tint
	// Divider colours the dividers (tertiaryLabelColor over the track
	// matches the measured #B4B4B4 / #606060), DividerW is their width and
	// DividerH their height per size, in points.
	Divider  Tint
	DividerW float32
	DividerH [theme.NumSizes]float32
	// Capsule makes the track and the chosen segment capsules at every
	// size (Rex's tab capsule); otherwise the size's corner radius.
	Capsule bool
	// Inset is the track's margin round the segments, in points: the chosen
	// one is then a tile in the track, rounded that much less than it, and
	// not a stretch of it (0: AppKit's, flush).
	Inset float32
	// Raised lifts the chosen segment off the track: a hairline and a
	// contact shadow (theme.LiftControl's), so that it reads as chosen on a
	// surface of its own colour.
	Raised bool
}

// SegmentedLook is the segmented controls' recipe: Rex's capsule track with
// the chosen segment in a quiet tint of the accent under the label's colour
// (ToggleOnLook's), not a block of the accent.
var SegmentedLook = SegmentedRecipe{
	Track: Of(theme.Fill2), TrackDisabled: Of(theme.FillDisabled),
	Selected: OfAlpha(theme.Accent, 0.14, 0.24), SelectedDisabled: Of(theme.Fill2), SelectedLabel: Of(theme.Label),
	SelectedInactive: OfAlpha(theme.Label, 0.128, 0.126),
	Label:            Of(theme.Label), LabelDisabled: Of(theme.TextDisabled), Hover: Of(theme.Fill3), Pressed: Of(theme.FillPressed),
	Divider: Of(theme.Label3), DividerW: 1,
	DividerH: [theme.NumSizes]float32{theme.SizeRegular: 12, theme.SizeMini: 8, theme.SizeSmall: 10, theme.SizeLarge: 14, theme.SizeXLarge: 16},
	Capsule:  true,
}

// SegmentedControl builds a select-one segmented control, one segment per
// option, that edits *sel. The chosen segment is the tab stop; the arrow keys
// move the choice and the focus together. Changed is set in the frame the
// choice changed.
//
//	rexui.SegmentedControl(k, "View", &v.view, []string{"Icons", "List", "Columns"}, rexui.SegmentedOpts{})
func SegmentedControl(k *base.Kit, label string, sel *int, options []string, o SegmentedOpts) base.Signal {
	c, r := k.Context(), k.Theme()
	rc := &SegmentedLook
	size := o.Size % theme.NumSizes
	s := &r.Sizes[size]
	n := len(options)
	ch := k.ChoiceState(label, sel, n)
	h := theme.Snap(s.Height)
	disabled := k.Disabled()

	track := rc.Track.RGBA(r)
	if disabled {
		track = rc.TrackDisabled.RGBA(r)
	}
	groupRole, itemRole := ui.RoleRadioGroup, ui.RoleRadio
	if o.Role == SegmentedTabs {
		groupRole, itemRole = ui.RoleTabList, ui.RoleTab
	}
	radius := s.Radius
	if rc.Capsule {
		radius = h / 2
	}
	c.NextRole(groupRole)
	c.NextSemName(ch.Name)
	c.NextAxis(ui.AxisX)
	c.NextBG(track)
	c.NextRadius(radius)
	in := pt(k.Scale(), rc.Inset)
	c.NextPadding(in, in, in, in)
	k.ApplySize(ui.Children(1), ui.Px(h))
	sh, sr := h-2*in, max(radius-in, 0) // a segment's height and corners
	gid := c.BoxKeyed(ui.DrawBackground, ch.Key, nil)
	c.Push(gid)
	var ring base.Visual
	focused := false
	dw, dh := pt(k.Scale(), rc.DividerW), pt(k.Scale(), rc.DividerH[size])
	for i, opt := range options {
		it := k.ChoiceItem(&ch, i, opt, base.HoverAuto)
		if it.Ring > ring.Ring {
			ring = it.Visual
		}
		var fill uint32
		lc := rc.Label.RGBA(r)
		switch {
		case it.On && disabled:
			fill, lc = rc.SelectedDisabled.RGBA(r), rc.LabelDisabled.RGBA(r)
		case it.On && it.Inactive:
			fill = rc.SelectedInactive.RGBA(r)
		case it.On:
			fill, lc = rc.Selected.RGBA(r), rc.SelectedLabel.RGBA(r)
		case disabled:
			lc = rc.LabelDisabled.RGBA(r)
		default:
			fill = stateFill(0, rc.Hover.RGBA(r), rc.Pressed.RGBA(r), it.Visual)
		}
		flags := ui.DrawText
		if fill&0xFF != 0 {
			flags |= ui.DrawBackground
		}
		if rc.Raised && it.On && !disabled {
			flags |= nextRaised(k)
		}
		c.NextBG(fill)
		c.NextRadius(sr)
		c.NextFont(s.Font.Font)
		c.NextTextColor(lc)
		c.NextAlign(ui.AlignCenter)
		k.BeginChoiceItem(&ch, &it, itemRole, ui.TextSize(2*s.PadX), ui.Px(sh), flags, base.StrBytes(opt))
		// a divider at the segment's right edge, between two segments that
		// are not chosen
		if i < n-1 && i != ch.Sel && i+1 != ch.Sel {
			rr := c.Rect(it.ID)
			if sw := rr[2] - rr[0]; sw > 0 {
				theme.At(c, sw-dw/2, theme.Snap((sh-dh)/2), dw, dh)
				c.NextBG(rc.Divider.RGBA(r))
				c.NextAuditExempt(ui.AuditOverflow.Mask()) // it straddles the seam with the next segment
				c.BoxKeyed(ui.DrawBackground|base.Floating, ui.KeyN(it.Key, 1), nil)
			}
		}
		focused = focused || c.Focused(it.ID)
		k.EndPress(&it.Press)
	}
	c.Pop()
	k.FocusRing(gid, ring, radius)
	// a segment has the focus now, however it got it (not the ring's
	// animation, which shows only keyboard focus and fades after it left)
	return base.Signal{ID: gid, Changed: ch.Changed, Focused: focused}
}
