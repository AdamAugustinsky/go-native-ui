package base

import (
	"gonativeui/ui"
)

// A ListNav's rows can be left out of the frame while they are out of view.
// The rows are of any height and the app builds them, so what a row takes is
// measured: from the end of what the column held before it to the end of what
// the row added. As long as the app says the rows are the same (the version),
// a row's room is what it was, and a run of rows out of view is one empty box
// as high as their rooms.

// navWindow is the state of the rows left out of view.
type navWindow struct {
	on      bool   // BeginRows was given a version this frame
	still   bool   // and the rows, their number, the width and the scale are the last frame's
	first   bool   // the run starts the column
	open    int    // 1 + the row being built, 0 none
	runs    int    // empty boxes built this frame
	gen     uint32 // goes up when what was measured no longer holds
	col     ui.ID
	key     ui.Key
	version uint64
	rows    int
	width   float32
	scale   float32
	gap     float32
	pad     float32
	at      float64  // where the row being asked for starts, below the column's padding
	y       float64  // where the one after it does
	run     float64  // the rooms of the rows left out since the last one built
	lo, hi  float64  // the part of the column that is built
	held    [3]ui.ID // the column's boxes with the pressed, the focused and the hovered box, as of the last frame
	names   []byte   // the names of the last frame's rows
}

// navRoom is what a row took in the column when it was last built.
type navRoom struct {
	gen          uint32  // the navWindow.gen the measures are of
	built        uint32  // the frame the row was last built in
	noted        uint32  // and the one Row or Skip was last told of it
	before, last ui.ID   // the column's last box before the row and after it, in that frame
	held         bool    // it held one of those
	h            float32 // the room, with the gap before it
	top, bot     float32 // the row's own box (Row's id) from the room's start
}

func (w *navWindow) known(g *navGeo) bool { return w.on && g.room.gen == w.gen }

// BeginRows starts the rows of a list that Shown leaves out of the frame while
// they are out of view. col is the box they are built in, all that the view
// holds: a column with gap pixels between its boxes and pad above the first.
// Call it after Begin, with col the parent.
//
// version is the app's: it changes whenever a row may have changed its height
// or its name, or the rows their order. That frame builds them all, as does
// one after a change of the view's width; 0 builds them all in every frame.
func (n *ListNav) BeginRows(k *Kit, col ui.ID, version uint64, gap, pad float32) {
	c, w := k.c, &n.win
	vr := c.Rect(n.view)
	width, h := vr[2]-vr[0], float64(vr[3]-vr[1])
	w.on = version != 0 && n.view != 0
	w.still = w.on && w.version == version && w.rows == n.rows && w.width == width && w.scale == k.scale &&
		w.gap == gap && w.pad == pad && h > 0
	if !w.still {
		w.gen++
	}
	w.version, w.rows, w.width, w.scale, w.gap, w.pad = version, n.rows, width, k.scale, gap, pad
	w.col, w.key = col, c.KeyOf(col)
	w.open, w.runs, w.at, w.y, w.run = 0, 0, 0, 0, 0
	w.held = [3]ui.ID{}
	if w.still {
		for i, k := range [...]ui.Key{c.ActiveKey(), c.FocusKey(), c.HotKey()} {
			w.held[i] = c.ChildHolding(col, k)
		}
	}
	_, sy := c.Scroll(n.view)
	top := sy - float64(pad)
	w.lo, w.hi = top-h/4, top+h+h/4 // as far past the view as VList builds
}

// Shown reports whether row r is to be built: it is in view or near it, or its
// height is not known yet. The room of one that is not stays empty, and the row
// stays where it was for the keys, type-to-find and bringing it into view. A
// row the pointer is pressed on or over (the hover stays on a row while a
// scroll takes it away) or that holds the focused box is built wherever it is.
// Ask it of every row, in order, and build all of a shown row at once.
//
// Without BeginRows, or with its version 0, every row is.
func (n *ListNav) Shown(k *Kit, r int) bool {
	w := &n.win
	if !w.on || r < 0 || r >= n.rows {
		return true
	}
	c, g := k.c, &n.geo[r]
	n.endRow(c)
	if w.still && g.room.built != 0 && g.room.built == n.done {
		w.measure(c, g)
	} else {
		g.room.held = false
	}
	w.at = w.y
	if w.known(g) {
		w.y += float64(g.room.h)
		if !g.room.held && (w.y < w.lo || w.at > w.hi) {
			if w.run == 0 {
				w.first = c.LastChild(w.col) == 0
			}
			w.run += float64(g.room.h)
			if g.room.noted == g.room.built {
				n.keep(c, r, g)
			}
			return false
		}
	}
	w.space(c)
	g.room.before, g.room.built = c.LastChild(w.col), n.cur
	w.open = r + 1
	return true
}

// keep records row r, left out of the frame, as Row or Skip did when it was
// last built.
func (n *ListNav) keep(c *ui.Context, r int, g *navGeo) {
	n.turnNames()
	last := n.win.names
	var name []byte
	if end := int(g.off) + int(g.n); g.named == n.done && end <= len(last) {
		name = last[g.off:end]
	}
	n.name(g, name)
	n.place(g)
	n.show(c, r, g)
}

// EndRows ends what BeginRows started: call it before the column's Pop (End
// does, for a list without BeginRows).
func (n *ListNav) EndRows(k *Kit) {
	if n.win.on {
		n.endRow(k.c)
		n.win.space(k.c)
		n.win.on = false
	}
}

// endRow notes what the row being built added to the column.
func (n *ListNav) endRow(c *ui.Context) {
	if w := &n.win; w.open > 0 {
		n.geo[w.open-1].room.last = c.LastChild(w.col)
		w.open = 0
	}
}

// measure takes row g's room from the layout of the last frame, which built it.
func (w *navWindow) measure(c *ui.Context, g *navGeo) {
	m := &g.room
	m.held = false
	h, boxes := c.SizeSince(m.before, m.last, ui.AxisY)
	if r := c.Rect(m.last); boxes > 0 && r[2] <= r[0] {
		return // not laid out
	}
	_, end := c.Span(m.last, ui.AxisY)
	start := end - h - w.gap*float32(max(boxes-1, 0)) // of its first box
	h += w.gap * float32(boxes)
	if m.before == 0 && boxes > 0 {
		h -= w.gap
	} else {
		start -= w.gap
	}
	if w.held != [3]ui.ID{} {
		for id := m.last; id != 0 && id != m.before; id = c.PrevSibling(id) {
			m.held = m.held || id == w.held[0] || id == w.held[1] || id == w.held[2]
		}
	}
	top, bot := c.Span(g.id, ui.AxisY)
	m.h, m.top, m.bot, m.gen = h, top-start, bot-start, w.gen
}

// space builds the empty box of the rows left out since the last one built.
func (w *navWindow) space(c *ui.Context) {
	h := w.run
	w.run = 0
	if h > 0 && !w.first {
		h -= float64(w.gap) // the rooms have the gap before them, and the box gets one
	}
	if h <= 0 {
		return
	}
	c.NextSize(ui.Pct(1), ui.Px(float32(h)))
	c.BoxKeyed(0, ui.KeyN(w.key, 1<<40|uint64(w.runs)), nil)
	w.runs++
}

// place is the row being asked for where its room is, in the view's content.
func (n *ListNav) place(g *navGeo) {
	y := n.win.at + float64(n.win.pad)
	g.top, g.bot, g.frame = float32(y+float64(g.room.top)), float32(y+float64(g.room.bot)), n.cur
}
