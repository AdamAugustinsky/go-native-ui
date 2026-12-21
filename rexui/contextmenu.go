package rexui

import (
	"gonativeui/icon"
	"gonativeui/menu"
	"gonativeui/theme"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// OnContextMenu pops up a native context menu for the component with root box
// id (a row's Signal.ID) when it is right-clicked (or clicked with Ctrl), and
// reports the item chosen from it in a later frame. build runs only on the
// click, to put the menu's items in *items for what was clicked: the chat's
// state, the user's labels as a submenu with check marks, enabled and disabled
// entries. The menu is native where the app has native menus
// (ui.Context.NativeMenus); elsewhere nothing opens (ContextMenu draws one).
//
//	s := rexui.ChatListRow(k, label, title, preview, when, opts)
//	if item, ok := rexui.OnContextMenu(k, s.ID, func(m *[]ui.MenuItem) { *m = append(*m, ui.MenuItem{ID: 1, Title: "Archive"}) }); ok { archive(item) }
//
// A frame without a click does no work and allocates nothing.
func OnContextMenu(k *base.Kit, id ui.ID, build func(items *[]ui.MenuItem)) (item int, ok bool) {
	c := k.Context()
	if c.Signal(id).RightClicked {
		items := k.MenuScratch()
		build(items)
		TidyMenu(items)
		in := c.Input()
		c.ContextMenu(id, in.MouseX, in.MouseY, *items)
	}
	item, out := c.ContextMenuResult(id)
	return item, out == ui.MenuChosen
}

// ContextMenu is the one call for a context menu on a component (the phase 8
// plan's C5): the native menu where the app has native menus (macOS,
// OnContextMenu), and a drawn menu with the same items elsewhere (Windows,
// Linux, offscreen), so an app writes one path. It takes OnContextMenu's
// arguments and reports the chosen item the same way.
//
// The drawn menu opens on a right-click at the pointer, and on Shift+F10 or
// the accessibility "show menu" action below the component. It is a popup
// overlay built inside this call, in this call's frames, until a choice, a
// press outside or Escape closes it: the arrow keys move between the items,
// Right opens a submenu and Left closes it, Enter and Space choose. Its items
// are the ones build made on the click (base.Kit.MenuItems), shown until it
// closes, so a submenu's slice must stay unchanged while it is open. It
// shows check marks, Lucide icons (MenuItem.Icon; Symbol is the native
// menu's), key equivalents (as hints), disabled and destructive items,
// section headers, separators and submenus. Each item has a
// mnemonic (base.Mnemonics): its Key when it has no modifiers (Key 'N' shows
// "N" and N chooses the item), else a free letter of its title; typing it, with
// or without Alt, chooses the item while the menu is open, and it is
// underlined when the keyboard opened the menu (off macOS). A choice is reported
// in the frame it is made; a frame that does not call ContextMenu for the
// open menu's component closes it.
func ContextMenu(k *base.Kit, id ui.ID, build func(items *[]ui.MenuItem)) (item int, ok bool) {
	c := k.Context()
	if c.NativeMenus() || id == 0 {
		return OnContextMenu(k, id, build)
	}
	pop := k.Popup()
	owner := c.KeyOf(id)
	keyed := false
	if !k.Disabled() {
		s := c.Signal(id)
		keyed = s.Action&ui.ActShowMenu != 0 || (c.Focused(id) && c.TakeKey(ui.KeyF10, ui.ModShift))
		if s.RightClicked || keyed {
			items := k.MenuScratch()
			build(items)
			TidyMenu(items)
			at := c.Rect(id)
			at = [4]float32{at[0], at[3], at[0], at[3]}
			if !keyed {
				in := c.Input()
				at = [4]float32{in.MouseX, in.MouseY, in.MouseX, in.MouseY}
			}
			k.OpenPopup(base.PopupItems, owner, 0, at)
		}
	}
	if !pop.OpenBy(base.PopupItems, owner) {
		return 0, false
	}
	k.KeepPopup()
	cm := contextMenu{k: k, chosen: -1, keyed: keyed}
	cm.panel(0, menuRows{items: k.MenuItems()}, pop.At, 0, ui.PlaceBelow, ui.HashString(owner, "contextmenu"))
	if cm.chosen >= 0 {
		return cm.item, true
	}
	return 0, false
}

// MenuAt is ContextMenu for a menu the app opens itself, at (x, y) in window
// pixels, in the frame open is true: a component whose right-click the app
// tells apart itself (Zap's message bubble, which holds links, reactions and
// media, so the bubble's own box is rarely the one clicked). It is native
// where the app has native menus and drawn elsewhere, with ContextMenu's
// keys, and its items are tidied the same way (TidyMenu). id is a box built
// in every frame while the menu may be open (the screen's own): the result
// comes back to it. Call it in every such frame. It reports the chosen item,
// and closed once the menu has gone (chosen, dismissed, or never opened
// because build made no items), so the app can stop marking what the menu
// is about.
//
//	if right { v.menuOpen, v.at = true, pointer }
//	if v.menuOpen {
//		item, ok, closed := rexui.MenuAt(k, screenID, right, v.at[0], v.at[1], v.items)
//		if ok { v.act(item) }
//		v.menuOpen = !closed
//	}
func MenuAt(k *base.Kit, id ui.ID, open bool, x, y float32, build func(items *[]ui.MenuItem)) (item int, ok, closed bool) {
	c := k.Context()
	if id == 0 {
		return 0, false, true
	}
	if c.NativeMenus() {
		if open {
			items := k.MenuScratch()
			build(items)
			TidyMenu(items)
			if len(*items) == 0 || !c.ContextMenu(id, x, y, *items) {
				return 0, false, true
			}
		}
		item, out := c.ContextMenuResult(id)
		return item, out == ui.MenuChosen, out != ui.MenuPending
	}
	pop := k.Popup()
	owner := c.KeyOf(id)
	if open && !k.Disabled() {
		items := k.MenuScratch()
		build(items)
		TidyMenu(items)
		if len(*items) == 0 {
			return 0, false, true
		}
		k.OpenPopup(base.PopupItems, owner, 0, [4]float32{x, y, x, y})
	}
	if !pop.OpenBy(base.PopupItems, owner) {
		return 0, false, true
	}
	k.KeepPopup()
	cm := contextMenu{k: k, chosen: -1}
	cm.panel(0, menuRows{items: k.MenuItems()}, pop.At, 0, ui.PlaceBelow, ui.HashString(owner, "menuat"))
	if cm.chosen >= 0 {
		return cm.item, true, true
	}
	return 0, false, !pop.OpenBy(base.PopupItems, owner)
}

// DropdownMenu is the menu of a button (T3 Code's and the web's dropdown
// menus, the composer's "+" and "…"): a click on the component with root box
// id (a button's Signal.ID), or Enter or Space on it, opens a drawn menu below
// it (above it where there is no room below), on every OS; it reports the
// chosen item in the frame it is chosen. build makes the items on the click
// and again in every frame while the menu is open, so they follow the app's
// state (a list that loads after the menu opens); keep it cheap. The menu is ContextMenu's drawn menu, with
// its icons, headers, arrow keys, submenus, mnemonics and Escape; the
// keyboard opens it with the first item focused. A press outside closes it,
// and a press on the button closes it without opening it again. Call it in
// every frame that builds the button, after the button.
//
//	b := rexui.IconButton(k, icon.Plus, "Add", rexui.IconButtonOpts{})
//	if item, ok := rexui.DropdownMenu(k, b.ID, func(m *[]ui.MenuItem) {
//		*m = append(*m, ui.MenuItem{Header: true, Title: "Attach"}, ui.MenuItem{ID: 1, Title: "File…", Icon: "paperclip"})
//	}); ok { attach(item) }
func DropdownMenu(k *base.Kit, id ui.ID, build func(items *[]ui.MenuItem)) (item int, ok bool) {
	c := k.Context()
	if id == 0 {
		return 0, false
	}
	pop := k.Popup()
	owner := c.KeyOf(id)
	keyed := false
	if !k.Disabled() {
		s := c.Signal(id)
		if s.Clicked || s.Activated {
			keyed = s.Activated
			items := k.MenuScratch()
			build(items)
			TidyMenu(items)
			at := c.Rect(id) // a step off the button, over or under it
			at[1] -= k.Pt(theme.Space1)
			at[3] += k.Pt(theme.Space1)
			k.OpenPopup(base.PopupItems, owner, 0, at)
		}
	}
	if !pop.OpenBy(base.PopupItems, owner) {
		return 0, false
	}
	if !keyed && !c.Signal(id).Clicked {
		items := k.MenuScratch()
		build(items) // the items of this frame
		TidyMenu(items)
	}
	k.KeepPopup()
	cm := contextMenu{k: k, chosen: -1, keyed: keyed}
	cm.panel(0, menuRows{items: k.MenuItems()}, pop.At, id, ui.PlaceBelow, ui.HashString(owner, "dropdown"))
	if cm.chosen >= 0 {
		return cm.item, true
	}
	return 0, false
}

// TidyMenu puts a menu's items in the shape T3 Code gives its menus (its
// Electron menu builder, 2026-11-03): no separator first, last or after
// another, and one before the first destructive item when it does not start
// a group already, so Delete stands apart from what is safe to click. The
// menus of ContextMenu, OnContextMenu and DropdownMenu are tidied this way;
// submenus are the app's to shape. It works in place and allocates only to
// grow the slice by the one separator it may add.
func TidyMenu(items *[]ui.MenuItem) {
	s := *items
	out := s[:0]
	for _, it := range s {
		if it.Separator && (len(out) == 0 || out[len(out)-1].Separator) {
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	for i, it := range out {
		if !it.Destructive || it.Separator {
			continue
		}
		if i > 0 && !out[i-1].Separator && !out[i-1].Header {
			out = append(out, ui.MenuItem{})
			copy(out[i+1:], out[i:])
			out[i] = ui.MenuSeparator
		}
		break
	}
	*items = out
}

// MenuRecipe is the look of a drawn menu (ContextMenu off macOS): AppKit's
// menu metrics (theme.ListSizes' 24 pt items, 5 pt padding, 11 pt
// separators) on the raised surface, with the emphasised selection.
type MenuRecipe struct {
	// RowH is an item's height, Pad the panel's padding, SepH a separator's
	// height, RowPad an item's inset from the panel's sides, Gap the space
	// between an item's parts, all in points; Radius is the panel's corner
	// radius, RowRadius an item's, MinW the narrowest the menu is.
	RowH, Pad, SepH, RowPad, Gap, Radius, RowRadius, MinW float32
	// IconPt is the side of an item's icon (MenuItem.Icon), in points.
	IconPt float32
	// Selected is the highlighted item's fill; Text, Disabled, Destructive
	// and Shortcut colour an item's title and its key equivalent, OnSelected
	// a highlighted one's; Separator is a separator's line; Icon colours an
	// item's icon (a highlighted, disabled or destructive item's takes its
	// title's colour); Header is a section header's title.
	Selected, Text, Disabled, Destructive, Shortcut, OnSelected, Separator, Icon, Header Tint
	// HeaderStyle is a section header's text style.
	HeaderStyle theme.TextStyle
}

// MenuLook is the drawn menus' recipe.
var MenuLook = MenuRecipe{
	RowH: 24, Pad: 5, SepH: 11, RowPad: 8, Gap: 6, Radius: 10, RowRadius: 6, MinW: 160, IconPt: 16,
	Selected: Of(theme.Selection), Text: Of(theme.Label), Disabled: Of(theme.Label3),
	Destructive: Of(theme.Red), Shortcut: Of(theme.Label2), OnSelected: Of(theme.OnSelection),
	Separator: Of(theme.Separator), Icon: Of(theme.Label2), Header: Of(theme.Label2),
	HeaderStyle: theme.StyleSubheadline,
}

// contextMenu builds the drawn menu of one frame.
type contextMenu struct {
	k      *base.Kit
	keyed  bool // the keyboard opened the menu this frame
	chosen int  // the level the choice was made at, -1 for none
	item   int  // the chosen item's ID
}

// shortcutLabel is the key equivalent of it as text ("" for none), in buf.
func shortcutLabel(buf []byte, it *ui.MenuItem) []byte {
	if it.Key == 0 {
		return buf[:0]
	}
	key := it.Key
	if key >= 'a' && key <= 'z' {
		key -= 'a' - 'A'
	}
	return menu.Shortcut{Key: key, Mods: it.Mods}.AppendLabel(buf[:0])
}

// panel builds the menu of items at nesting level, placed against anchor, or
// against box on of this frame when it is not 0 (a button, a submenu's
// item), and the submenu open from it.
func (m *contextMenu) panel(level int, items menuRows, anchor [4]float32, on ui.ID, place ui.Placement, okey ui.Key) {
	k := m.k
	c, r := k.Context(), k.Theme()
	pop := k.Popup()
	rc := &MenuLook
	sc := k.Scale()
	if level >= base.MaxMenuDepth {
		return
	}
	font := r.Styles[theme.StyleMenu].Font
	rowH, pad, sepH, rowPad, gap := pt(sc, rc.RowH), pt(sc, rc.Pad), pt(sc, rc.SepH), pt(sc, rc.RowPad), pt(sc, rc.Gap)
	checkW, _ := k.IconSize(icon.Check)
	chevW, chevH := k.IconSize(icon.ChevronRight)
	checkW, chevW = theme.Snap(checkW), theme.Snap(chevW)

	// the widths: the widest title and the widest key equivalent; the
	// columns of the marks and the icons
	hfont := r.Styles[rc.HeaderStyle].Font
	buf := k.MenuLabelScratch(level)
	var lw, sw, hw float32
	hasSub, hasIcon, hasMark := false, false, false
	for i := 0; i < items.len(); i++ {
		it := items.item(i)
		switch {
		case it.Separator:
			continue
		case it.Header:
			hw = max(hw, k.TextWidth(hfont, it.Title))
			continue
		}
		lw = max(lw, k.TextWidth(font, it.Title))
		sw = max(sw, k.TextWidthBytes(font, shortcutLabel(buf, &it)))
		hasSub = hasSub || items.hasSub(i)
		hasIcon = hasIcon || it.Icon != ""
		hasMark = hasMark || it.Mark != ui.MarkNone
	}
	// a menu of icons and no marks has no mark column (T3 Code's menus);
	// any other keeps AppKit's
	markW := checkW + gap
	if hasIcon && !hasMark {
		markW = 0
	}
	var iconW float32
	if hasIcon {
		iconW = theme.Snap(pt(sc, rc.IconPt)) + gap
	}
	lw, sw = ui.CeilText(lw), theme.Snap(sw) // a title's box is never narrower than its text
	lw = max(lw, ui.CeilText(hw)-iconW)      // a header starts where the icons do
	rowW := 2*rowPad + markW + iconW + lw
	if sw > 0 {
		rowW += 2*gap + sw
	}
	if hasSub {
		rowW += gap + chevW
	}
	w := max(theme.Snap(rowW+2*pad), pt(sc, rc.MinW))
	rowW = w - 2*pad

	// the mnemonics: an item's Key without modifiers, else a letter of its title
	var mns base.Mnemonics
	for i := 0; i < items.len(); i++ {
		it := items.item(i)
		want := items.mnemonic(i)
		if it.Separator || it.Header {
			mns.Add("", 0)
		} else {
			mns.Add(it.Title, want)
		}
	}
	mns.Resolve()
	if !k.Disabled() && pop.Hi[level] < 0 { // the innermost open menu takes its letters
		m.letter(level, items, &mns, okey)
	}
	show := k.ShowMnemonics()

	// the panel: the floating surface the popovers and dialogs share,
	// fading in over the theme's Micro; in a window too short for it, its
	// length is the room the usable area leaves and its items scroll
	c.NextBG(theme.Over(r.Colors[theme.Raised], r.Colors[theme.Window]|0xFF))
	surf := NextOverlaySurface(k, pt(sc, rc.Radius))
	c.NextPadding(pad, pad, pad, pad)
	c.NextAxis(ui.AxisY)
	c.NextSize(ui.Px(w), ui.Children(0))
	c.NextRole(ui.RoleMenu)
	c.NextFlags(ui.DrawBackground | ui.ScrollY | ui.Clip | surf)
	if items.model != nil {
		c.NextSemName(items.model.Menus()[items.index].Title)
	}
	c.PushOpacity(menuEnter(k, okey))
	c.NextOverlay(ui.OverlayOpts{Fit: true})
	var os ui.OverlaySignal
	if on != 0 {
		os = c.BeginOverlayOn(okey, ui.OverlayPopup, on, place)
	} else {
		os = c.BeginOverlay(okey, ui.OverlayPopup, anchor, place)
	}
	if os.Dismissed {
		if level == 0 {
			m.close()
		} else {
			pop.Hi[level-1] = -1
		}
	}
	// the panel itself takes the focus when the pointer opens the menu, so
	// that no item is highlighted and Down and Up then reach the first and
	// the last item; the keyboard opens it with the first item focused
	panel := c.BoxKeyed(ui.Focusable, ui.KeyN(okey, 1), nil)
	opened := os.Rect == [4]float32{}
	focusFirst := opened && ((items.model != nil) || (level == 0 && m.keyed) || (level > 0 && c.FocusVisible()))

	n := items.len()
	var nv base.PopupNav
	var first, last ui.Key
	anyFocused := false
	active := !k.Inactive()
	for i := 0; i < items.len(); i++ {
		it := items.item(i)
		if it.Separator {
			c.NextSize(ui.Pct(1), ui.Px(sepH))
			sep := c.BoxKeyed(0, ui.KeyN(okey, uint64(1000+i)), nil)
			c.Push(sep)
			theme.At(c, rowPad, theme.Snap((sepH-r.Lines.Hairline)/2), rowW-2*rowPad, r.Lines.Hairline)
			c.NextBG(rc.Separator.RGBA(r))
			c.BoxKeyed(ui.DrawBackground|base.Floating, ui.KeyN(okey, uint64(2000+i)), nil)
			c.Pop()
			continue
		}
		if it.Header {
			c.NextAxis(ui.AxisX)
			c.NextCross(ui.CrossCenter)
			c.NextPadding(rowPad+markW, 0, rowPad, 0)
			c.NextSize(ui.Px(rowW), ui.Px(rowH))
			c.Push(c.BoxKeyed(0, ui.KeyN(okey, uint64(3000+i)), nil))
			c.NextSize(ui.Pct(1), ui.Px(rowH))
			c.NextFont(hfont)
			c.NextTextColor(rc.Header.RGBA(r))
			c.NextRole(ui.RoleLabel)
			c.NextSemName(it.Title)
			c.BoxKeyed(ui.DrawText|ui.FadeOverflowX, ui.KeyN(okey, uint64(4000+i)), base.StrBytes(it.Title))
			c.Pop()
			continue
		}
		key := ui.KeyN(okey, uint64(i+2))
		disabled := it.Disabled || k.Disabled()
		subOpen := items.hasSub(i) && pop.Hi[level] == int32(i)
		hi := !disabled && (c.FocusKey() == key || subOpen)
		fill, fg, fg2, fgi := uint32(0), rc.Text.RGBA(r), rc.Shortcut.RGBA(r), rc.Icon.RGBA(r)
		switch {
		case disabled:
			fg, fg2, fgi = rc.Disabled.RGBA(r), rc.Disabled.RGBA(r), rc.Disabled.RGBA(r)
		case hi && active:
			fill, fg, fg2, fgi = rc.Selected.RGBA(r), rc.OnSelected.RGBA(r), rc.OnSelected.RGBA(r), rc.OnSelected.RGBA(r)
		case it.Destructive:
			fg, fgi = rc.Destructive.RGBA(r), rc.Destructive.RGBA(r)
		}
		flags := ui.DrawBackground | ui.Clickable | ui.Focusable
		if disabled {
			flags = ui.Disabled
		}
		role := ui.RoleMenuItem
		var state ui.SemState
		if it.Mark != ui.MarkNone {
			role = ui.RoleMenuItemCheckbox
			if it.Mark == ui.MarkOn {
				state = ui.SemChecked
			}
		}
		if subOpen {
			state |= ui.SemExpanded
		}
		c.NextBG(fill)
		c.NextRadius(pt(sc, rc.RowRadius))
		c.NextAxis(ui.AxisX)
		c.NextCross(ui.CrossCenter)
		c.NextPadding(rowPad, 0, rowPad, 0)
		c.NextSize(ui.Px(rowW), ui.Px(rowH))
		c.NextRole(role)
		c.NextSemName(it.Title)
		c.NextSemState(state)
		c.NextSemPos(i, n)
		row := c.BoxKeyed(flags, key, nil)
		c.Push(row)
		// the mark column
		if markW > 0 {
			switch it.Mark {
			case ui.MarkOn:
				c.NextSize(ui.Px(checkW), ui.Px(rowH))
				k.Icon(icon.Check, fg)
			case ui.MarkMixed:
				c.NextSize(ui.Px(checkW), ui.Px(rowH))
				c.NextFont(font)
				c.NextTextColor(fg)
				c.NextAlign(ui.AlignCenter)
				c.BoxKeyed(ui.DrawText, ui.KeyN(key, 1), base.StrBytes("–"))
			default:
				c.NextSize(ui.Px(checkW), ui.Px(rowH))
				c.BoxKeyed(0, ui.KeyN(key, 1), nil)
			}
			c.NextSize(ui.Px(gap), ui.Px(rowH))
			c.BoxKeyed(0, ui.KeyN(key, 5), nil)
		}
		// the icon column
		if hasIcon {
			c.NextSize(ui.Px(iconW-gap), ui.Px(rowH))
			c.NextCross(ui.CrossCenter)
			c.NextJustify(ui.JustifyCenter)
			c.Push(c.BoxKeyed(0, ui.KeyN(key, 8), nil))
			if it.Icon != "" {
				k.Icon(k.NamedIcon(it.Icon), fgi)
			}
			c.Pop()
			c.NextSize(ui.Px(gap), ui.Px(rowH))
			c.BoxKeyed(0, ui.KeyN(key, 9), nil)
		}
		c.NextSize(ui.Pct(1), ui.Px(rowH))
		c.NextFont(font)
		c.NextTextColor(fg)
		c.BoxKeyed(ui.DrawText|ui.FadeOverflowX, ui.KeyN(key, 2), base.StrBytes(it.Title))
		if _, off := mns.At(i); show && off >= 0 && !disabled {
			k.MnemonicUnderline(ui.KeyN(key, 7), font, it.Title, off, rowPad+markW+iconW, 0, rowH, fg)
		}
		if lab := shortcutLabel(buf, &it); len(lab) > 0 {
			c.NextSize(ui.Px(sw+2*gap), ui.Px(rowH))
			c.NextFont(font)
			c.NextTextColor(fg2)
			c.NextAlign(ui.AlignRight)
			c.BoxKeyed(ui.DrawText, ui.KeyN(key, 3), lab)
		} else if sw > 0 {
			c.NextSize(ui.Px(sw+2*gap), ui.Px(rowH))
			c.BoxKeyed(0, ui.KeyN(key, 3), nil)
		}
		if items.hasSub(i) {
			c.NextSize(ui.Px(gap), ui.Px(rowH))
			c.BoxKeyed(0, ui.KeyN(key, 6), nil)
			c.NextSize(ui.Px(chevW), ui.Px(chevH))
			k.Icon(icon.ChevronRight, fg)
		}
		c.Pop()

		if !disabled {
			if first == 0 {
				first = key
			}
			last = key
			nv.Arrive(c, key)
			if focusFirst {
				c.SetFocus(key)
				c.SetFocusVisible(true)
				focusFirst = false
			}
			s := c.Signal(row)
			if s.Hovering && k.MouseMoved() {
				c.SetFocus(key)
				c.SetFocusVisible(false)
				if items.hasSub(i) {
					k.OpenSubmenu(level, i, key)
				} else if pop.Hi[level] >= 0 {
					pop.Hi[level] = -1
					c.RequestFrame()
				}
			}
			focused := c.Focused(row)
			anyFocused = anyFocused || focused
			switch {
			case s.Clicked || s.Activated:
				if items.hasSub(i) {
					k.OpenSubmenu(level, i, key)
				} else if m.chosen < 0 {
					m.chosen, m.item = level, it.ID
				}
			case focused && items.hasSub(i) && c.TakeKey(ui.KeyRight, 0):
				k.OpenSubmenu(level, i, key)
			case focused && level == 0 && items.model != nil && pop.Kind == base.PopupMenu && c.TakeKey(ui.KeyLeft, 0):
				k.StepMenuBar(-1)
			case focused && level == 0 && items.model != nil && pop.Kind == base.PopupMenu && !items.hasSub(i) && c.TakeKey(ui.KeyRight, 0):
				k.StepMenuBar(1)
			case focused && level > 0 && c.TakeKey(ui.KeyLeft, 0):
				c.SetFocus(pop.Row[level-1])
				c.SetFocusVisible(true)
				pop.Hi[level-1] = -1
				c.RequestFrame()
			}
			nv.At(c, key, focused)
		}
		if subOpen {
			c.Push(row)
			m.panel(level+1, items.sub(i), c.Rect(row), row, ui.PlaceRight, subKey(okey, i))
			c.Pop()
		}
	}
	nv.End(c)
	if !anyFocused && c.Focused(panel) {
		switch {
		case first != 0 && c.TakeKey(ui.KeyDown, 0):
			c.SetFocus(first)
			c.SetFocusVisible(true)
		case last != 0 && c.TakeKey(ui.KeyUp, 0):
			c.SetFocus(last)
			c.SetFocusVisible(true)
		}
	}
	c.EndOverlay()
	c.PopOpacity()
	if level == 0 && m.chosen >= 0 {
		if items.model != nil {
			k.ChooseCommand(menu.ID(m.item))
		} else {
			m.close()
		}
	}
}

// letter chooses the item of the open menu (items at level, overlay key okey)
// whose mnemonic was typed this frame, with or without Alt: an item is
// chosen, a submenu opens; when several items have the letter, the focus
// moves to the next of them instead.
func (m *contextMenu) letter(level int, items menuRows, mns *base.Mnemonics, okey ui.Key) {
	k := m.k
	c := k.Context()
	letter, at := base.TypedMnemonic(c, 0)
	if at < 0 {
		letter, at = base.TypedMnemonic(c, ui.ModAlt)
	}
	if at < 0 {
		return
	}
	from := -1
	for i := 0; i < items.len(); i++ {
		if c.FocusKey() == ui.KeyN(okey, uint64(i+2)) {
			from = i
		}
	}
	i, n := mns.Find(letter, from)
	if i < 0 {
		return
	}
	base.ClaimMnemonic(c, at)
	it := items.item(i)
	if it.Disabled || it.Header {
		return
	}
	key := ui.KeyN(okey, uint64(i+2))
	c.SetFocus(key)
	c.SetFocusVisible(true)
	switch {
	case n > 1:
		c.RequestFrame()
	case items.hasSub(i):
		k.OpenSubmenu(level, i, key)
	case m.chosen < 0:
		m.chosen, m.item = level, it.ID
	}
}

// subKey is the overlay key of the submenu of item i of the menu okey.
func subKey(okey ui.Key, i int) ui.Key { return ui.KeyN(okey, uint64(10000+i)) }

// close closes the menu and gives the focus back to the box that had it
// when the menu opened.
func (m *contextMenu) close() {
	k := m.k
	c := k.Context()
	pop := k.Popup()
	if r := pop.Restore; r != 0 {
		c.SetFocus(r)
	}
	pop.Reset()
	c.RequestFrame()
}

// DrawMenu draws a menu from the kit's command model using the same panel,
// navigation and styling as ContextMenu. Choices reach Command next frame.
func DrawMenu(k *base.Kit, index int, anchor [4]float32, place ui.Placement) {
	model := k.Menu()
	if model == nil || index < 0 || index >= len(model.Menus()) {
		return
	}
	cm := contextMenu{k: k, chosen: -1}
	cm.panel(0, menuRows{model: model, index: index}, anchor, 0, place, ui.KeyN(base.PopupKeyBase, uint64(index+1)))
}

// menuRows adapts the two public menu models without copying their items.
type menuRows struct {
	items []ui.MenuItem
	model *menu.Model
	index int
}

func (s menuRows) len() int {
	if s.model != nil {
		return len(s.model.Menus()[s.index].Items)
	}
	return len(s.items)
}

func (s menuRows) mnemonic(i int) rune {
	if s.model != nil {
		it := s.model.Menus()[s.index].Items[i]
		switch it.Kind {
		case menu.ItemCommand:
			cmd, _ := s.model.Command(it.Command)
			return cmd.Mnemonic
		case menu.ItemSubmenu:
			return s.model.Menus()[it.Submenu].Mnemonic
		}
		return 0
	}
	it := &s.items[i]
	if it.Key < 0x80 && it.Mods == 0 {
		return rune(it.Key)
	}
	return 0
}

func (s menuRows) hasSub(i int) bool {
	if s.model != nil {
		return s.model.Menus()[s.index].Items[i].Kind == menu.ItemSubmenu
	}
	return s.items[i].Sub != nil
}
func (s menuRows) sub(i int) menuRows {
	if s.model != nil {
		return menuRows{model: s.model, index: s.model.Menus()[s.index].Items[i].Submenu}
	}
	return menuRows{items: s.items[i].Sub}
}
func (s menuRows) item(i int) ui.MenuItem {
	if s.model == nil {
		return s.items[i]
	}
	it := s.model.Menus()[s.index].Items[i]
	switch it.Kind {
	case menu.ItemSeparator:
		return ui.MenuItem{Separator: true}
	case menu.ItemSubmenu:
		title := it.Title
		if title == "" {
			title = s.model.Menus()[it.Submenu].Title
		}
		return ui.MenuItem{Title: title}
	default:
		cmd, _ := s.model.Command(it.Command)
		title := cmd.Title
		if title == "" {
			title = menu.RoleTitle(cmd.Role)
		}
		mark := ui.MarkNone
		if s.model.Checked(cmd.ID) {
			mark = ui.MarkOn
		}
		return ui.MenuItem{ID: int(cmd.ID), Title: title, Key: cmd.Shortcut.Key, Mods: cmd.Shortcut.Mods, Mark: mark, Disabled: !s.model.Enabled(cmd.ID)}
	}
}
